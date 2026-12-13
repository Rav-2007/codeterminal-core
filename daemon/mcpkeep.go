package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// KEEPING AN MCP SERVER RUNNING BETWEEN THE MESSAGES OF ONE CHAT
// (docs/MCP_KEEP_RUNNING_DESIGN.md, approved by the owner 2026-12-12).
//
// Every server starts at the top of a turn and stops at its end
// (buildRegistryFrom, Registry.Close). That loses a browser's open page between
// "open the site" and "click login". A server the user marks keep_running is
// instead lent to each turn of the chat that started it and given back at the
// turn's end, still running.
//
// WHO GETS THE KEPT COPY. A turn borrows it only when it carries the same client
// session and conversation id as the turn that started it (keepScope), the same
// launch (keepFingerprint: command, arguments, folder, variables and their
// values), and it is not lent to another turn already. A turn without a
// conversation id -- an older client, headless, a job, /mcp-server check --
// never borrows and never keeps.
//
// WHAT ENDS IT: keep off or remove (stopKept), a change to its block (the
// fingerprint, compared on every borrow), a turn from a different chat, idle
// for mcp.keep_idle_minutes, a fifth kept server (the one idle longest goes),
// and the daemon stopping (stopAllKept). Each stop ends the server's whole
// process tree (mcp.StdioClient.Close) and is logged with the reason. On Linux
// the kernel also kills a kept server whose daemon was killed outright
// (mcp.LaunchConfig.DieWithParent).
//
// PLAN MODE NEVER BORROWS: buildRegistryFrom returns before any server is
// touched. APPROVALS DO NOT CHANGE: they live on the turn (agentTurn), never on
// the server, so a yes "for this turn" ends with the turn.

const (
	defaultKeepIdleMinutes = 15
	maxKeepIdleMinutes     = 120
	// maxKeptServers bounds the kept copies across the daemon: an idle browser
	// holds 200 MB or more (threat row K6).
	maxKeptServers = 4
)

// keepScope is the chat a kept copy belongs to.
type keepScope struct{ session, conversation string }

type keepScopeKey struct{}

// withKeepScope marks a turn's context with its chat, so buildRegistryFrom may
// lend it kept servers. No conversation id, no scope: nothing is kept.
func withKeepScope(ctx context.Context, session, conversation string) context.Context {
	clip := func(v string) string {
		v = strings.TrimSpace(v)
		if len(v) > protocol.MaxSessionIDBytes {
			v = v[:protocol.MaxSessionIDBytes]
		}
		return v
	}
	scope := keepScope{session: clip(session), conversation: clip(conversation)}
	if scope.conversation == "" {
		return ctx
	}
	return context.WithValue(ctx, keepScopeKey{}, scope)
}

func keepScopeFrom(ctx context.Context) (keepScope, bool) {
	scope, ok := ctx.Value(keepScopeKey{}).(keepScope)
	return scope, ok
}

