package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mochiii/daemon/trace"
	"mochiii/editapply"
	"mochiii/protocol"
)

// daemonVersion is reported to clients in the handshake response, and printed
// by `mochiii status`.
//
// A VAR, NOT A CONST, because the release build stamps it:
//
//	go build -ldflags "-X main.daemonVersion=$VERSION"
//
// It was a const reading "0.1.0-skeleton", and release.yml contained zero
// -ldflags -- so a v0.0.2 release would have reported itself to every client,
// and in every support question, as a skeleton build from before the product
// had a version. Three version sources disagreed (the tag, package.json, and
// this) and nothing compared them; scripts/release-version-guard.sh now does.
//
// "dev" is the honest default for an unstamped build rather than a plausible
// number: a developer build IS a developer build, and a version string that
// looks like a release when it is not is how the old value misled.
var daemonVersion = "dev"

// Server accepts client connections on the UDS listener, performs the
// version handshake, and proxies one prompt per connection to the model API.
type Server struct {
	// apiBase and apiKey are guarded by credMu: they are fixed at startup for
	// the life of most daemons, but a ConnectRequest can replace them while
	// turns are in flight (see connect_handler.go), and the goroutines serving
	// those turns read them. Take them with s.credentials(), never directly.
	credMu  sync.RWMutex
	apiBase string
	apiKey  string
	// tierCfg, when set, is cfg with its tiers replaced by the models of the
	// provider in force (providerTierConfig) -- anyone but OpenRouter, whose
	// models are cfg's own. Guarded by credMu, because it changes with the
	// credential: /connect to another provider swaps all three at once. Read it
	// through tierConfig, never directly.
	tierCfg *Config
	// credScrub matches the EXACT credential values the daemon holds, and their
	// encodings, so a known key cannot leave in a tool result, chunk, prompt or
	// outbound web call whatever shape it is in (credscrub.go). Guarded by credMu
	// and rebuilt, not mutated, when the key changes -- so a reader fetches the
	// immutable pointer under the lock (currentCredScrubber) and scans lockless.
	// nil means no credential is held, which the apply helpers treat as a no-op.
	credScrub *credScrubber
	// launchSecrets are the credential values handed over on stdin at start
	// (launchcred.go), registered with credScrub whether or not they are the
	// key in force: a stdin key that lost to MOCHIII_API_KEY was still in this
	// process's memory. Set once at construction and never written again.
	launchSecrets []string
	serverExtras  // the chosen model and the MCP admin state: serverextras.go says why they are there
	cfg           *Config
	modelOverride string // optional testing override; bypasses the router when set
	systemPrompt  string
	tcpToken      string // Bearer token for TCP auth; empty if UDS
	logger        *log.Logger

	// spend counts what sessions and the day have billed, against their limits
	// (spend.go). Nil -- a Server built without one -- counts and limits nothing.
	spend *spendLedger

	// embedder and store are both nil when retrieval is disabled or
	// unavailable (see setupRetrieval in retrieval_setup.go) — every use
	// of them (gatherContext, in context.go) must handle that.
	embedder Embedder
	store    VectorStore
	// lexicalStore is the keyword/FTS5 tier that complements store's
	// semantic search (see rerank.go's fuseRRF). It degrades independently
	// and more loosely than embedder/store: nil here means only the lexical
	// half of retrieval is unavailable, not retrieval as a whole — every use
	// of it (retrieveTopK, via gatherContext) must treat nil as "semantic
	// only" rather than "retrieval disabled".
	lexicalStore       LexicalStore
	retrievalTopK      int
	contextBudgetChars int
	// expandPolicy is how far a hit is widened before budgeting, or nil for
	// defaultExpandPolicy (chunkexpand.go).
	//
	// A POINTER, not a value, because the zero expandPolicy is meaningful --
	// TopN 0 turns expansion off -- so an unset field and "expansion disabled"
	// would otherwise be indistinguishable, and every Server built before this
	// field existed would have silently lost expansion. nil means "unset".
	//
	// It is per-Server for the same reason retrievalTopK and contextBudgetChars
	// are: these three together decide how much retrieved context reaches the
	// model, and measuring that trade-off needs two Servers that differ only in
	// them. See TestContextDilutionEarnsItsTokens.
	expandPolicy *expandPolicy
	// retrievalDisabledReason is the specific, client-safe explanation of why
	// embedder/store are nil, set once at startup by setupRetrieval (Fix 8).
	// Without it every cause reported the same misleading "no embedder/index
	// configured" string, which blamed the index for what was usually a
	// helper-binary-not-found. Empty when retrieval is working.
	retrievalDisabledReason string
	debugContext            bool // --debug-context: log full retrieved chunk content
	rerankDisabled          bool // --no-rerank / retrieval.rerank_disabled: raw similarity order, no class weighting

	// workspace is this daemon's own resolved (absolute) grounding
	// workspace — set once at startup regardless of whether retrieval is
	// actually enabled, purely so it can be reported back to clients via
	// GroundingInfo (see buildGroundingInfo in context.go).
	workspace string

	// memory is the cross-session conversation-memory store, keyed by
	// workspace (see daemon/memory.go). nil when unavailable (missing
	// state dir, unwritable, or corrupt DB) — every use must handle that,
	// degrading to "no cross-session memory" rather than failing the
	// request, exactly like embedder/store above.
	memory *MemoryStore

	// chats is each surface's lock and replacement count (chatscope.go). The lock
	// serialises everything that reads or replaces that surface's current chat as
	// a whole -- /history save, /history resume, ctrl+n's clear -- with
	// persistTurn's two appends. Without it a save taken while an exchange
	// finishes could keep its question and not its answer. The count is the
	// times the chat was replaced or cleared, for the revisions clients keep up
	// with it by (chatsync.go); bumped under the lock AFTER the write it
	// announces, read without it. One pair per surface, so one client's /compact
	// or ctrl+n does not reach the other's chat.
	chats sync.Map // "<surface>/<window>" -> *chatState, see chatOf
	// windowSeen is when each terminal window last connected to THIS daemon
	// process (unix nanos, by window id); the sweep of idle windows
	// (chatwindow.go) does not touch a window seen recently, whatever the age of
	// its newest turn.
	windowSeen sync.Map
	// lastSweep is when idle windows were last swept (unix nanos).
	lastSweep atomic.Int64
	// archiveOnce runs the saved-chat folder migration (migrateLegacyArchives)
	// the first time this daemon touches the archive.
	archiveOnce sync.Once

	// freshness memoises "has the workspace changed since the index was built"
	// for the status handler (see indexfreshness.go). nil disables the check
	// entirely, which is what every test Server that does not opt in gets --
	// deliberately, so a directory walk never appears in a test that did not
	// ask for one.
	freshness *freshnessCache

	// warnSink is the durable, local, append-only home for warn-mode
	// (log-only) chunk-secret fire events (see warnsink.go / logChunkScrub).
	// nil is a valid no-op sink — a failing or unconfigured sink must never
	// affect a request, so every use goes through its nil-safe write method.
	warnSink *warnSink

	// toolAudit is the durable, local, append-only record of every agent-mode
	// tool-call decision (see toolaudit.go). It is the half of "you approve
	// every call and everything is audited" that survives the process. nil is a
	// valid no-op sink, and an audit-write failure never fails a turn.
	toolAudit *toolAuditSink

	// Connection resource limits (FAIL-3, Gate 5 DoS hardening). Zero means
	// "use the default" — see defaultMaxRequestBytes / defaultConnIdleTimeout /
	// defaultMaxConns and the resolved* accessors below. Production leaves them
	// zero (main.go never sets them); tests set small values to exercise the
	// limits quickly. None of these is an auth control — they cap resource use,
	// not access.
	maxRequestBytes int64
	connIdleTimeout time.Duration
	maxConns        int

	// stopped holds the bills of turns the user stopped until the next Done
	// carries them (usage.go). The zero value is ready to use.
	stopped stoppedUsage

	// counters is what this daemon has done since it started (see counters.go).
	// Never nil in production (main.go builds the Server literal with one) and
	// nil-safe everywhere, so a test that builds a bare Server still works.
	counters *counters

	// applyLocks serializes the filesystem-mutating request paths per workspace
	// root (FAIL-3, Gate 6 — data-integrity). It maps a resolved workspace root
	// to the *sync.Mutex guarding it; lockWorkspace get-or-creates and holds it
	// across an Apply's read-modify-write + backup/prune, or an Undo's validate
	// + restore, so two such operations on the SAME workspace can't interleave
	// while different workspaces never block each other. sync.Map's zero value
	// is ready to use, so no constructor is needed and every existing Server
	// literal gets correct serialization for free. See lockWorkspace.
	applyLocks sync.Map

	// runningTasks holds the ID of each long task a request is running
	// (longtask.go), so a second run of the same task -- two terminals on one
	// workspace -- is refused rather than racing the first for its ledger.
	// The zero value is ready to use.
	runningTasks sync.Map

	// inFlight counts connections currently being handled, so shutdown can wait
	// for them instead of exiting from under them. Serve adds before dispatching
	// and the handler goroutine subtracts on the way out; WaitForDrain blocks on
	// it. Zero value is ready to use, so every existing Server literal (including
	// the test ones) gets the same accounting for free.
	inFlight sync.WaitGroup

	// toolsInFlight counts tool calls currently EXECUTING, which is a stricter
	// thing than a connection being open. Shutdown consults it because a cut
	// tool call is the one case where the old "a cut prompt mutates nothing"
	// assumption fails: a Lane B tool is somebody else's subprocess doing work
	// this daemon cannot characterise or undo. See WaitForDrain.
	toolsInFlight atomic.Int64

	// shutdownCtx is cancelled when the daemon begins shutting down. Only the
	// agent loop consults it, and only between steps: it is how a turn stops
	// starting NEW tool calls once shutdown has begun, which is what keeps
	// toolDrainGrace bounded to the one call already running.
	//
	// Nil means "never cancelled" (see shutdownContext), so every existing
	// Server literal, including the test ones, keeps working untouched.
	shutdownCtx context.Context

	// lspBridge manages the connection to native LSP servers (like gopls)
	// for precise AST/compiler-based definitions and references.
	lspBridge *LSPBridge
}

// shutdownContext returns the cancellation signal for long-running work,
// defaulting to a never-cancelled context on a Server that was built without
// one.
func (s *Server) shutdownContext() context.Context {
	if s.shutdownCtx == nil {
		return context.Background()
	}
	return s.shutdownCtx
}

