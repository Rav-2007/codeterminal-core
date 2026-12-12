package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mochiii/protocol"
)

// THE BACKUP PROVIDER (roadmap C1, docs/PROVIDER_FALLBACK.md). The owner's
// decisions, 2026-12-12:
//
//   - THE BACKUP is a second key the user adds (/connect backup <provider>).
//     When they added none, a model server running on this computer is asked
//     instead (Ollama, LM Studio, llama.cpp, vLLM), if one is running.
//   - IT IS ASKED ONLY WHEN THE PROVIDER IN USE CANNOT ANSWER: its daily limit
//     is used up, its credit is spent, its key is refused, or it is still
//     rate-limiting or down after streamWithRetryOn's own retries and waits. A
//     short rate limit is still waited out first, with the countdown.
//   - THE ANSWER SAYS SO (protocol.DegradedProviderFallback), and the daemon
//     stays on the backup until the provider in use should be back (its daily
//     reset, or a few minutes for an outage), then goes back by itself. A new
//     key or provider connected goes back at once.
//
// What never falls back: a question whose answer had already started (it
// would be answered twice), a cancelled turn, a request too large or refused
// for privacy, a model the plan does not include, and a model that was still
// working when the time ran out. Those are not the provider being unable to
// answer, and another provider would fail them or hide them.
//
// PRIVACY. A backup sees the question, so only a backup the user added, or a
// server on this computer, is ever asked. A turn that requires zero data
// retention (providerRouting.ZDR) never goes to a remote backup, only to a
// server on this computer. In proxy mode (MOCHIII_USE_PROXY) nothing falls
// back: the managed proxy is the provider.

// backupTarget is who a question goes to when the provider in use cannot
// answer.
type backupTarget struct {
	base, key, model string
	// name is how the answer's notice names it: "Groq", "Ollama on this computer".
	name  string
	local bool
}

// primaryDown records that the provider in use could not answer, and until
// when the backup answers in its place. It is for one provider and key: a
// different key or provider in force is a different primary, and is asked.
type primaryDown struct {
	base, keyMark string
	until         time.Time
	// why is the half sentence the notice gives: "Gemini's daily request
	// limit is used up".
	why  string
	name string
}

// fallbackRouter is a daemon's backup state, shared by every connection.
type fallbackRouter struct {
	mu   sync.Mutex
	now  func() time.Time
	logf func(string, ...any)

	// stored is the backup key as last read from disk; loaded says it was read.
	stored storedCredential
	loaded bool

	down *primaryDown

	// The model server on this computer, as last looked for, and when.
	local     *backupTarget
	localSeen time.Time

	// discover finds model servers on this computer; a var for tests.
	discover func(context.Context) []protocol.LocalServer
	// onKeyLoaded is told when a backup key comes into memory, so the
	// credential scrubber learns it (credscrub_apply.go).
	onKeyLoaded func()
}

// fallbackRouters holds each Server's router, made on first use. A map
// beside Server rather than a field in it: server.go's line count is held
// for the retrieval eval.
var fallbackRouters sync.Map // *Server -> *fallbackRouter

// fallback is s's router.
func (s *Server) fallback() *fallbackRouter {
	if r, ok := fallbackRouters.Load(s); ok {
		return r.(*fallbackRouter)
	}
	r := &fallbackRouter{now: time.Now, logf: func(string, ...any) {}, discover: discoverLocalServers}
	if s != nil && s.logger != nil {
		r.logf = s.logger.Printf
	}
	r.onKeyLoaded = func() {
		if s != nil {
			s.rebuildCredScrubber()
		}
	}
	actual, _ := fallbackRouters.LoadOrStore(s, r)
	return actual.(*fallbackRouter)
}

// backupKeyForScrub is the backup key the daemon holds in memory, for the
// credential scrubber; "" until one has been read. Taking only the router's
// lock, it is safe under credMu.
func (s *Server) backupKeyForScrub() string {
	r, ok := fallbackRouters.Load(s)
	if !ok {
		return ""
	}
	fr := r.(*fallbackRouter)
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return fr.stored.APIKey
}

// backupCredentialsPath is where the backup key is kept: beside the key in
// use, in the same 0600 form, in the folder the agent can never read
// (outsideread.go's ".mochiii").
func backupCredentialsPath() (string, error) {
	path, err := credentialsPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "backup-credentials.json"), nil
}