// keepFingerprint is a digest of everything that makes up a launch, keys
// included (threat row K5): any change means the running copy is not the server
// the user has now. Only the digest is kept, never the values.
func keepFingerprint(lc mcp.LaunchConfig) string {
	b, _ := json.Marshal(struct {
		Command string
		Args    []string
		Dir     string
		Env     []string // NAME=value, exactly as the server would be given them
		Max     int
		Timeout time.Duration
	}{lc.Command, lc.Args, lc.Dir, mcp.ServerEnvWith(lc.EnvAllow, lc.EnvValues), lc.MaxMessageBytes, lc.ConnectTimeout})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// keptServer is one kept copy.
type keptServer struct {
	name        string
	fingerprint string
	scope       keepScope
	client      *mcp.StdioClient
	lent        bool
	retire      bool // stop it when it is given back
	lastUsed    time.Time
	idleFor     time.Duration
	idle        *time.Timer
}

// mcpKeeper holds the kept copies, one per server name. The zero value is ready.
type mcpKeeper struct {
	mu       sync.Mutex
	kept     map[string]*keptServer
	stopping bool // the daemon is stopping: nothing more is kept
	logf     func(string, ...any)
}

func (k *mcpKeeper) log(format string, args ...any) {
	if k.logf != nil {
		k.logf(format, args...)
	}
}

// end stops one copy that has already been taken out of the map. Called without
// the lock: stopping waits for the process tree to be gone.
func (k *mcpKeeper) end(e *keptServer, why string) {
	if e.idle != nil {
		e.idle.Stop()
	}
	k.log("mcp: kept server %s stopped: %s", e.name, why)
	if err := e.client.Close(); err != nil {
		k.log("mcp: stopping kept server %s: %v", e.name, err)
	}
}

// borrowResult says what borrow found.
type borrowResult int

const (
	borrowNone borrowResult = iota // nothing kept for this chat: start one and keep it
	borrowLent                     // the kept copy is the caller's for this turn
	borrowBusy                     // in use by another turn: this turn gets a copy of its own
)

// borrow lends the kept copy of name to a turn of scope, or says why not. A copy
// that belongs to another chat, runs another launch or has died is stopped
// first (or, while another turn has it, when that turn gives it back).
func (k *mcpKeeper) borrow(name, fingerprint string, scope keepScope) (*mcp.StdioClient, borrowResult) {
	k.mu.Lock()
	e := k.kept[name]
	if e == nil || k.stopping {
		k.mu.Unlock()
		return nil, borrowNone
	}
	var why string
	switch {
	case e.scope != scope:
		why = "a different chat used the server"
	case e.fingerprint != fingerprint:
		why = "its settings changed"
	case e.lent:
		k.mu.Unlock()
		return nil, borrowBusy
	case !e.client.Alive():
		why = "it had stopped on its own; starting it again"
	}
	if why != "" {
		if e.lent {
			// Another turn is using it: it ends when that turn gives it back.
			e.retire = true
			k.mu.Unlock()
			return nil, borrowBusy
		}
		delete(k.kept, name)
		k.mu.Unlock()
		k.end(e, why)
		return nil, borrowNone
	}
	e.lent = true
	if e.idle != nil {
		e.idle.Stop()
	}
	k.mu.Unlock()
	e.client.NewTurn()
	return e.client, borrowLent
}

// keep takes a copy just started for scope into the keeper, lent to the turn
// that started it. False means it is not kept -- the slot is taken, or the
// daemon is stopping -- and the caller uses it for this turn only.
func (k *mcpKeeper) keep(name, fingerprint string, scope keepScope, c *mcp.StdioClient, idleFor time.Duration) bool {
	k.mu.Lock()
	if k.stopping || k.kept[name] != nil {
		k.mu.Unlock()
		return false
	}
	var evicted *keptServer
	if len(k.kept) >= maxKeptServers {
		for _, e := range k.kept {
			if !e.lent && (evicted == nil || e.lastUsed.Before(evicted.lastUsed)) {
				evicted = e
			}
		}
		if evicted == nil {
			k.mu.Unlock()
			return false // every kept copy is in use right now
		}
		delete(k.kept, evicted.name)
	}
	if k.kept == nil {
		k.kept = map[string]*keptServer{}
	}
	k.kept[name] = &keptServer{
		name: name, fingerprint: fingerprint, scope: scope, client: c,
		lent: true, lastUsed: time.Now(), idleFor: idleFor,
	}
	k.mu.Unlock()
	if evicted != nil {
		k.end(evicted, fmt.Sprintf("%d servers were kept running and %s was the one unused longest", maxKeptServers+1, evicted.name))
	}
	return true
}

// giveBack ends a turn's loan. The copy keeps running, and its idle clock starts.
func (k *mcpKeeper) giveBack(name string, c *mcp.StdioClient) {
	k.mu.Lock()
	e := k.kept[name]
	if e == nil || e.client != c {
		// Dropped while lent (keep off, remove, the daemon stopping): this
		// turn was the last to use it.
		k.mu.Unlock()
		_ = c.Close()
		return
	}
	e.lent = false
	e.lastUsed = time.Now()
	if e.retire || k.stopping {
		delete(k.kept, name)
		k.mu.Unlock()
		k.end(e, "a different chat or a changed setting needed it gone once this turn ended")
		return
	}
	e.idle = time.AfterFunc(e.idleFor, func() { k.expire(name, e) })
	k.mu.Unlock()
}

// expire stops a copy that has sat unused for its idle time.
func (k *mcpKeeper) expire(name string, e *keptServer) {
	k.mu.Lock()
	if k.kept[name] != e || e.lent || time.Since(e.lastUsed) < e.idleFor {
		k.mu.Unlock()
		return
	}
	delete(k.kept, name)
	k.mu.Unlock()
	k.end(e, fmt.Sprintf("unused for %s", e.idleFor))
}

// drop stops name's kept copy now, or as soon as the turn using it ends.
func (k *mcpKeeper) drop(name, why string) {
	k.mu.Lock()
	e := k.kept[name]
	if e == nil {
		k.mu.Unlock()
		return
	}
	delete(k.kept, name)
	k.mu.Unlock()
	if e.lent {
		// giveBack finds it gone and closes it then.
		k.log("mcp: kept server %s stops when the turn using it ends: %s", name, why)
		return
	}
	k.end(e, why)
}

// stopAll stops every kept copy and keeps nothing more: the daemon is stopping.
func (k *mcpKeeper) stopAll() {
	k.mu.Lock()
	k.stopping = true
	var idle []*keptServer
	for name, e := range k.kept {
		if !e.lent {
			idle = append(idle, e)
			delete(k.kept, name)
		}
	}
	k.mu.Unlock()
	var wg sync.WaitGroup
	for _, e := range idle {
		wg.Add(1)
		go func(e *keptServer) {
			defer wg.Done()
			k.end(e, "the daemon is stopping")
		}(e)
	}
	wg.Wait()
}

// status says whether name has a kept copy running, and for how long it has
// been idle (zero while a turn is using it).
func (k *mcpKeeper) status(name string) (running bool, idle time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e := k.kept[name]
	if e == nil {
		return false, 0
	}
	if e.lent {
		return true, 0
	}
	return true, time.Since(e.lastUsed)
}

// keptNames is the names with a kept copy, sorted. For tests and logs.
func (k *mcpKeeper) keptNames() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	names := make([]string, 0, len(k.kept))
	for name := range k.kept {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// lentServer is a kept copy as one turn's registry holds it: Close gives it
// back instead of stopping it.
type lentServer struct {
	*mcp.StdioClient
	back func()
	once sync.Once
}

func (l *lentServer) Close() error {
	l.once.Do(l.back)
	return nil
}

// keepIdleMinutes is mcp.keep_idle_minutes, or its default.
func keepIdleMinutes(cfg *Config) int {
	minutes := cfg.MCP.KeepIdleMinutes
	if minutes <= 0 || minutes > maxKeepIdleMinutes {
		minutes = defaultKeepIdleMinutes
	}
	return minutes
}

// keepIdleUnit is a minute; a test shortens it to see the idle stop happen.
var keepIdleUnit = time.Minute

// keepIdle is how long a kept copy may sit unused.
func keepIdle(cfg *Config) time.Duration {
	return time.Duration(keepIdleMinutes(cfg)) * keepIdleUnit
}

// connectStdio starts a server for one turn -- or, when the user keeps it and
// the turn belongs to a chat, lends the turn that chat's running copy, starting
// and keeping one when there is none.
func (s *Server) connectStdio(ctx context.Context, cfg *Config, name string, srv MCPServerConfig, lc mcp.LaunchConfig, logger *log.Logger) (mcp.Client, error) {
	scope, chat := keepScopeFrom(ctx)
	if !srv.KeepRunning || !chat {
		c, err := mcp.Connect(ctx, lc)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	k := &s.mcpKeep
	k.mu.Lock()
	k.logf = logger.Printf
	k.mu.Unlock()

	fingerprint := keepFingerprint(lc)
	c, found := k.borrow(name, fingerprint, scope)
	switch found {
	case borrowLent:
		logger.Printf("mcp: server %s: this turn uses the copy kept running for this chat (pid %d)", name, c.Pid())
		return k.lend(name, c), nil
	case borrowBusy:
		// Another turn has it: a copy of this turn's own, stopped at its end.
		logger.Printf("mcp: server %s: the kept copy is in use by another turn; this turn starts its own", name)
		c, err := mcp.Connect(ctx, lc)
		if err != nil {
			return nil, err
		}
		return c, nil
	}

	// Started for the chat, so it must outlive this turn: not cancelled with
	// the turn's context, and dying with the daemon where the system allows.
	lc.DieWithParent = true
	c, err := mcp.Connect(context.WithoutCancel(ctx), lc)
	if err != nil {
		return nil, err
	}
	if !k.keep(name, fingerprint, scope, c, keepIdle(cfg)) {
		logger.Printf("mcp: server %s could not be kept running (%d are already, all in use); it stops when this turn ends", name, maxKeptServers)
		return c, nil
	}
	logger.Printf("mcp: server %s started and kept running for this chat (pid %d)", name, c.Pid())
	return k.lend(name, c), nil
}

func (k *mcpKeeper) lend(name string, c *mcp.StdioClient) mcp.Client {
	return &lentServer{StdioClient: c, back: func() { k.giveBack(name, c) }}
}

// stopKept stops name's kept copy, saying why in the log.
func (s *Server) stopKept(name, why string) { s.mcpKeep.drop(strings.TrimSpace(name), why) }

// stopAllKept stops every kept copy. The daemon calls it as it exits.
func (s *Server) stopAllKept() { s.mcpKeep.stopAll() }

// keptNote is the part of a server's status line about keeping it.
func keptNote(info protocol.MCPServerInfo) string {
	switch {
	case !info.KeepRunning:
		return ""
	case !info.Kept:
		return " · kept between messages (not running now)"
	case info.KeptIdleSeconds < 60:
		return " · kept running"
	}
	return fmt.Sprintf(" · kept running · idle %d min", info.KeptIdleSeconds/60)
}

// mcpKeepAction is /mcp-server keep <name> [off]: it marks a server the user
// added to keep running between messages, or to start fresh each request.
func (s *Server) mcpKeepAction(req protocol.MCPRequest, keep bool) protocol.MCPResponse {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return protocol.MCPResponse{Error: "say which server to keep running"}
	}
	user, _, err := loadUserMCPServers(s.userServersPath)
	if err != nil {
		return protocol.MCPResponse{Error: err.Error() + "; nothing was changed"}
	}
	srv, added := user[name]
	if !added {
		if _, inConfig := s.cfg.MCP.Servers[name]; inConfig {
			return protocol.MCPResponse{Error: fmt.Sprintf("%s is defined in %s, not added with this command. "+
				"Set \"keep_running\": %v on its block there and restart the daemon.", name, s.configPathOrDefault(), keep)}
		}
		return protocol.MCPResponse{Error: fmt.Sprintf("no server named %s has been added; /mcp-server lists them "+
			"(a server a project proposes cannot be kept running)", name)}
	}
	if srv.remote() {
		return protocol.MCPResponse{Error: fmt.Sprintf("%s is reached at its address, not started here, so there is "+
			"nothing to keep running", name)}
	}
	resp := protocol.MCPResponse{Ok: true, AgentMode: s.cfg.MCP.Enabled}
	if srv.KeepRunning != keep {
		srv.KeepRunning = keep
		user[name] = srv
		if err := saveUserMCPServers(s.userServersPath, user); err != nil {
			return protocol.MCPResponse{Error: "saving the change: " + err.Error()}
		}
	}
	if keep {
		s.logger.Printf("mcp: server %s is kept running between messages, by the user", name)
		resp.Detail = fmt.Sprintf("%s now keeps running between the messages of a chat, so what it holds -- an "+
			"open page, a login -- is still there for your next message. It stops when you start a new chat, "+
			"when the daemon stops, or after %d minutes unused. /mcp-server keep %s off starts it fresh for each request again.",
			name, keepIdleMinutes(s.cfg), name)
		resp.Notes = append(resp.Notes, "Text a page or tool gave it in one message is still there in the next. "+
			"Every call still asks as before.")
	} else {
		s.stopKept(name, "the user turned keeping off")
		s.logger.Printf("mcp: server %s starts fresh for each request again, by the user", name)
		resp.Detail = fmt.Sprintf("%s starts fresh for each request again; the copy that was kept running is stopped.", name)
	}
	cfg, _ := s.agentConfig()
	resp.Servers = s.serverInfos(cfg)
	return resp
}