// WaitForDrain blocks until every in-flight connection has finished, or until
// timeout elapses. It reports whether the drain completed.
//
// The caller must have closed the listener first: Serve's Accept loop exits on
// net.ErrClosed, and only then is the set of in-flight connections a fixed set
// that can actually reach zero. Calling this while still accepting would wait on
// a moving target.
//
// Before this, shutdown was `ln.Close(); os.Remove(socket)` and then main
// returned, which ends the process and every handler goroutine with it. Serve's
// semaphore bounded concurrency but nothing ever waited on it. A prompt cut that
// way is merely annoying, but an ApplyEditRequest is a multi-file write: cutting
// it mid-batch leaves some files written and some not, with the backup session
// half-populated. Undo can recover that, but only if the user knows to run it.
// AGENT MODE CHANGED THE PREMISE. Everything above was written when the worst
// a cut request could do was abandon a prompt (harmless) or half-write an edit
// batch (recoverable via the backup session). A turn that runs tools can be
// mid-tool-call, and a Lane B tool is an arbitrary subprocess doing arbitrary
// work -- so "5 seconds is generous" stops being true exactly when a tool is
// executing.
//
// Hence two graces rather than one. The ordinary timeout still applies to
// ordinary work; a turn with a tool actually running gets toolDrainGrace
// instead. It is not longer for its own sake: the loop stops starting NEW tool
// calls as soon as the context is cancelled, so this waits out at most the one
// call already in flight.
func (s *Server) WaitForDrain(timeout time.Duration) bool {
	if s.toolsInFlight.Load() > 0 && timeout < toolDrainGrace {
		timeout = toolDrainGrace
	}
	done := make(chan struct{})
	go func() {
		s.inFlight.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// route decides which tier handles the next request. preferredTier is the
// client's explicit models.json tier name (PromptRequest.Tier); when set and
// valid it wins. Otherwise promptKind may escalate to reasoning. An empty
// preferredTier and unrecognized promptKind resolve to the default tier.
func (s *Server) route(promptKind, preferredTier string) RouteDecision {
	if s.modelOverride != "" {
		return RouteDecision{Tier: "override", Slug: s.modelOverride, Reason: "manual override via --model flag"}
	}
	return Route(s.tierConfig(), RouteInput{HasExitSignal: false, PromptKind: promptKind, PreferredTier: preferredTier})
}

// Serve accepts connections until the listener is closed. Each connection is
// handled in its own goroutine so slow or streaming clients never block
// others.
//
// A buffered channel gates concurrency (FAIL-3, Gate 5): the accept loop
// otherwise spawns one unbounded goroutine per connection. The gate is
// non-blocking — a connection past the ceiling is rejected (closed)
// immediately rather than queued (which would just relocate the unbounded
// growth) or allowed to block the accept loop (which would freeze new-
// connection handling entirely). The slot is released with a defer so a
// panicking handler frees its slot too. A panic in a handler no longer
// propagates out of the goroutine either: handleConn now recovers it and
// contains it to the one connection (see handleConn's defer). This bounds how
// many connections run at once; it is not an auth control and never inspects
// who is connecting.
func (s *Server) Serve(ln net.Listener) {
	sem := make(chan struct{}, s.resolvedMaxConns())
	for {
		conn, err := ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				s.logger.Printf("accept error: %v", err)
			}
			return
		}
		select {
		case sem <- struct{}{}:
			// Add BEFORE the goroutine starts. Doing it inside would race
			// shutdown: WaitForDrain could observe a zero counter and report a
			// clean drain while this connection's handler had not yet begun.
			s.inFlight.Add(1)
			go func() {
				defer s.inFlight.Done()
				defer func() { <-sem }()
				s.handleConn(conn)
			}()
		default:
			s.logger.Printf("connection refused: at capacity (%d concurrent connections)", cap(sem))
			conn.Close()
		}
	}
}

// handleConn is the entry point for every accepted connection: it
// authenticates the peer and, only if that passes, hands off to serveConn for
// the handshake and request dispatch.
//
// Authentication happens before touching the connection for anything else
// (FAIL-3, Gate 3). Until this check, any process that could open the socket
// was treated as fully trusted; instead we confirm via the OS that the peer
// runs as this daemon's own UID, and refuse — before the handshake is read,
// before any request is decoded or dispatched — if it doesn't, or if the check
// itself fails. Fails closed. See authorizePeer.
func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()

	// Panic backstop (FAIL-3 scoped follow-up, given real urgency by C1). A
	// panic anywhere below — a bounds bug reaching a slice index, a nil
	// dereference in some handler, a future regression — used to propagate out
	// of this goroutine and terminate the whole daemon, dropping every other
	// in-flight client. Recover here so the blast radius is exactly this one
	// connection: it is logged and closed (the deferred Close above still runs
	// during unwinding), and the daemon keeps serving everyone else. This is
	// defense-in-depth, not a substitute for fixing the panics themselves (the
	// C1 boundary check removes the known embedder-response one at its source).
	defer func() {
		if r := recover(); r != nil {
			s.count(func(c *counters) { c.panicsRecovered.Add(1) })
			s.logger.Printf("recovered from panic while handling a connection: %v\n%s", r, debug.Stack())
		}
	}()

	if err := protocol.AuthorizePeer(conn); err != nil {
		s.count(func(c *counters) { c.peerAuthRefused.Add(1) })
		s.logger.Printf("connection refused: %v", err)
		return
	}

	s.serveConn(conn)
}