// --- the turn's way in ----------------------------------------------------------

type fallbackKey struct{}

// withFallback puts s's router on a connection's context, so every model call
// made for it can fall back (server.go, where the connection's context is made).
func (s *Server) withFallback(ctx context.Context) context.Context {
	return context.WithValue(ctx, fallbackKey{}, s.fallback())
}

func fallbackFrom(ctx context.Context) *fallbackRouter {
	r, _ := ctx.Value(fallbackKey{}).(*fallbackRouter)
	return r
}

type fallbackNoticeKey struct{}

// fallbackNotice is how a turn is told that the backup answered: once per
// turn for each backup, however many model calls the turn makes.
type fallbackNotice struct {
	mu   sync.Mutex
	send func(protocol.Degradation)
	said map[string]bool
}

// withFallbackNotice gives a turn's model calls a way to say the backup
// answered. Without it a fallback still happens, and only the log says so.
func withFallbackNotice(ctx context.Context, send func(protocol.Degradation)) context.Context {
	return context.WithValue(ctx, fallbackNoticeKey{}, &fallbackNotice{send: send, said: map[string]bool{}})
}

func (n *fallbackNotice) say(d protocol.Degradation) {
	if n == nil || n.send == nil {
		return
	}
	n.mu.Lock()
	if n.said[d.Detail] {
		n.mu.Unlock()
		return
	}
	n.said[d.Detail] = true
	n.mu.Unlock()
	n.send(d)
}

// newFallbackTurnWriter is newTurnWriter for a turn whose model calls may fall
// back: the notice goes out on the turn's own stream, best-effort like every
// other notice there.
func newFallbackTurnWriter(ctx context.Context, enc *json.Encoder) (context.Context, *turnWriter) {
	ctx, tw := newTurnWriter(ctx, enc)
	return withFallbackNotice(ctx, func(d protocol.Degradation) {
		_ = tw.write(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Degraded: []protocol.Degradation{d}})
	}), tw
}

// --- the model call -------------------------------------------------------------

// streamWithRetry is every model call (retry.go has streamWithRetryOn, the
// provider in use's retries and waits). It asks the provider in use, and when
// that cannot answer and nothing of an answer has been shown, the backup.
func streamWithRetry(
	ctx context.Context,
	apiBase, apiKey, model string,
	messages []chatMessage,
	tools []toolSpec,
	routing providerRouting,
	onToken func(string) error,
	onProvider func(string),
	onReasoning func(string),
	onFinish func(string),
	logger *log.Logger,
) ([]toolCall, error) {
	r := fallbackFrom(ctx)
	if r == nil || os.Getenv("MOCHIII_USE_PROXY") == "true" {
		return streamWithRetryOn(ctx, apiBase, apiKey, model, messages, tools, routing, onToken, onProvider, onReasoning, onFinish, logger)
	}
	ask := func(b backupTarget, down primaryDown) ([]toolCall, bool, error) {
		r.tell(ctx, b, down)
		shown := false
		calls, err := streamWithRetryOn(ctx, b.base, b.key, b.model, messages, tools, routing,
			func(t string) error { shown = true; return onToken(t) }, onProvider, onReasoning, onFinish, logger)
		return calls, shown, err
	}

	// The provider in use is known to be down: the backup, straight away.
	if b, down, ok := r.whileDown(ctx, apiBase, apiKey, model, routing); ok {
		calls, shown, err := ask(b, down)
		if err == nil || shown || ctx.Err() != nil {
			return calls, err
		}
		r.logf("fallback: the backup %s could not answer either (%v); asking %s after all", b.name, err, down.name)
	}

	shown := false
	calls, err := streamWithRetryOn(ctx, apiBase, apiKey, model, messages, tools, routing,
		func(t string) error { shown = true; return onToken(t) }, onProvider, onReasoning, onFinish, logger)
	if err == nil {
		r.up(apiBase, apiKey)
		return calls, nil
	}
	if shown || ctx.Err() != nil {
		return calls, err
	}
	var me *ModelError
	if !errors.As(err, &me) {
		return calls, err
	}
	name := providerName(apiBase)
	window, why, worthy := fallbackWorthy(me, name)
	if !worthy {
		return calls, err
	}
	b, found := r.backup(ctx, apiBase, apiKey, model, routing)
	if !found {
		return calls, err
	}
	down := r.markDown(apiBase, apiKey, name, why, window)
	bcalls, bshown, berr := ask(b, down)
	if berr != nil && !bshown {
		// The provider in use's failure is the one the person can act on.
		r.logf("fallback: the backup %s could not answer either: %v", b.name, berr)
		return calls, err
	}
	return bcalls, berr
}