// serveConn runs the version handshake and dispatches the single request a
// connection carries. It is reached only after handleConn has authenticated
// the peer, so everything here may assume a same-UID, authorized caller — the
// dispatch logic is deliberately unchanged from before Gate 3. It does not
// close conn; handleConn owns the connection's lifecycle (see its defer).
func (s *Server) serveConn(conn net.Conn) {
	s.logger.Print("client connected")

	// THE CONNECTION'S CANCELLATION SIGNAL, derived from the daemon's so that a
	// shutdown reaches work that was previously started on context.Background()
	// and therefore could not be reached at all. Every cancellable thing this
	// connection starts hangs off this; the two things that must finish anyway
	// are named at their call sites and say why.
	//
	// WHAT THIS BUYS AND WHAT IT DOES NOT, measured rather than assumed, because
	// the obvious reading of it is wrong. A cancelled context reaches SQLite:
	// modernc.org/sqlite wires sqlite3_interrupt to ctx.Done (interruptOnDone,
	// sqlite.go:800), and it works -- a recursive CTE cancelled at 500 ms
	// returned at 511 ms. It does NOT stop the query that motivated this work.
	// An FTS5 trigram MATCH over a huge quoted phrase, cancelled at 500 ms,
	// returned after 51.32 s: sqlite3_interrupt is polled in the VDBE loop, and
	// that workload does its time somewhere that never polls it. So cancellation
	// here is correct plumbing that is INEFFECTIVE FOR EXACTLY ONE QUERY SHAPE,
	// and the only thing that stops that shape is not starting it. Both figures
	// are pinned by TestSQLiteCancellation_* so this stays a measurement.
	ctx, cancelConn := context.WithCancel(s.shutdownContext())
	defer cancelConn()

	// Bound how much this connection can make the daemon buffer, and how long
	// any single read/write may block, before the request is even decoded
	// (FAIL-3, Gate 5). Auth-independent: this caps resource use, not access.
	budget := s.resolvedMaxRequestBytes()
	lc := &limitedConn{
		Conn:        conn,
		remaining:   budget,
		idleTimeout: s.resolvedConnIdleTimeout(),
		// The approval channel may extend this connection's read budget, but
		// only by a fixed fraction of it, however many times it is asked.
		grantCeiling: budget / approvalGrantFraction,
	}
	dec := json.NewDecoder(lc)
	enc := json.NewEncoder(lc)

	var hsReq protocol.HandshakeRequest
	if err := dec.Decode(&hsReq); err != nil {
		s.logger.Printf("handshake read error: %v", err)
		return
	}

	if hsReq.ProtocolVersion != protocol.ProtocolVersion {
		s.count(func(c *counters) { c.versionMismatched.Add(1) })
		s.logger.Printf("rejecting client %q: protocol version %d != %d", hsReq.ClientName, hsReq.ProtocolVersion, protocol.ProtocolVersion)
		enc.Encode(protocol.HandshakeResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Ok:              false,
			Error: fmt.Sprintf("protocol version mismatch: daemon speaks v%d, client speaks v%d",
				protocol.ProtocolVersion, hsReq.ProtocolVersion),
		})
		return
	}

	// Constant-time. A bearer token is the ONLY thing standing in front of a
	// network listener, so an ordinary string compare — which returns on the
	// first differing byte — leaks the token's prefix through response timing.
	// Unreachable today (see protocol.TransportTCP: nothing selects TCP), but
	// this is the line that would be load-bearing the moment anything does, and
	// a timing-safe compare costs nothing.
	if s.tcpToken != "" && subtle.ConstantTimeCompare([]byte(hsReq.BearerToken), []byte(s.tcpToken)) != 1 {
		s.logger.Printf("rejecting client %q: missing or invalid bearer token", hsReq.ClientName)
		enc.Encode(protocol.HandshakeResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Ok:              false,
			Error:           "HTTP 401 Unauthorized: invalid or missing bearer token",
		})
		return
	}

	// WHOSE CHAT THIS CONNECTION IS ABOUT, from the name the client gave
	// (chatscope.go). Set on ctx here, before anything reads a chat, so the
	// handshake's own hydration below and every request after it see it.
	surface := surfaceOf(hsReq.ClientName)
	ctx = s.withFallback(withConnFlags(withWindow(withSurface(ctx, surface), windowFor(surface, hsReq.WindowID)), hsReq)) // headless.go, fallback.go
	s.noteWindowAndSweep(ctx)

	persisted, chatRev := s.loadPersistedHistoryAt(ctx)
	if err := enc.Encode(protocol.HandshakeResponse{
		ProtocolVersion:  protocol.ProtocolVersion,
		Ok:               true,
		DaemonVersion:    daemonVersion,
		PersistedHistory: persisted,
		NeedsAPIKey:      s.needsAPIKey(),
		Features:         s.features(),
		ChatRevision:     chatRev, HandshakeExtras: s.handshakeExtras(hsReq), // projectinstructions.go, taskoffer.go
	}); err != nil {
		s.logger.Printf("handshake write error: %v", err)
		return
	}
	s.logger.Printf("handshake ok with client %q", hsReq.ClientName)
	s.warmProvider() // a question usually follows: open its provider connection now (providerconn.go)

	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, errRequestTooLarge) {
			s.count(func(c *counters) { c.oversized.Add(1) })
			s.logger.Printf("rejecting oversized request (cap %d bytes)", s.resolvedMaxRequestBytes())
			return
		}
		s.count(func(c *counters) { c.malformed.Add(1) })
		s.logger.Printf("request read error: %v", err)
		return
	}

	// TRACE D1 (daemon/trace; compiled only with -tags trace, and on only with
	// MOCHIII_TRACE=1): this connection's turn id, carried on ctx, and one line
	// saying what kind of request it is. The kind comes from which keys the body
	// has; nothing else in it is read except the session name, which is recorded
	// as a hash, and a prompt's own turn id (PromptRequest.Trace) when it is valid.
	if trace.On() {
		tr := trace.NewTurnWithID(traceSessionOf(raw), traceTurnOf(raw))
		ctx = trace.With(ctx, tr)
		tr.Emit(trace.Event{Stage: trace.StageRequest, Status: trace.StatusOK, Tool: traceKindOf(raw).Tool()})
	}

	if isApplyEditRequest(raw) {
		var applyReq protocol.ApplyEditRequest
		if err := json.Unmarshal(raw, &applyReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Printf("apply-edit request decode error: %v", err)
			return
		}
		s.count(func(c *counters) { c.applies.Add(1) })
		if !s.handleApplyEdit(enc, applyReq) {
			s.count(func(c *counters) { c.appliesFailed.Add(1) })
		}
		return
	}

	if isUndoRequest(raw) {
		var undoReq protocol.UndoRequest
		if err := json.Unmarshal(raw, &undoReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Printf("undo request decode error: %v", err)
			return
		}
		s.count(func(c *counters) { c.undos.Add(1) })
		if !s.handleUndo(enc, undoReq) {
			s.count(func(c *counters) { c.undosFailed.Add(1) })
		}
		return
	}

	// Checked before the prompt path, like every other typed request. Until
	// this existed, {"status":true} decoded as a PromptRequest with no prompt
	// and came back "prompt is empty" — the daemon had no answer to "how are
	// you" because nothing had ever asked.
	if isStatusRequest(raw) {
		s.count(func(c *counters) { c.statuses.Add(1) })
		s.handleStatus(enc)
		return
	}

	// Before the prompt path like the rest, and deliberately NOT logged with its
	// payload: a ConnectRequest carries a provider key, and the one thing that
	// must never happen to it is being written down. See connect_handler.go.
	if isConnectRequest(raw) || isMCPRequest(raw) || isRulesRequest(raw) || isGitHubRequest(raw) || isLocalRequest(raw) || isInstructionsRequest(raw) || isFilesRequest(raw) { // handleConnectOrMCP
		var connectReq protocol.ConnectRequest
		if err := json.Unmarshal(raw, &connectReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("connect request decode error")
			return
		}
		s.handleConnectOrMCP(ctx, enc, raw, connectReq)
		return
	}

	if isSearchRequest(raw) {
		var searchReq protocol.SearchRequest
		if err := json.Unmarshal(raw, &searchReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Printf("search request decode error: %v", err)
			return
		}
		s.count(func(c *counters) { c.searches.Add(1) })
		s.handleSearch(ctx, enc, searchReq)
		return
	}

	// Before the prompt path like the rest: resume and delete change which chat
	// is current, so "chats" is a discriminator (requestfields.go).
	if isHistoryRequest(raw) {
		var historyReq protocol.HistoryRequest
		if err := json.Unmarshal(raw, &historyReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Printf("history request decode error: %v", err)
			return
		}
		s.count(func(c *counters) { c.histories.Add(1) })
		s.handleHistory(ctx, enc, historyReq)
		return
	}

	var promptReq protocol.PromptRequest
	if err := json.Unmarshal(raw, &promptReq); err != nil {
		s.count(func(c *counters) { c.malformed.Add(1) })
		s.logger.Printf("prompt read error: %v", err)
		return
	}

	// MODE IS VALIDATED HERE, at the first point the request's own content is
	// known, and the canonical form is written back so nothing downstream has to
	// repeat the parse.
	//
	// It is validated at all because the comparison it feeds used to be a bare
	// `mode != "plan"`, which is fail-OPEN: every string that was not exactly
	// that selected the full tool menu. "Plan" from a client that capitalises,
	// "planning" from one that guesses, or a field a future client misspells all
	// resolved to the menu containing sandbox_exec -- the user having asked, in
	// each case, for the mode that runs nothing. A mode the daemon cannot
	// interpret is now refused rather than interpreted permissively.
	//
	// See normalizeMode for why "auto" and "manual" are accepted: the wire field
	// is shared with the VS Code approval picker, and "auto" is what an ordinary
	// turn sends.
	normalizedMode, modeErr := normalizeMode(promptReq.Mode)
	if modeErr != nil {
		s.count(func(c *counters) { c.malformed.Add(1) })
		s.logger.Printf("rejecting prompt: %v", modeErr)
		traceRefused(ctx, ClassInvalidRequest) // TRACE D2
		// Ignored deliberately: the turn is already being refused, and a write
		// failure here means the client is gone -- which changes nothing about
		// what this branch does next, which is return.
		_ = enc.Encode(protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error:           modeErr.Error(),
			ErrorClass:      string(ClassInvalidRequest),
		})
		return
	}
	promptReq.Mode = normalizedMode
	// The long-task fields, fail-closed like the mode above.
	if err := validTaskRequest(promptReq); err != nil {
		s.count(func(c *counters) { c.malformed.Add(1) })
		s.logger.Printf("rejecting prompt: %v", err)
		traceRefused(ctx, ClassInvalidRequest) // TRACE D2
		_ = enc.Encode(protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error:           err.Error(),
			ErrorClass:      string(ClassInvalidRequest),
		})
		return
	}

	// ctrl+n. Before the spec is read: a reset uses no spec, so a spec file
	// deleted since must not make starting a new chat fail.
	if promptReq.Reset {
		s.count(func(c *counters) { c.resets.Add(1) })
		rev := s.resetPersistedHistory(s.scope(ctx))
		enc.Encode(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Done: true, ChatRevision: rev})
		return
	}

	// /task review and /task discard read or delete a saved task and call no
	// model, so they are answered before anything is routed or searched.
	if s.serveTaskAction(enc, promptReq) {
		return
	}

	// /budget and /budget more, likewise: the limits as they stand, and no model.
	if s.serveBudgetAction(enc, promptReq) {
		return
	}

	// THE ACTIVE SPEC (spec.go), read once for the whole turn. A spec the
	// request names but that cannot be read refuses the turn rather than
	// running unanchored: the user believes the work is being held to it.
	var spec *activeSpec
	if promptReq.Spec != "" || needsSpec(promptReq.Mode) {
		var specErr error
		switch realRoot, err := s.realWorkspaceRoot(); {
		case err != nil:
			specErr = err
		case promptReq.Spec == "":
			specErr = errors.New("there is no active spec to work from; choose one with /spec use <file>")
		default:
			spec, specErr = loadSpec(realRoot, promptReq.Spec)
		}
		if specErr != nil {
			s.logger.Printf("rejecting prompt: spec: %v", specErr)
			traceRefused(ctx, ClassInvalidRequest) // TRACE D2
			_ = enc.Encode(protocol.TokenResponse{
				ProtocolVersion: protocol.ProtocolVersion,
				Done:            true,
				Error:           "spec: " + specErr.Error(),
				ErrorClass:      string(ClassInvalidRequest),
			})
			return
		}
	}

	// Reject an empty prompt before anything is spent on it (Fix 14). Sending
	// `{}` used to produce a full, billed model call and a reply to nothing:
	// the daemon has no question to answer, the user is charged for asking it,
	// and the empty exchange is then persisted as conversation. Refused here,
	// at the first point the request's own content is known, so nothing
	// downstream — routing, retrieval, the model call, memory — runs at all.
	if strings.TrimSpace(promptReq.Prompt) == "" {
		s.count(func(c *counters) { c.emptyPrompts.Add(1) })
		s.logger.Print("rejecting empty prompt without calling the model API")
		traceRefused(ctx, ClassInvalidRequest) // TRACE D2
		enc.Encode(protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error:           "prompt is empty",
			ErrorClass:      string(ClassInvalidRequest),
		})
		return
	}

	// A SPENDING LIMIT ALREADY MET REFUSES THE QUESTION HERE, before anything
	// is routed, searched or sent: the point of the limit is that the next
	// question costs nothing until the person says to go on (spend.go).
	if stop := s.spend.reached(sessionID(promptReq.Session), 0); stop != nil {
		s.logger.Printf("refusing a prompt: %s is reached", stop.what())
		traceRefused(ctx, ClassSpendLimit) // TRACE D2
		_ = enc.Encode(protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error:           stop.refusal(),
			ErrorClass:      string(ClassSpendLimit),
			Spend:           s.spend.status(sessionID(promptReq.Session)),
		})
		return
	}

	s.count(func(c *counters) { c.prompts.Add(1) })
	s.logger.Printf("received prompt (%d bytes), calling model API", len(promptReq.Prompt))

	decision := s.route(promptReq.PromptKind, promptReq.Tier)
	s.logger.Printf("route tier=%s slug=%s reason=%s", decision.Tier, decision.Slug, decision.Reason)
	if s.serveSkillDraft(ctx, enc, hsReq, promptReq, decision) { // a skill from a finished task (skillpropose.go)
		return
	}

	history, fromStore := s.historyForTurn(ctx, promptReq, decision.Slug)
	if fromStore {
		s.logger.Print("the client's copy of the chat is behind the stored one (another client changed it); " +
			"answering from the stored chat")
	}
	historyOutcome := s.foldOrPrepare(ctx, enc, hsReq, &promptReq, decision, history, fromStore) // fold.go
	s.logHistory(historyOutcome)

	// WHAT CODE GOES IN BEFORE THE MODEL STARTS. An agent turn gets only what
	// the prompt points at exactly: it has search_code and searches when it
	// needs to (gatherDirectRefs). A plain turn has no tools, so it is searched
	// up front -- a follow-up together with the question it follows
	// (retrievalQueryFor).
	var outcome retrievalOutcome
	retrieval := trace.From(ctx).Begin(trace.StageRetrieval, trace.Tool{}, 0) // TRACE D3
	if s.agentModeEngaged(hsReq) {
		outcome = s.gatherDirectRefs(promptReq.Prompt)
	} else {
		outcome = s.gatherContext(ctx, retrievalQueryFor(promptReq.Prompt, historyOutcome.Messages))
	}
	retrieval.End(traceSkipStatus(outcome.Skipped), trace.ClassNone) // TRACE D3
	s.logRetrieval(outcome)

	grounding := buildGroundingInfo(outcome, s.workspace, promptReq.Workspace)
	if grounding.WorkspaceMismatch {
		s.logger.Printf("workspace mismatch: client expected %s, this daemon is grounding against %s", promptReq.Workspace, s.workspace)
	}
	// Sent before any tokens, as its own message, so a client can show
	// grounding status as soon as the turn starts rather than waiting for
	// the whole answer to finish streaming. History rides along on the same
	// message (Fix 13): it is decided at the same point, and a client that
	// silently lost its oldest turns deserves to know before the answer that
	// was written without them starts arriving.
	//
	// Degraded rides along for the same reason, one step further: a reduced
	// subsystem used to reach stderr and stop there, so a response served by a
	// half-working daemon was byte-identical to a healthy one. The user learns
	// it before the answer arrives, not never.
	if err := enc.Encode(protocol.TokenResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Grounding:       grounding,
		History:         buildHistoryInfo(historyOutcome),
		Degraded:        s.degradations(),
	}); err != nil {
		s.logger.Printf("grounding info write error: %v", err)
		return
	}

	// cleanPrompt is scrubbed of high-confidence secret shapes (see
	// daemon/scrub.go) before it's sent anywhere near the model API. Retrieved
	// chunk content (outcome.Chunks) is ALSO scrubbed now, but at a different
	// choke point: the same structural scrub() runs inside renderChunk when the
	// chunks are folded into augmentedPrompt below (Option A,
	// daemon/CHUNK_SCRUB_DESIGN.md §4). That matters because chunk content is
	// NOT local-only — the query embedding is computed locally (ONNX), but the
	// retrieved chunk text itself is POSTed to the hosted completion provider on
	// every grounded turn, so it needs the same protection the typed prompt
	// gets. Chunk scrubbing is PARTIAL: structural signatures only; opaque/novel
	// secrets are not yet closed (they await the warn-mode measurement below —
	// see logChunkScrub).
	cleanPrompt, redactions := scrub(promptReq.Prompt, s.noScrub())
	augmentedPrompt := cleanPrompt
	if !outcome.Skipped {
		augmentedPrompt = buildAugmentedUserMessage(cleanPrompt, outcome.Chunks, s.noScrub())
		// Measurement/notice pass over the exact chunks folded in above:
		// logs the structural redactions that renderChunk applied (kinds
		// only) and runs the deferred entropy/keyword detectors in log-only
		// warn-mode. This never changes augmentedPrompt.
		s.logChunkScrub(outcome.Chunks)
	}
	// What the client attached to this one question -- a command's output, files
	// it mentions (attachedoutput.go, attachedfile.go) -- before the redaction below.
	augmentedPrompt = s.withAttached(ctx, enc, cleanPrompt, augmentedPrompt, outcome, promptReq.Attached)
	// LITERAL CREDENTIAL REDACTION of the whole outgoing user message -- the
	// typed prompt AND the retrieved chunks folded into it -- after the heuristic
	// scrub above. Always on, even under --no-scrub: the daemon's own key, in any
	// form, must not reach the provider. A chunk is the likely carrier (a key
	// committed to a file the agent retrieves), which is why it is redacted here,
	// where the chunks have just been rendered in. See credscrub_apply.go.
	if cleaned, n := s.credRedact(augmentedPrompt); n > 0 {
		augmentedPrompt = cleaned
		s.logger.Printf("scrub: redacted %d occurrence(s) of this machine's own credential from the outgoing prompt", n)
	}
	// The plan directive is applied to the SYSTEM prompt below, not appended
	// here. See planModeSystemPrompt.
	if len(redactions) > 0 {
		kinds := redactionKinds(redactions)
		s.logger.Printf("scrub: redacted %d suspected secret(s): %s", len(redactions), kinds)
		// Sent before any tokens, as its own message -- same "notify the
		// client immediately, don't wait for the stream to finish" pattern
		// as the Grounding message just above. Kinds only, never the
		// matched text (see protocol.TokenResponse.Redactions).
		//
		// THIS NOTICE IS NOW TRUE, and it was not before 2026-09-13. A user
		// shown "redacted 1 secret" reasonably concludes the value did not
		// leave. Until item 1 landed, that conclusion was wrong from the next
		// turn onward: the raw prompt was persisted, re-hydrated at the next
		// handshake, and sent to the provider in full. The assurance was part
		// of the defect rather than a report of it -- worse than never having
		// scrubbed, because it bought silence.
		//
		// What makes it true is three controls, and the notice is only as good
		// as the weakest: persistTurn stores the scrubbed prompt (1a),
		// prepareHistory scrubs prior user turns on both the client-supplied
		// and hydration paths (1b), and the v4 migration purged rows written
		// before either existed (memory.go). Remove any one and this line goes
		// back to claiming more than it can deliver.
		if err := enc.Encode(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Redactions: kinds}); err != nil {
			s.logger.Printf("redaction notice write error: %v", err)
			return
		}
	}

	// A LONG TASK (longtask.go): a new one for a long-task mode, or the saved
	// one the request names. Opened before anything is spent, so a bad ID or a
	// task that is already running refuses the request rather than starting
	// work nobody asked for. Its goal is the SCRUBBED prompt: the ledger keeps
	// it and sends it again in every segment.
	var task *taskRun
	if isLongTaskMode(promptReq.Mode) || promptReq.Task != "" {
		refuse := func(msg string) {
			traceRefused(ctx, ClassInvalidRequest) // TRACE D2
			_ = enc.Encode(protocol.TokenResponse{
				ProtocolVersion: protocol.ProtocolVersion,
				Done:            true,
				Error:           msg,
				ErrorClass:      string(ClassInvalidRequest),
			})
		}
		if !s.agentModeEngaged(hsReq) {
			refuse("long tasks need agent mode (tools); start the daemon with models.agent.json, as ./run-tui.sh does")
			return
		}
		var taskErr error
		if task, taskErr = s.openTaskRun(promptReq, cleanPrompt, time.Now()); taskErr != nil {
			s.logger.Printf("rejecting prompt: task: %v", taskErr)
			refuse("task: " + taskErr.Error())
			return
		}
		defer s.releaseTask(task)
		promptReq.Mode = task.ledger.Mode
		s.logger.Printf("task %s: run %d, mode %s, budget %d min / $%.2f / %d calls in segments of %d",
			task.ledger.ID, task.ledger.Runs, task.ledger.Mode, task.budget.minutes, task.budget.usd,
			task.budget.calls, task.budget.segmentCalls)
	}

	// history/completion note: historyOutcome.Messages (built above from
	// the CLIENT-sent promptReq.History) is the ONLY history fed to the
	// model call. s.memory is a separate write-path-plus-hydration store —
	// it is never merged into this live context, only appended to below
	// (on success) and read back at the next connection's handshake (see
	// loadPersistedHistory). Merging it in here too would double the
	// conversation the model sees.
	routing := s.tierConfig().routingFor(decision.Tier)
	// The client's effort picker overrides the tier's reasoning_effort for this
	// turn. Same closed set the config accepts (reasoningEfforts); anything else
	// is a client bug, logged and dropped rather than sent to be refused.
	if e := promptReq.ReasoningEffort; e != "" {
		if slices.Contains(reasoningEfforts, e) {
			routing.reasoningEffort = e
		} else {
			s.logger.Printf("ignoring reasoning_effort %q from the client: not one of %s", e, strings.Join(reasoningEfforts, ", "))
		}
	}
	// AND SAY SO WHEN IT WILL NOT ARRIVE. The effort above is now set on the
	// routing, but this provider may have already refused the field for this
	// model, in which case body() drops it and the turn silently runs at the
	// model's default. Sent as its own message rather than on the grounding
	// message above, which is encoded before the tier -- and therefore the
	// model -- has been resolved.
	if _, apiBase := s.credentials(); apiBase != "" {
		if d, ok := effortDegradation(apiBase, decision.Slug, routing.reasoningEffort); ok {
			s.logger.Printf("reasoning_effort %q not sent: %s refused it for %s earlier in this session",
				routing.reasoningEffort, providerName(apiBase), decision.Slug)
			if err := enc.Encode(protocol.TokenResponse{
				ProtocolVersion: protocol.ProtocolVersion,
				Degraded:        []protocol.Degradation{d},
			}); err != nil {
				s.logger.Printf("effort notice write error: %v", err)
				return
			}
		}
	}
	// THE TURN'S BILL: every model call below -- the single call here, or an
	// agent turn's whole loop -- adds its usage report to this tally, and the
	// turn's final Done message carries the sum (usage.go; the TUI's /usage).
	ctx, tally := withUsageTally(s.withSkillTurn(ctx, hsReq, promptReq))
	tally.logger = s.logger // one line per call: host, tokens, cached, cost
	// ...and each call's bill toward the session's and the day's limits.
	tally.spend, tally.session, tally.limits = s.spend, sessionID(promptReq.Session), connFlagsOf(ctx).limits // headless.go

	var full strings.Builder
	reasoningBytes := 0
	// finishReason is captured from the stream's terminal SSE finish_reason via
	// onFinish below, then mapped to the Incomplete signal on the final Done
	// message (M1). It fires only on a successful stream, so the error path below
	// never reads it (an error is its own abnormal-end signal).
	finishReason := ""
	// streamWithRetry, not streamCompletion (Fix 10): transient failures are
	// retried with jittered backoff, and only while nothing has streamed yet --
	// see its doc comment for the two rules that decide.
	// buildChatMessages moved OUT of streamCompletion to here (Phase 3): the
	// provider seam now takes an already-built message list, because an agent
	// loop must append to one across iterations rather than have it rebuilt from
	// (systemPrompt, history, prompt) on every call. This single-turn path
	// builds exactly the list it always did.
	// Without the rules about things this request does not hold (promptrules.go).
	systemPrompt := systemPromptForTurn(s.systemPrompt,
		holdsRetrievedContext(historyOutcome.Messages, augmentedPrompt), s.hasThirdPartyServer())
	systemPrompt = s.withUserRulesFor(hsReq, planModeSystemPrompt(systemPrompt, promptReq.Mode)) // userrules.go
	if spec != nil {
		systemPrompt += "\n\n" + specAnchor(spec)
	}
	// The long task's method and mechanics, in the SYSTEM message: the same
	// words in every segment (taskmodes.go).
	if task != nil {
		systemPrompt += "\n\n" + longTaskDirective(task.ledger.Mode, task.budget.segmentCalls)
	}
	ctx, messages := s.withImages(ctx, enc, promptReq, s.withSkillRun(ctx, s.withRulesBesideTheQuestionFor(hsReq, buildChatMessages(systemPrompt, historyOutcome.Messages, augmentedPrompt)))) // images.go

	// Writing and checking specs are agent work: /spec needs propose_edit held
	// to specs/, and /spec check needs record_criterion. Without agent mode
	// neither exists, and a plain answer would look like one that worked.
	if (isDocMode(promptReq.Mode) || needsSpec(promptReq.Mode)) && !s.agentModeEngaged(hsReq) {
		traceRefused(ctx, ClassInvalidRequest) // TRACE D2
		_ = enc.Encode(protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error: docModeWork(promptReq.Mode) + " needs agent mode (tools); start the daemon with " +
				"models.agent.json, as ./run-tui.sh does",
			ErrorClass: string(ClassInvalidRequest),
		})
		return
	}

	// AGENT MODE FORK. Three conditions, all required (see agentModeEngaged):
	// the config enables it, and this client declared it can answer a mid-turn
	// approval. A client that did not gets the single-turn path below,
	// byte-identical to what it got before agent mode existed -- which is what
	// makes shipping the loop safe before every client can render it.
	//
	// A GREETING IS ANSWERED AS ONE (smalltalk.go): a line of system message, no
	// tools, no history -- in agent mode and out of it. Only an ordinary turn:
	// a mode, a spec, a task or a pipeline is something the user set up to do
	// work, and a file the message points at is something to read.
	greeting := promptReq.Mode == "" && spec == nil && task == nil && len(promptReq.Pipeline) == 0 &&
		len(outcome.Chunks) == 0 && isGreetingOnly(cleanPrompt)
	if greeting {
		messages = buildChatMessages(greetingSystemPrompt, nil, cleanPrompt)
		s.logger.Printf("a greeting (%d bytes): answered without tools, history or the full system prompt", len(cleanPrompt))
	}
	if s.agentModeEngaged(hsReq) && !greeting && s.localModelTakesTools(decision.Slug) { // localprofile.go
		// dec and lc go with enc because agent mode is the one path that reads
		// from the client AFTER its request: an approval answer comes back on
		// this same connection, needs this same decoder, and needs lc to widen
		// the idle deadline to human scale for the duration of the ask.
		s.runAgentTurn(withClientName(withClientCaps(ctx, hsReq), hsReq), enc, dec, lc, promptReq, decision.Slug, messages, routing, &full, spec, task)
		return
	}

	// The turn's own context, cancelled by the first write that fails
	// (turnwriter.go): a client that hung up while the model was still thinking
	// used to be noticed only at the first answer token, after every thinking
	// token had been generated and billed.
	ctx, tw := newFallbackTurnWriter(ctx, enc) // fallback.go: the answer says when the backup gave it
	defer tw.done()

	// No tools on this path. Agent mode has its own entry point; passing nil
	// here is what keeps the request body byte-identical to the pre-tools one.
	// And with no tools there is no web tool, so the rules about using one go
	// (promptrules.go) -- the same step the agent loop takes for its menu.
	messages = s.withoutUnofferedWebRules(messages, false)
	apiKey, apiBase := s.credentials()
	ask := func() error {
		mc := trace.From(ctx).BeginModelCall() // TRACE D4: nil when tracing is off, and the token callback below is then one nil check
		_, err := streamWithRetry(ctx, apiBase, apiKey, decision.Slug, messages, nil, routing,
			func(token string) error {
				if mc != nil { // TRACE D4
					mc.Token()
				}
				full.WriteString(token)
				return tw.write(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Token: token})
			},
			func(provider string) {
				s.logger.Printf("model API served by provider=%q (zdr=%t data_collection=%s allow_fallbacks=%t)", provider, routing.ZDR, routing.DataCollection, routing.AllowFallbacks)
				// Surface the same already-observed value to the client on its own
				// message (E1). It rides here rather than on the pre-token Grounding
				// message because the provider is not known until the response
				// stream starts — onProvider fires at most once, at or before the
				// first token. A write error is not returned, exactly like the
				// reasoning callback below: this is optional observability. Never
				// carries a fallback-vs-primary claim or a ZDR verdict — just
				// "served by X".
				_ = tw.write(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Provider: provider})
			},
			// Reasoning tokens go out on their own field, NEVER into `full` (Fix 14).
			// `full` is what gets parsed for SEARCH/REPLACE blocks and written to
			// conversation memory, so folding thinking into it would let a model's
			// musings about an edit be mistaken for the edit, and would persist
			// commentary as if it were the answer. A write error here is not
			// returned, but it still stops the turn: tw.write cancels the context,
			// and a model that is only thinking writes nothing else to fail.
			func(reasoning string) {
				reasoningBytes += len(reasoning)
				_ = tw.write(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Reasoning: reasoning})
			},
			// onFinish: record the terminal finish_reason so the final Done message can
			// flag a cut-off answer (M1). Fires at most once, on success only; a plain
			// assignment, no wire write of its own -- the signal rides the Done message.
			func(reason string) {
				finishReason = reason
			},
			s.logger,
		)
		if mc != nil { // TRACE D4
			mc.End(traceModelErrClass(err))
		}
		return err
	}
	err := ask()
	// AN EMPTY REPLY IS NOT AN ANSWER, ON THIS PATH EITHER -- for the one kind
	// of turn it took over from the agent loop. A greeting used to run in the
	// loop, which asks again when a provider sends back no text (measured: twice
	// in sixteen trials, agentloop.go), and moving it here took that away: FOUND
	// 2026-10-08 by the end-to-end suite, "hello" answered with nothing at all.
	// Asked again up to the loop's own three times, then reported below, never
	// passed off as an answer. Every other turn on this path is as it was.
	emptyGreeting := func() bool {
		return greeting && err == nil && full.Len() == 0 && finishReason != protocol.IncompleteLength
	}
	for again := 2; emptyGreeting() && again <= maxEmptyGreetingReplies; again++ {
		s.logger.Printf("a greeting was answered with an empty reply; asking again (%d of %d)", again, maxEmptyGreetingReplies)
		err = ask()
	}
	if reasoningBytes > 0 {
		s.logger.Printf("model API: streamed %d byte(s) of reasoning alongside the answer", reasoningBytes)
	}
	if err != nil && tw.clientGone() {
		// THE INTERRUPT PATH, as quiet as the agent turn's: nobody is left to
		// send a Done to, and a turn the user stopped is not persisted.
		s.logger.Printf("the client went away mid-answer; stopped after %d byte(s) of reasoning and %d of answer",
			reasoningBytes, full.Len())
		s.stopped.hold(tally.report(decision.Slug, s.contextWindowFor(decision.Slug)))
		return
	}
	if err != nil {
		// The Gate-7 split, now with a class attached (Fix 9). The full upstream
		// error — provider base URL, HTTP status, response body, raw transport
		// text — goes to the local log for the operator via Detail(); the socket
		// caller gets ModelError's client-safe message plus a stable class it can
		// branch on. Being specific about the KIND of failure is not a licence to
		// disclose its shape: the class is derived from upstream detail and never
		// carries it. ModelError.Error() is the safe form precisely so a future
		// %v here cannot leak by accident.
		modelErr := asModelError(err)
		s.logger.Printf("model API error: %s", modelErr.Detail())
		traceDone(ctx, string(modelErr.Class), nil) // TRACE D9
		_ = s.sendDone(enc, protocol.TokenResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Done:            true,
			Error:           modelErr.Error() + s.quietModelHint(decision.Slug, modelErr.Class),
			ErrorClass:      string(modelErr.Class),
			KeyReplaceable:  keyReplaceable(modelErr),
			Usage:           tally.report(decision.Slug, s.contextWindowFor(decision.Slug)),
			Spend:           tally.spendReport(),
		})
		return
	}

	blocks, rejections := s.parseAndLogEditBlocks(full.String())
	// This path has no tools at all, so before this line plan mode was a prompt
	// string and nothing else: a client without CapToolApproval got the
	// directive, no filter, and every edit block the model produced.
	if isPlanMode(promptReq.Mode) {
		blocks, rejections = planModeWithholdEdits(blocks, rejections)
	}
	incomplete := incompleteInfoFor(finishReason)
	if incomplete != nil {
		s.logger.Printf("stream ended early: finish_reason=%q (answer cut off)", finishReason)
	}
	if emptyGreeting() {
		s.logger.Printf("a greeting was answered with an empty reply %d times in a row", maxEmptyGreetingReplies)
		incomplete = &protocol.IncompleteInfo{Reason: protocol.IncompleteProviderError, Detail: "the model sent back an empty answer three times in a row. Ask again, or pick another model with /model."}
	} else if incomplete == nil && full.Len() == 0 { // any other empty answer is SAID too: it left "thinking" on screen with no word (2026-11-19)
		s.logger.Print("the model returned an empty answer; the client is told so")
		incomplete = &protocol.IncompleteInfo{Reason: protocol.IncompleteProviderError, Detail: "the model sent back an empty answer. Ask again, or pick another model with /model."}
	}
	// SAVED BEFORE THE DONE, so the Done can say where the chat now stands
	// (markChatRevision) -- and so a client that acts on the Done at once, with
	// /save or a question from another window, finds this exchange already in
	// the chat rather than racing it there. After the empty-greeting check
	// above, so what is persisted carries that incomplete reason too.
	persist := trace.From(ctx).Begin(trace.StagePersist, trace.Tool{}, 0) // TRACE D9
	before, after := s.persistTurnIn(ctx, s.scope(ctx), promptReq.Prompt, full.String(), incomplete)
	persist.End(trace.StatusOK, trace.ClassNone) // TRACE D9
	traceDone(ctx, "", incomplete)               // TRACE D9
	done := protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Done: true, EditProposals: editProposalsFromBlocks(blocks), EditRejections: rejections, Incomplete: incomplete,
		Usage: tally.report(decision.Slug, s.contextWindowFor(decision.Slug)), Spend: tally.spendReport()}
	markChatRevision(&done, promptReq.ChatRevision, before, after)
	_ = s.sendDone(enc, done)
	s.logger.Print("stream complete")
}