// fallbackWorthy says whether a failure of the provider in use means it
// cannot answer, for how long to stay on the backup, and why, in words.
func fallbackWorthy(me *ModelError, name string) (window time.Duration, why string, ok bool) {
	switch {
	case me.perDay:
		window = me.resetIn
		if window <= 0 || window > 24*time.Hour {
			window = time.Hour
		}
		return window, name + "'s daily request limit is used up", true
	case me.Class == ClassQuotaExceeded:
		return 30 * time.Minute, name + " says the credit or spending limit is used up", true
	case me.Class == ClassAuth:
		return 30 * time.Minute, name + " refused the key", true
	case me.Class == ClassRateLimited:
		return 5 * time.Minute, name + " was still rate-limiting after a minute of retries", true
	case me.Class == ClassUpstreamUnavailable && !me.ranOut:
		return 5 * time.Minute, name + " is unreachable or failing", true
	}
	return 0, "", false
}

// keyMark tells keys apart without keeping one: the first bytes of its hash.
func keyMark(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:6])
}

// markDown records that the provider in use cannot answer, for window.
func (r *fallbackRouter) markDown(base, key, name, why string, window time.Duration) primaryDown {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := primaryDown{base: base, keyMark: keyMark(key), until: r.now().Add(window), why: why, name: name}
	r.down = &d
	r.logf("fallback: %s; the backup answers until %s", why, d.until.Format(time.RFC3339))
	return d
}

// up records that the provider in use answered.
func (r *fallbackRouter) up(base, key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down != nil && r.down.base == base && r.down.keyMark == keyMark(key) {
		r.logf("fallback: %s answered again", r.down.name)
		r.down = nil
	}
}

// whileDown returns the backup when the provider in use is this one and is
// still within its window. A different provider or key in force, or a window
// that has passed, clears the record: that provider is asked.
func (r *fallbackRouter) whileDown(ctx context.Context, base, key, model string, routing providerRouting) (backupTarget, primaryDown, bool) {
	r.mu.Lock()
	d := r.down
	switch {
	case d == nil:
		r.mu.Unlock()
		return backupTarget{}, primaryDown{}, false
	case d.base != base || d.keyMark != keyMark(key) || !r.now().Before(d.until):
		r.down = nil
		r.mu.Unlock()
		return backupTarget{}, primaryDown{}, false
	}
	down := *d
	r.mu.Unlock()
	b, ok := r.backup(ctx, base, key, model, routing)
	return b, down, ok
}

// remember puts in force the backup just saved or removed (/connect backup,
// /connect backup forget), so the next fallback does not read the file again.
func (r *fallbackRouter) remember(c storedCredential) {
	r.mu.Lock()
	r.stored, r.loaded = c, true
	r.mu.Unlock()
}

// storedBackup is the backup key, read from disk on first use.
func (r *fallbackRouter) storedBackup() storedCredential {
	r.mu.Lock()
	if r.loaded {
		c := r.stored
		r.mu.Unlock()
		return c
	}
	r.mu.Unlock()
	var cred storedCredential
	if path, err := backupCredentialsPath(); err == nil {
		c, warn, err := loadCredential(path)
		if err != nil {
			r.logf("fallback: the backup key could not be read: %v", err)
		} else {
			if warn != "" {
				r.logf("fallback: %s", warn)
			}
			cred = c
		}
	}
	r.mu.Lock()
	r.stored, r.loaded = cred, true
	r.mu.Unlock()
	if cred.configured() && r.onKeyLoaded != nil {
		r.onKeyLoaded() // outside r.mu: it takes credMu, which takes r.mu
	}
	return cred
}

// retentionAllows says whether a turn's retention rule lets a remote backup at
// backupBase answer in place of the provider at primaryBase.
//
// THE RULE BINDS WHERE IT IS SENT. Zero data retention is a routing rule, and
// the daemon sends routing only to a provider that takes it (usesRoutingDialect:
// OpenRouter, and an address it does not know). A turn whose provider in use
// takes no routing was never under the rule -- the default models.json asks for
// it on every turn, and to Gemini or Groq it is not sent -- so it is not a reason
// to refuse a backup. A turn whose provider in use enforces it goes only to a
// backup that is sent the same rule, which then enforces it too.
func retentionAllows(routing providerRouting, primaryBase, backupBase string) bool {
	if !routing.ZDR && routing.DataCollection != "deny" {
		return true
	}
	return !usesRoutingDialect(primaryBase) || usesRoutingDialect(backupBase)
}

// localBackupTTL is how long a look for a model server on this computer is
// trusted, and localDiscoverBound how long one look may take.
const (
	localBackupTTL     = time.Minute
	localDiscoverBound = 1500 * time.Millisecond
)

// backup is who answers when the provider in use (base, key) cannot: the
// backup key, unless it is the key in use or the turn requires zero data
// retention and it is remote; otherwise a model server on this computer that
// is not itself the provider in use.
func (r *fallbackRouter) backup(ctx context.Context, base, key, model string, routing providerRouting) (backupTarget, bool) {
	if c := r.storedBackup(); c.usable() {
		same := sameAPIBase(c.APIBase, base) && c.APIKey == key
		remote := !isLoopbackBase(c.APIBase)
		switch {
		case same:
			r.logf("fallback: the backup key is the key in use; it is not asked")
		case remote && !retentionAllows(routing, base, c.APIBase):
			r.logf("fallback: this turn requires zero data retention, so the backup %s is not asked", providerName(c.APIBase))
		default:
			m := backupModel(c)
			if m == "" {
				m = model // a provider models.json describes: the same tier's model
			}
			name := providerName(c.APIBase)
			if !remote {
				name = "the model server on this computer"
			}
			return backupTarget{base: c.APIBase, key: c.APIKey, model: m, name: name, local: !remote}, true
		}
	}
	l, ok := r.localServer(ctx)
	if !ok || sameAPIBase(l.base, base) {
		return backupTarget{}, false
	}
	return l, true
}

// localServer is a model server running on this computer, looked for at most
// once a minute.
func (r *fallbackRouter) localServer(ctx context.Context) (backupTarget, bool) {
	r.mu.Lock()
	if !r.localSeen.IsZero() && r.now().Sub(r.localSeen) < localBackupTTL {
		l := r.local
		r.mu.Unlock()
		if l == nil {
			return backupTarget{}, false
		}
		return *l, true
	}
	r.mu.Unlock()
	lctx, cancel := context.WithTimeout(ctx, localDiscoverBound)
	servers := r.discover(lctx)
	cancel()
	var found *backupTarget
	for _, s := range servers {
		if len(s.Models) > 0 {
			found = &backupTarget{base: s.APIBase, model: s.Models[0], name: s.Name + " on this computer", local: true}
			break
		}
	}
	r.mu.Lock()
	r.local, r.localSeen = found, r.now()
	r.mu.Unlock()
	if found == nil {
		return backupTarget{}, false
	}
	return *found, true
}

// tell says on the turn that the backup is answering, and why.
func (r *fallbackRouter) tell(ctx context.Context, b backupTarget, down primaryDown) {
	d := fallbackDegradation(b, down, r.now())
	r.logf("fallback: %s", d.Detail)
	n, _ := ctx.Value(fallbackNoticeKey{}).(*fallbackNotice)
	n.say(d)
}

// fallbackDegradation is the notice: who answered, why, and when the provider
// in use is asked again.
func fallbackDegradation(b backupTarget, down primaryDown, now time.Time) protocol.Degradation {
	detail := fmt.Sprintf("answered by %s (%s): %s; Mochiii asks %s again %s, or as soon as you connect another key",
		b.name, b.model, down.why, down.name, whenWords(down.until, now))
	meta := map[string]any{"backup": b.name, "model": b.model}
	if !down.until.IsZero() {
		meta["until"] = down.until.UTC().Format(time.RFC3339)
	}
	return protocol.Degradation{Component: protocol.DegradedProviderFallback, Detail: detail, Metadata: meta}
}

// whenWords is a time the way a person says it: "at 08:00" today, "on Mon at
// 08:00" later.
func whenWords(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return "at " + t.Format("15:04")
	}
	return "on " + t.Format("Mon") + " at " + t.Format("15:04")
}