// isApplyEditRequest sniffs whether raw is an ApplyEditRequest (identified
// by the presence of its "edit" key) rather than a PromptRequest, so one
// connection can carry either message right after a successful handshake
// with no wire-level discriminator field or protocol version bump — older
// clients only ever send PromptRequest-shaped JSON, which has no "edit"
// key, so this always falls through to the existing prompt path for them.
//
// The key is matched EXACTLY (requestfields.go): {"EDIT":{...}} used to sniff
// true here through Go's case-insensitive struct-tag matching, routing a body
// OpenRouter-style exact parsers would read differently.
func isApplyEditRequest(raw json.RawMessage) bool {
	fields, ok := requestFields(raw)
	if !ok {
		return false
	}
	var edit protocol.EditBlockWire
	return hasObjectKey(fields, "edit", &edit)
}

// handleApplyEdit runs an ApplyEditRequest through the same editapply core
// the CLI's `edits apply` and the TUI's edit-review flow use — PrepareEdit
// (exact-match, ambiguity-refuse, workspace confinement, secret-file
// refusal, syntax gate), then Apply (backup + write) only if PrepareEdit
// succeeds. Workspace resolution always uses this daemon's own configured
// s.workspace, never req.Workspace (same convention as PromptRequest —
// see its doc comment), so a client can't redirect writes elsewhere by
// lying about its workspace. Any failure at any stage is reported as
// Applied: false with that stage's error verbatim — the identical string
// PrepareEdit/Apply would produce for the CLI or TUI — and no file is
// written, since Apply is only called after PrepareEdit has already
// succeeded.
// The bool return says whether the edit LANDED. It exists so serveConn can count
// failures in one place instead of at each of the four refusal returns below --
// a counter placed per-return is a counter that a future fifth return silently
// escapes.
func (s *Server) handleApplyEdit(enc *json.Encoder, req protocol.ApplyEditRequest) (applied bool) {
	realRoot, err := editapply.ResolveRealWorkspaceRoot(s.workspace)
	if err != nil {
		s.logger.Printf("apply-edit: resolving workspace root: %v", err)
		enc.Encode(protocol.ApplyEditResponse{ProtocolVersion: protocol.ProtocolVersion, Applied: false, Error: s.socketSafeError(err)})
		return false
	}

	// Serialize the entire read-modify-write + backup/prune span per workspace
	// (FAIL-3, Gate 6). Acquired here, after the root is resolved (a read-only
	// resolve that needs no lock and supplies the key), and held across
	// PrepareEdit's read, backup-dir resolution's prune, and Apply's write +
	// backup copies — so a concurrent Apply or Undo on this workspace cannot
	// interleave. Released on every return path via defer.
	defer s.lockWorkspace(realRoot)()

	block := editapply.EditBlock{FilePath: req.Edit.FilePath, Search: req.Edit.Search, Replace: req.Edit.Replace}
	prepared, err := editapply.PrepareEditAnywhere(realRoot, block)
	if err != nil {
		s.logger.Printf("apply-edit: refused %s: %v", block.FilePath, err)
		enc.Encode(protocol.ApplyEditResponse{ProtocolVersion: protocol.ProtocolVersion, Applied: false, Error: s.socketSafeError(err, realRoot)})
		return false
	}

	backupDir, err := resolveBackupSessionDir(realRoot, req.BackupSessionDir)
	if err != nil {
		s.logger.Printf("apply-edit: creating backup dir: %v", err)
		enc.Encode(protocol.ApplyEditResponse{ProtocolVersion: protocol.ProtocolVersion, Applied: false, Error: s.socketSafeError(err, realRoot)})
		return false
	}

	if err := editapply.Apply(realRoot, prepared, backupDir); err != nil {
		s.logger.Printf("apply-edit: failed %s: %v", block.FilePath, err)
		enc.Encode(protocol.ApplyEditResponse{ProtocolVersion: protocol.ProtocolVersion, Applied: false, Error: s.socketSafeError(err, realRoot)})
		return false
	}

	s.logger.Printf("apply-edit: applied %s (backup: %s)", block.FilePath, backupDir)

	// Success path only, and still under the workspace lock (Fix 5): bring the
	// index in line with what was just written, so the next turn reasons about
	// the edited file rather than whatever `index` last saw. Never reached from
	// a refusal or a failed apply — those left the file untouched.
	s.reindexAfterApply(realRoot, block.FilePath)

	// SyntaxNote and MatchNote come from the SAME Prepared this function already
	// gated on, so there is no second evaluation and no way for the note to
	// describe a different decision than the one that was acted on. Before this,
	// both were computed, used for the refusal decision, and then dropped on the
	// floor at exactly this line -- the socket was the only apply path that
	// discarded them, which is why VS Code was the only surface that could not
	// show them.
	enc.Encode(protocol.ApplyEditResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Applied:         true,
		BackupDir:       backupDir,
		SyntaxNote:      prepared.SyntaxNote,
		MatchNote:       prepared.MatchNote,
	})
	return true
}

// resolveBackupSessionDir returns the backup session directory Apply should
// use for this request: existing, if it names a directory this daemon
// already created for realWorkspaceRoot (i.e. a BackupDir a prior
// ApplyEditResponse returned to the same client, echoed back via
// ApplyEditRequest.BackupSessionDir) — this is how several blocks applied
// over separate connections in one client-side review share a single
// backup session, matching the CLI/TUI's in-process backupDir reuse (see
// editapply.BackupOriginal's idempotency doc). Otherwise (empty, or a value
// that doesn't check out) a fresh session directory is created, identical
// to the pre-existing per-request behavior.
func resolveBackupSessionDir(realWorkspaceRoot, existing string) (string, error) {
	if existing != "" && isWorkspaceBackupSessionDir(realWorkspaceRoot, existing) {
		return existing, nil
	}
	return editapply.NewBackupSessionDir(realWorkspaceRoot)
}

// isWorkspaceBackupSessionDir reports whether dir is an existing directory
// confined to realWorkspaceRoot/.mochiii/backups. A well-behaved
// client only ever echoes back a path this daemon itself issued, but this
// check is still applied so a stale, malformed, or crafted value can never
// redirect backup writes outside the intended tree — the same confinement
// discipline ResolveSafeTargetPath applies to edit targets.
func isWorkspaceBackupSessionDir(realWorkspaceRoot, dir string) bool {
	backupsRoot := filepath.Join(realWorkspaceRoot, ".mochiii", "backups")
	rel, err := filepath.Rel(backupsRoot, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// isUndoRequest sniffs whether raw is an UndoRequest (identified by the
// presence of its "undo" key, mirroring isApplyEditRequest's peek-for-"edit"
// approach) rather than a PromptRequest. UndoRequest always serializes
// "undo" (no omitempty, see its doc comment), so a real one is always
// caught here; older clients that don't know this message only ever send
// PromptRequest-shaped JSON, which has no "undo" key, so they always fall
// through to the prompt path unaffected.
//
// The key is matched EXACTLY (requestfields.go). This is the sniffer that most
// needed it: {"UNDO":true} used to route here, and undo restores files from
// backup over the user's current work.
func isUndoRequest(raw json.RawMessage) bool {
	fields, ok := requestFields(raw)
	if !ok {
		return false
	}
	return hasBoolKey(fields, "undo")
}

// handleUndo runs an UndoRequest through the exact same runUndoSession the
// CLI's `edits undo` already uses — no restore logic is reimplemented here.
// Workspace resolution always uses this daemon's own configured s.workspace,
// never req.Workspace, same convention as every other request type.
//
// When req.BackupSessionDir is supplied, it must be a directory this daemon
// itself could have issued (confined to the workspace's backups tree, still
// present on disk) — reusing isWorkspaceBackupSessionDir verbatim, the same
// check ApplyEditRequest's BackupSessionDir goes through. Unlike the apply
// path, a value that fails this check is a hard refusal, not a fallback: an
// unrecognized session has no sensible "undo something else instead"
// behavior. An empty BackupSessionDir instead resolves to the most recent
// session, via the same resolveBackupSession the CLI uses.
//
// force is always false and in is always empty here: a socket client has no
// controlling terminal to answer runUndoSession's "overwrite anyway? [y/N]"
// prompt, so a file that changed since the apply run is always left guarded
// rather than silently forced — the same safe default the CLI gets by just
// pressing enter. Guarded files are returned to the caller, never hidden.
// The bool return says whether the undo completed, for the same reason
// handleApplyEdit has one.
func (s *Server) handleUndo(enc *json.Encoder, req protocol.UndoRequest) (reverted bool) {
	realRoot, err := editapply.ResolveRealWorkspaceRoot(s.workspace)
	if err != nil {
		s.logger.Printf("undo: resolving workspace root: %v", err)
		enc.Encode(protocol.UndoResponse{ProtocolVersion: protocol.ProtocolVersion, Error: s.socketSafeError(err)})
		return false
	}

	// Serialize per workspace (FAIL-3, Gate 6): held across session validation
	// and every restore write, and mutually exclusive with a concurrent Apply on
	// the same workspace — whose prune would otherwise delete this session out
	// from under the walk, and whose write would otherwise defeat the
	// "unchanged since apply" guard. Released on every return path via defer.
	defer s.lockWorkspace(realRoot)()

	backupsRoot := filepath.Join(realRoot, ".mochiii", "backups")

	var sessionDir string
	if req.BackupSessionDir != "" {
		if !isWorkspaceBackupSessionDir(realRoot, req.BackupSessionDir) {
			s.logger.Printf("undo: refused unrecognized session dir %q (under %s)", req.BackupSessionDir, backupsRoot)
			enc.Encode(protocol.UndoResponse{
				ProtocolVersion: protocol.ProtocolVersion,
				Error:           s.scrubPaths(fmt.Sprintf("backup session %q not found under %s", req.BackupSessionDir, backupsRoot), realRoot),
			})
			return false
		}
		sessionDir = req.BackupSessionDir
	} else {
		sessionDir, err = resolveBackupSession(backupsRoot, "")
		if err != nil {
			s.logger.Printf("undo: resolving latest session: %v", err)
			enc.Encode(protocol.UndoResponse{ProtocolVersion: protocol.ProtocolVersion, Error: s.socketSafeError(err, realRoot)})
			return false
		}
	}

	restored, removed, guarded, err := runUndoSession(realRoot, sessionDir, false, strings.NewReader(""), io.Discard, s.logger)
	if err != nil {
		// Report the count and the guarded list ALONGSIDE the error, never
		// instead of it (Fix 2). This used to send a bare error with Restored
		// left at zero, which told the client nothing had been reverted while
		// runUndoSession's file-by-file walk had in fact already reverted part
		// of the workspace. runUndoSession is all-or-nothing now, so restored
		// is normally 0 here — but it is the real count when the batch failed
		// during its commit phase, and the client must be told the truth about
		// disk in that case rather than a convenient zero.
		s.logger.Printf("undo: restoring %s: %v (restored %d, guarded %d)", sessionDir, err, restored, len(guarded))
		enc.Encode(protocol.UndoResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Restored:        restored,
			Removed:         removed,
			Guarded:         guarded,
			SessionDir:      sessionDir,
			Error:           s.socketSafeError(err, realRoot),
		})
		return false
	}

	// "reverted", not "restored": a session that created files reverts them by
	// deleting them, and runUndoSession has already logged the per-shape
	// breakdown (Fix C).
	s.logger.Printf("undo: reverted %d file(s) from %s (%d restored, %d removed, %d guarded)",
		restored, sessionDir, restored-removed, removed, len(guarded))
	enc.Encode(protocol.UndoResponse{
		ProtocolVersion: protocol.ProtocolVersion,
		Restored:        restored,
		Removed:         removed,
		Guarded:         guarded,
		SessionDir:      sessionDir,
	})
	return true
}

// isSearchRequest sniffs whether raw is a SearchRequest (identified by the
// presence of its "search" key), mirroring isUndoRequest's peek-for-"undo"
// approach. SearchRequest always serializes "search" (no omitempty, see its
// doc comment), so a real one is always caught here; older clients that
// don't know this message only ever send PromptRequest-shaped JSON, which
// has no "search" key, so they always fall through to the prompt path
// unaffected.
//
// The key is matched EXACTLY (requestfields.go).
func isSearchRequest(raw json.RawMessage) bool {
	fields, ok := requestFields(raw)
	if !ok {
		return false
	}
	return hasBoolKey(fields, "search")
}

// defaultSearchLimit caps how many results a SearchRequest returns when the
// client doesn't specify one (Limit <= 0) -- the same "client omits it,
// daemon picks a sensible default" shape as maxHistoryTurns (history.go),
// though kept as its own constant since the two aren't the same concept
// (recent conversation turns to replay to the model vs. search hits to show
// a human).
const defaultSearchLimit = 20

// handleSearch runs a SearchRequest through MemoryStore.SearchTurns — no
// search logic lives here, this only resolves the workspace, applies the
// default limit, and translates the result to wire types. Workspace
// resolution always uses this daemon's own configured s.workspace, never
// req.Workspace, same convention as every other request type: a client
// can't search another workspace's history by lying about which one it's
// asking for.
//
// s.memory == nil (cross-session memory unavailable — see setupMemoryStore)
// is reported as an explicit Error, not a silent empty result set: an empty
// Results slice must always mean "searched and found nothing" (SearchTurns's
// own no-match-is-not-an-error contract), never "couldn't search at all" —
// the same "never let two different outcomes look identical" instinct
// UndoResponse.Guarded exists for.
func (s *Server) handleSearch(ctx context.Context, enc *json.Encoder, req protocol.SearchRequest) {
	if s.memory == nil {
		enc.Encode(protocol.SearchResponse{
			ProtocolVersion: protocol.ProtocolVersion,
			Error:           "conversation memory is not available",
		})
		return
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}

	hits, err := s.memory.SearchTurns(ctx, s.scope(ctx), req.Query, limit)
	if err != nil {
		s.logger.Printf("search: %v", err)
		enc.Encode(protocol.SearchResponse{ProtocolVersion: protocol.ProtocolVersion, Error: s.searchClientError(err, len(req.Query))})
		return
	}

	results := make([]protocol.SearchResult, len(hits))
	for i, h := range hits {
		results[i] = protocol.SearchResult{Role: h.Role, Snippet: h.Snippet, CreatedAt: h.CreatedAt}
	}
	s.logger.Printf("search: %d result(s) for query (%d bytes)", len(results), len(req.Query))
	enc.Encode(protocol.SearchResponse{ProtocolVersion: protocol.ProtocolVersion, Results: results})
}

// searchClientError turns a search failure into the string the client is shown.
//
// TWO FIXES MEET HERE. First, this handler was the ONLY one putting err.Error()
// on the wire verbatim: handleApplyEdit and handleUndo both route through
// socketSafeError, which scrubs absolute paths and unifies the
// existence/permission oracle. Nothing leaked a path today, because
// SearchTurns' errors happen not to carry one -- but "no path in today's error
// set" is not a control, and the next error added here would have had one.
//
// Second, a refused query has to say WHAT HAPPENED AND WHAT TO DO. A bound the
// user cannot see is indistinguishable from a broken search, and "query exceeds
// the maximum searchable length" alone tells them nothing actionable. The two
// refusals below name the limit, the actual length, and the next move.
func (s *Server) searchClientError(err error, queryLen int) string {
	switch {
	case errors.Is(err, errLexicalQueryTooLong):
		return fmt.Sprintf("search query is %d characters and the limit is %d. "+
			"Search for a distinctive phrase from what you are looking for rather than pasting the whole text.",
			queryLen, maxLexicalQueryChars)
	case errors.Is(err, errQueryHasNUL):
		return "search query contains a NUL byte, which the search index cannot represent. " +
			"Remove it, or search for a phrase from the surrounding text."
	default:
		return s.socketSafeError(err)
	}
}

// loadPersistedHistory returns this daemon's cross-session conversation
// memory for its own workspace (most recent maxHistoryTurns, oldest
// first), or nil if memory is unavailable or empty. Included in every
// HandshakeResponse — see the doc comment on
// protocol.HandshakeResponse.PersistedHistory for who's actually meant to
// consume it (only a client's own startup/preflight connection).
// Rows are re-validated on the way out with the same validTurn predicate
// prepareHistory applies to client-supplied turns (Fix 13), so a row written
// before the write-side guard existed — an empty assistant turn from a
// zero-content upstream response — can't re-hydrate a client's transcript and
// ride back in as history. prepareHistory would refuse it again on the return
// trip; filtering here means the client never displays it either.
func (s *Server) loadPersistedHistory(ctx context.Context) []protocol.Turn {
	turns, _ := s.loadPersistedHistoryAt(ctx)
	return turns
}

// loadPersistedHistoryAt is loadPersistedHistory plus the chat revision those
// turns are (chatsync.go): the generation read before them, and the newest id
// read with them. Empty when memory is unavailable.
func (s *Server) loadPersistedHistoryAt(ctx context.Context) ([]protocol.Turn, string) {
	if s.memory == nil {
		return nil, ""
	}
	sc := s.scope(ctx)
	gen := s.chatOf(sc).gen.Load()
	turns, last, err := s.memory.loadRecentTurnsAt(ctx, sc, maxHistoryTurns, s.noScrub())
	if err != nil {
		s.logger.Printf("loading persisted history: %v", err)
		return nil, ""
	}
	rev := chatRevision{epoch: chatEpochFor(sc), gen: gen, last: last}.String()
	kept := make([]protocol.Turn, 0, len(turns))
	for _, t := range turns {
		if validTurn(t) {
			kept = append(kept, t)
		}
	}
	if dropped := len(turns) - len(kept); dropped > 0 {
		s.logger.Printf("persisted history: dropped %d invalid/empty turn(s) on load", dropped)
	}
	if len(kept) == 0 {
		return nil, rev
	}
	return kept, rev
}

// persistTurn appends the just-completed exchange to cross-session memory,
// write-through: the user's prompt SCRUBBED, and the assistant's full answer.
//
// "Raw" used to appear in this sentence and it did two jobs, only one of which
// was ever argued. RAW-VS-AUGMENTED is the justified one: the grounding-
// augmented prompt is not stored, because retrieved context is re-derived fresh
// every turn and is not something to remember. RAW-VS-SCRUBBED was never
// mentioned, and the prompt was stored with its secrets intact -- so a reader
// checking what this function keeps met a considered-sounding decision about
// one question and silence on the other (memo item 1, F-2).
//
// THE SCRUB IS HERE RATHER THAN AT THE CALL SITE, and that is not tidiness.
// The memo's fix said "one identifier at server.go:707". There are TWO callers:
// the single-turn path there and the AGENT path at agentturn.go:284, both
// passing promptReq.Prompt. Changing the one the memo named would have left
// every agent turn storing secrets verbatim. A control that each caller has to
// remember is a control that the next caller forgets. Called
// only after streamCompletion has already returned successfully, so a
// mid-stream failure (including a client disconnecting before the answer
// finished) never persists a truncated answer as if it were complete.
// An EMPTY answer is never written (Fix 14). A zero-content upstream response
// used to be persisted as an empty assistant turn, which then re-hydrated into
// the client's transcript at the next handshake and rode along in every later
// request — one bad response permanently seated in the context window, teaching
// the model that an empty answer is an acceptable shape. This is the write-side
// half of that fix; prepareHistory/loadPersistedHistory hold the read side
// (history.go), which is what cleans up rows written before this guard existed.
// Both halves are deliberate: neither alone covers the other's case.
//
// The user's prompt is dropped with it rather than stored alone — a question
// with no answer is not an exchange, and persisting half of one would leave
// memory claiming the assistant simply never replied.
// A CUT-OFF ANSWER IS PERSISTED AS CUT OFF. The doc above promises a truncated
// answer is never stored as if it were complete, and it held for the case it
// was written about -- a mid-stream failure, which returns an error and never
// reaches here. It did NOT hold for the case that actually happens: a stream
// that ends early on finish_reason (or an agent turn stopped by a budget) is a
// SUCCESSFUL stream, so it landed in memory indistinguishable from a finished
// reply, re-hydrated at the next session's handshake, and was fed back to the
// model forever after as a complete thought it had chosen to end there.
//
// The note is appended to the stored content rather than kept in a column
// beside it, deliberately: memory rows are re-validated through prepareHistory
// on the way out (LoadRecentTurns), the wording is the daemon's either way, and
// baking it in means the fact cannot be separated from the text it qualifies by
// any later reader -- including one that predates this field. Requires no
// migration, and a hydrated turn carries no Incomplete slug, so it cannot be
// annotated twice.
//
// It returns the chat's revision just before and just after the save
// (chatsync.go), read under historyMu so nothing else lands between them; both
// are the same when nothing was saved, and empty when memory is unavailable.
func (s *Server) persistTurn(sc chatScope, prompt, answer string, incomplete *protocol.IncompleteInfo) (before, after string) {
	if s.memory == nil {
		return "", ""
	}
	if strings.TrimSpace(answer) == "" {
		s.logger.Print("not persisting turn: the model returned an empty answer")
		s.chatOf(sc).mu.Lock()
		defer s.chatOf(sc).mu.Unlock()
		rev := s.chatRevisionLocked(context.Background(), sc)
		return rev, rev
	}
	if incomplete != nil {
		if note := incompleteHistoryNote(incomplete.Reason); note != "" {
			answer += note
		}
	}
	// Item 1a. The same scrub() the wire path runs, with the same --no-scrub
	// escape hatch, so what is remembered matches what was sent. Only the
	// user's prompt: scrubbing the ASSISTANT's answer is item 1c, which the
	// daemon/ owner declined on 2026-09-13 -- a prior answer that legitimately
	// contained a key-shaped string would come back redacted and the model
	// would be confused about its own earlier reply.
	//
	// s.noScrub(), NOT `s.cfg == nil || s.cfg.NoScrub`. The first draft of this
	// line wrote the latter, which FAILS OPEN: a nil config would have disabled
	// scrubbing rather than enabling it. s.noScrub() is `s.cfg != nil &&
	// s.cfg.NoScrub`, so an absent config scrubs. Reusing the accessor instead of
	// re-deriving the condition is the point -- the re-derivation is where the
	// polarity got inverted.
	prompt, _ = scrub(prompt, s.noScrub())
	// DELIBERATELY NOT THE CONNECTION'S CONTEXT. This runs after the answer is
	// complete, and the commonest way to reach it is a turn the user interrupted
	// -- which is precisely when the connection's context is already cancelled.
	// Threading it here would mean that pressing stop silently discarded the
	// exchange from cross-session memory. "Work this client asked for" and "work
	// that must finish once started" are different states and must not share a
	// cancellation signal.
	ctx := context.Background()
	s.chatOf(sc).mu.Lock()
	defer s.chatOf(sc).mu.Unlock()
	before = s.chatRevisionLocked(ctx, sc)
	if err := s.memory.AppendTurn(ctx, sc, "user", prompt); err != nil {
		s.logger.Printf("persisting user turn: %v", err)
		return before, s.chatRevisionLocked(ctx, sc)
	}
	if err := s.memory.AppendTurn(ctx, sc, "assistant", answer); err != nil {
		s.logger.Printf("persisting assistant turn: %v", err)
	}
	return before, s.chatRevisionLocked(ctx, sc)
}

// resetPersistedHistory starts a fresh chat for this daemon's workspace — the
// server-side half of ctrl+n (see PromptRequest.Reset). The chat is DISCARDED,
// never written to history: only /history save keeps one (chatarchive.go), and
// the client warns before discarding a chat that is not saved. The link to the
// saved copy is forgotten with it -- the new chat is not that one.
//
// It returns the new chat's revision, so the client that cleared it is level
// with it at once; empty when memory is unavailable or the clear failed.
func (s *Server) resetPersistedHistory(sc chatScope) string {
	if s.memory == nil {
		return ""
	}
	s.chatOf(sc).mu.Lock()
	defer s.chatOf(sc).mu.Unlock()
	// Not the connection's context, for persistTurn's reason: this is a completed
	// user action (ctrl+n), and a half-cleared history is worse than a slow one.
	ctx := context.Background()
	if err := s.memory.ClearWorkspace(ctx, sc); err != nil {
		s.logger.Printf("clearing persisted history: %v", err)
		return ""
	}
	if archive, err := s.archiveForScope(sc); err == nil {
		archive.clearLink()
	}
	s.logger.Printf("persisted history cleared (%s)%s", sc.Surface, dropFolded(sc)) // and what its folds kept (foldkeep.go)
	return s.chatReplacedLocked(ctx, sc)
}

// saveChatLocked saves the workspace's current chat -- /history save. A chat
// saved before (or resumed from a saved copy) is UPDATED: the new copy replaces
// the old one, and keeps its name unless a new one is given. It returns the
// saved chat's id and header, and how many old chats pruning then removed. The
// caller holds historyMu, so an exchange finishing now is saved whole or not
// at all.
//
// THE OLD COPY IS REPLACED ONLY BY A COPY THAT HOLDS ALL OF IT (extendSaved).
// This used to write whatever memory.db held and delete the old copy, on the
// assumption that memory.db only ever grows between two saves. It does not:
// it drops a chat's oldest turns past maxTurnsPerWorkspace, and until
// 2026-10-11 it also dropped every turn older than thirty days. FOUND that
// day, by running it: a 20-turn saved chat, resumed forty days on, became a
// 2-turn one after one question and one save, the 20-turn file was deleted,
// and the client was told "saved". The age rule is gone (memory.go); this is
// the half that does not depend on nothing else ever pruning. An update is
// built from the old copy, and a current chat that does not continue the old
// copy leaves it where it is.
func (s *Server) saveChatLocked(ctx context.Context, archive *chatArchive, spec, name string) (string, archiveHeader, int, error) {
	stored, err := s.memory.LoadAllTurns(ctx, archive.scope)
	if err != nil {
		return "", archiveHeader{}, 0, err
	}
	current := readableTurns(stored)
	link := archive.readLink()
	// toSave is the current chat alone until it is known to continue a copy;
	// replaces is that copy, and stays "" unless toSave holds every turn of it.
	toSave, replaces := current, ""
	bookmarked := false
	if link.ID != "" {
		// A copy that is gone (deleted, pruned) or cannot be read is not
		// updated and not removed: this save simply becomes a new chat.
		if h, saved, err := archive.loadStored(link.ID); err == nil {
			if extended, ok := extendSaved(saved, current[summaryLead(current):]); ok { // a fold's summary is never saved (fold.go)
				toSave, replaces = extended, link.ID
				if name == "" {
					name = h.Name
				}
				// The updated copy replaces the old one, so it keeps the old one's
				// bookmark -- or saving more work would silently unpin a chat.
				bookmarked = h.Bookmarked
			} else {
				s.logger.Print("history save: the current chat does not continue its saved copy; " +
					"that copy is kept and this chat is saved beside it")
			}
		}
	}
	now := time.Now()
	id, err := archive.saveWith(toSave, spec, name, bookmarked, now)
	if errors.Is(err, errChatTooLarge) && replaces != "" {
		// The copy plus what is new no longer fits in one file. The copy keeps
		// what it has -- its bookmark included, which is why the chat saved
		// beside it does not take one -- and the current chat is saved rather
		// than not at all, which is what refusing here would mean for every
		// later save.
		s.logger.Print("history save: the saved copy plus the new turns is too large for one file; " +
			"that copy is kept and the current chat is saved beside it")
		toSave, replaces, bookmarked = current, "", false
		id, err = archive.saveWith(toSave, spec, name, bookmarked, now)
	}
	if err != nil {
		return "", archiveHeader{}, 0, err
	}
	if id == "" {
		return "", archiveHeader{}, 0, errNothingToSave
	}
	if replaces != "" && replaces != id {
		if err := archive.remove(replaces); err != nil && !errors.Is(err, errArchiveNotFound) {
			s.logger.Printf("history save: removing the previous copy: %v", err)
		}
	}
	// len(stored), not len(toSave): listChats compares this with how many
	// turns memory.db holds to say whether there is unsaved work (chatLink).
	if err := archive.writeLink(id, len(stored)); err != nil {
		s.logger.Printf("history save: %v", err)
	}
	h, _ := headerFor(toSave, spec, now)
	h.Name = clipRunes(oneLine(name), archiveTitleRunes)
	h.Bookmarked = bookmarked
	pruned := pruneHistory(archive.root, maxArchivesPerWorkspace, maxSavedChatBytes, now)
	return id, h, pruned, nil
}

// parseAndLogEditBlocks parses the just-completed response for SEARCH/REPLACE
// edit blocks and logs a structured summary, returning whatever it found (nil
// on a response with no readable blocks). Nothing is applied to disk here or by
// the caller sending EditProposals on — this is parse-only; PrepareEdit's
// safety gates run only later, when a client actually sends an
// ApplyEditRequest for one of these.
//
// A block the parser refuses no longer discards the ones it could read (Fix B):
// one bad hunk used to cost the whole response, so a reply carrying a good edit
// beside a bad one proposed nothing at all. Each refusal is logged with its own
// line number and reason rather than collapsed into a single "parse error".
//
// CLOSED 2026-08-30. Rejections now leave this function alongside the blocks
// and are carried on TokenResponse.EditRejections, so a client can say "3
// proposed, 1 unreadable" instead of silently showing two. The gap and the
// argument that kept it open are both preserved below, because the argument is
// still correct and is the reason the new field is its own channel.
//
// The gap, as it stood: refusals reached the daemon log and stopped there.
// EditProposals carries proposals only, so a client showed the readable blocks
// and said nothing about the refused ones. That cost little when a refusal meant
// a malformed SEARCH/REPLACE block — rare, and the user could see its raw text
// anyway. A diff refuses PER HUNK, with reasons the user can act on (a delete, a
// rename, an executable mode, a truncated hunk), so an agent-mode user could
// watch four hunks apply and never learn a fifth was refused, or why.
//
// It was NOT smuggled through Degraded, then or now: that field
// means "this daemon is running in a reduced mode", and a hunk this engine
// cannot express is not a daemon degradation. Borrowing the channel would buy
// one message at the cost of the word, and Degraded is worth more meaning
// exactly one thing. EditRejections is that channel, and it means one thing too.
//
// The comment used to say the field "belongs with the protocol change the
// incremental streaming work already has to make". That coupling was not real:
// the field is additive and lands on the Done message beside EditProposals,
// where nothing about streaming has to change first. It shipped on its own.
func (s *Server) parseAndLogEditBlocks(response string) ([]editapply.EditBlock, []protocol.EditRejectionWire) {
	payload := editapply.ParseEditPayload(response)
	blocks, rejected := payload.Blocks, payload.Rejected

	// Converted once, up front, so both return paths carry the same thing. The
	// zero-blocks path below is the one that matters most: a response whose
	// edits are ALL malformed used to return nil and send the client nothing at
	// all, which is the case where the user most needs to be told something
	// happened.
	wire := make([]protocol.EditRejectionWire, 0, len(rejected))
	for _, bad := range rejected {
		wire = append(wire, protocol.EditRejectionWire{Line: bad.Line, Reason: bad.Reason})
	}
	if len(wire) == 0 {
		// nil, not an empty slice: `omitempty` distinguishes them on the wire,
		// and "no rejections" should send no field rather than `[]`.
		wire = nil
	}

	if payload.Format == editapply.FormatUnifiedDiff {
		s.logger.Printf("response carried a unified diff; read %d hunk(s), %d refused", len(blocks), len(rejected))
	}
	for _, bad := range rejected {
		s.logger.Printf("edit block refused at line %d: %v", bad.Line, bad.Reason)
	}
	if len(blocks) == 0 {
		if len(rejected) > 0 {
			s.logger.Printf("parsed 0 usable edit block(s), %d refused", len(rejected))
		} else if hint := payload.Hint; payload.Format == editapply.FormatUnrecognised {
			// Zero blocks AND zero rejections is the parser saying "this is a
			// plain-text answer". For a response full of unified-diff hunks
			// that is wrong, and the wrongness was invisible: nothing was
			// logged, EditProposals was empty, and every client rendered a
			// perfectly ordinary reply. Logged here so an operator debugging
			// "the model keeps proposing edits and nothing happens" finds the
			// answer in one grep instead of inferring it.
			s.logger.Printf("response carries an edit this engine cannot read (kind=%s line=%d); no proposals sent", hint.Kind, hint.Line)
		}
		return nil, wire
	}

	s.logger.Printf("parsed %d edit block(s), %d refused", len(blocks), len(rejected))
	for i, b := range blocks {
		s.logger.Printf("  block %d: path=%s search_lines=%d replace_lines=%d",
			i+1, b.FilePath, lineCount(b.Search), lineCount(b.Replace))
	}
	return blocks, wire
}

// editProposalsFromBlocks converts parsed edit blocks to their wire form for
// TokenResponse.EditProposals. A nil/empty input returns nil, so the
// json:"...,omitempty" tag drops the field entirely for plain-text answers.
func editProposalsFromBlocks(blocks []editapply.EditBlock) []protocol.EditBlockWire {
	if len(blocks) == 0 {
		return nil
	}
	wire := make([]protocol.EditBlockWire, len(blocks))
	for i, b := range blocks {
		wire[i] = protocol.EditBlockWire{FilePath: b.FilePath, Search: b.Search, Replace: b.Replace}
	}
	return wire
}

// lineCount returns the number of lines in s, treating an empty string as
// zero lines rather than one.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
