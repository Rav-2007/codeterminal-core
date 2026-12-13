// Package protocol defines the wire messages exchanged between the
// Mochiii CLI client and the local daemon over a Unix domain socket.
//
// Framing: newline-delimited JSON. Each message is one JSON object followed
// by "\n". This keeps both sides to stdlib bufio/json with no extra
// dependency, and supports streaming naturally (write-and-flush per line).
package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

// ProtocolVersion is the version implemented by this build. Bump it whenever
// a message shape changes in a way that isn't backward compatible.
const ProtocolVersion = 1

// Discovery convention shared by the daemon (which creates these paths) and
// every client (which must derive the identical paths to find it). Defined
// once here so the two sides can't drift out of sync.
const (
	serviceDirName = "mochiii"
	socketFileName = "daemon.sock"
	lockFileName   = "daemon.lock"
)

// RuntimeDir returns the per-user directory used for the daemon's lockfile (and,
// on Unix, its socket). Platform-specific: see runtimedir_unix.go and
// runtimedir_windows.go, which must stay in step with the identical derivation
// in clients/vscode/src/daemonClient.ts.
func RuntimeDir() string { return runtimeDir() }

// SocketDir returns the directory holding the daemon's socket and lockfile,
// creating it (owner-only) if it doesn't already exist and verifying that an
// existing one is safe to use — see ensureOwnerOnlyDir for why the second half
// is not redundant with the first.
func SocketDir() (string, error) {
	dir := filepath.Join(RuntimeDir(), serviceDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if err := ensureOwnerOnlyDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// SocketPath and LockPath return the conventional paths for the daemon's
// Unix domain socket and lockfile under SocketDir(), without creating
// anything on disk.
//
// PER USER, WITH NO WORKSPACE IN THEM — which is why a second workspace could
// not run. See WorkspaceTag and the ...For variants below; these two remain for
// the single-workspace default and for a client that has no workspace to offer.
func SocketPath() string { return filepath.Join(RuntimeDir(), serviceDirName, socketFileName) }
func LockPath() string   { return filepath.Join(RuntimeDir(), serviceDirName, lockFileName) }

// WorkspaceTag derives the short, stable discriminator that distinguishes one
// workspace's daemon from another's.
//
// WHY THIS EXISTS. protocol.LockPath() is per USER. A developer with two
// projects open in two VS Code windows got: window B's daemon exits 1 because
// window A's is already listening, the extension restarts it every three
// seconds forever, and window B's client reads that same per-user lockfile and
// is answered by window A's daemon about window A's code. Reproduced end to end
// in daemon/twoworkspaces_test.go before this was written.
//
// A HASH, NOT THE PATH. The tag has to be filesystem-safe on three platforms,
// bounded in length (a Unix socket path is capped at ~104 bytes by sockaddr_un,
// and a workspace path can be far longer than that), and free of the separators
// and drive letters a real path carries. sha256 of the canonical path gives all
// three. It is NOT a secret and is not treated as one: the security property is
// the 0700 runtime directory and the peer credential check, exactly as before.
//
// 16 hex characters — 64 bits. Collision here means two workspaces sharing a
// daemon, which is the bug this fixes rather than a security failure, and 64
// bits is far beyond the handful of workspaces one user has open.
//
// CANONICALISATION IS THE LOAD-BEARING PART, and it is MOSTLY the caller's job:
// pass the SAME resolved root the daemon grounds against (editapply.ResolveRealWorkspaceRoot).
// /tmp/x and /private/tmp/x on macOS, or C:\Users\RUNNER~1 and its long form on
// Windows, must produce ONE tag or the adoption logic silently starts a second
// daemon for the same directory. Mirrored in clients/vscode/src/daemonClient.ts;
// the two derivations must stay byte-identical. The drive letter: workspacetag.go.
func WorkspaceTag(realRoot string) string {
	sum := sha256.Sum256([]byte(normalizeRoot(realRoot)))
	return hex.EncodeToString(sum[:])[:workspaceTagLen]
}

const workspaceTagLen = 16

// SocketPathFor and LockPathFor are the per-workspace paths. An empty realRoot
// falls back to the per-user names above, so a client with no workspace to
// offer — and any daemon built before this existed — still resolves.
func SocketPathFor(realRoot string) string {
	if realRoot == "" {
		return SocketPath()
	}
	return filepath.Join(RuntimeDir(), serviceDirName, "daemon-"+WorkspaceTag(realRoot)+".sock")
}

func LockPathFor(realRoot string) string {
	if realRoot == "" {
		return LockPath()
	}
	return filepath.Join(RuntimeDir(), serviceDirName, "daemon-"+WorkspaceTag(realRoot)+".lock")
}

// Stable, machine-readable capability identifiers for
// HandshakeRequest.Capabilities.
const (
	// CapToolApproval: this client can render a ToolApprovalRequest that
	// arrives mid-stream and write a ToolApprovalResponse back on the SAME
	// connection. Declaring it is what enables agent mode for the turn.
	//
	// It exists because the alternative fails badly. Agent mode needs the
	// daemon to ask a question mid-turn and wait for an answer, on a
	// connection where every client until now sent one request and then only
	// read. A client that does not know the question exists would ignore the
	// field (it is additive, like Grounding) and never answer, so the daemon
	// would block until the approval deadline expired -- fail-closed, but only
	// after a stall the user cannot explain. Gating on a declared capability
	// turns that into "this client just doesn't do agent mode", decided before
	// a single token is spent.
	//
	// This is also why agent mode did NOT need a ProtocolVersion bump: a
	// version bump refuses every old client outright, including for the
	// ordinary single-turn prompts they handle perfectly well.
	CapToolApproval = "tool_approval"
)

// HandshakeRequest is the first message a client sends after connecting.
//
// Capabilities is optional and additive: stable slugs (see the Cap* constants)
// naming optional protocol behaviour this client implements. It is a
// declaration, never a request -- the daemon uses it to decide what it may
// send, and an unknown slug is inert. A client that omits the field gets
// exactly the behaviour it got before the field existed, which is the point:
// every capability must be safe to not have.
//
// WindowID is optional and additive too: an opaque id, 8 to 32 lowercase hex
// digits, that one WINDOW of a client that can have several (the terminal app)
// sends on every connection it makes, so the daemon keeps a chat for each window
// instead of one for the client. Empty -- every client that does not send it, and
// the terminal's one-shot mode -- is the client's shared chat, exactly as before.
// The daemon honours it only for the terminal; the editor's windows share one
// chat on purpose. An id that is not 8 to 32 lowercase hex digits is ignored, so
// it can never name a path. It is not a credential and says nothing about who is
// connecting. It is NOT PromptRequest.Session, which names a spending session.
type HandshakeRequest struct {
	ProtocolVersion int      `json:"protocol_version"`
	ClientName      string   `json:"client_name"`
	Capabilities    []string `json:"capabilities,omitempty"`
	BearerToken     string   `json:"bearer_token,omitempty"`
	WindowID        string   `json:"window_id,omitempty"`
}

// HasCapability reports whether the client declared the given capability slug.
// Centralised here rather than open-coded at each daemon call site so the
// "absent means no" default cannot be accidentally inverted by a nil slice.
func (h HandshakeRequest) HasCapability(cap string) bool {
	for _, c := range h.Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}

// HandshakeResponse is the daemon's reply to a HandshakeRequest. If Ok is
// false, the daemon closes the connection immediately after sending this;
// the client must not send further messages.
//
// PersistedHistory is the daemon's cross-session conversation memory for
// its own configured workspace (most recent turns, oldest first, already
// re-validated server-side) -- see daemon/memory.go. It is populated on
// EVERY handshake, since the wire protocol is one prompt per connection and
// the daemon has no way to distinguish "this is a fresh client session" at
// handshake time from "this is just the next prompt in an ongoing one".
// That distinction is the CLIENT's responsibility: only a client's own
// startup/preflight connection should hydrate its in-memory transcript from
// this field. A client that re-applied it on every connection (e.g. after
// every prompt during one running session) would duplicate turns it
// already has -- see clients/tui/main.go's runChat, which is the only
// caller that reads this field.
type HandshakeResponse struct {
	ProtocolVersion  int    `json:"protocol_version"`
	Ok               bool   `json:"ok"`
	Error            string `json:"error,omitempty"`
	DaemonVersion    string `json:"daemon_version,omitempty"`
	PersistedHistory []Turn `json:"persisted_history,omitempty"`
	HandshakeExtras         // extras.go
	// NeedsAPIKey reports that a prompt sent now would go out with no credential
	// and be refused by the provider. A client should ask for a key at the moment
	// a question is submitted rather than when it starts up: opening a client is
	// not the moment to meet a credential form, and a prompt that fails with a
	// provider's 401 teaches the user nothing about what to do next.
	//
	// THE DAEMON OWNS THIS JUDGEMENT because only the daemon knows all three
	// inputs. It is false when a key is configured, false in proxy mode (where the
	// proxy key authenticates and is checked separately), and false for a LOOPBACK
	// api_base -- a local OpenAI-compatible server that wants no Authorization
	// header is a supported setup, and nagging it would be wrong.
	//
	// Additive: a client that ignores this field behaves exactly as before.
	NeedsAPIKey bool `json:"needs_api_key,omitempty"`
	// Features names what this daemon can do that an older one cannot, so a
	// client can tell a daemon started before a feature existed -- run-tui.sh
	// rebuilds both halves but keeps a daemon that is already running -- and
	// say "restart it" instead of misbehaving. Additive: an older daemon omits
	// it, which is exactly the signal.
	Features []string `json:"features,omitempty"`
	// ChatRevision says how much of this workspace's current chat
	// PersistedHistory reflects. The chat is ONE conversation per workspace,
	// shared by every client of this daemon, so a terminal and an editor open
	// side by side are writing to the same one; the revision is how each keeps
	// up with what the other added (HistoryCurrent, PromptRequest.ChatRevision,
	// TokenResponse.ChatRevision).
	//
	// OPAQUE TO CLIENTS: compare it for equality and send it back, never parse
	// it. Empty when the daemon has no conversation memory -- there is then no
	// shared chat to keep up with -- and from a daemon older than this field,
	// which a client treats the same way: it behaves exactly as before.
	ChatRevision string `json:"chat_revision,omitempty"`
}

// FeatureSavedChats: HistoryRequest is understood, including save -- the
// user-chosen way a chat is kept. A daemon without it cannot run /history.
const FeatureSavedChats = "saved_chats"

// FeatureSpendLimits: the daemon keeps a session's and a day's spend against
// a limit (SpendStatus), and answers PromptRequest.BudgetAction. A daemon
// without it reads a budget request as an empty prompt and refuses it.
const FeatureSpendLimits = "spend_limits"

// FeatureModelChoice: ConnectRequest.ChooseModel and ClearModel are understood,
// so a model picked in a client is the daemon's default and survives a restart.
// A daemon without it reads such a request as a connect with no key.
const FeatureModelChoice = "model_choice"

// FeatureMCPAdmin: MCPRequest is understood -- the running daemon reports its
// own tools and takes a user's MCP servers. A daemon without it reads the
// request as an empty prompt.
const FeatureMCPAdmin = "mcp_admin"

// FeatureMCPManage: MCPRequest also takes MCPActionUpdate, MCPActionEnable,
// MCPActionDisable and MCPActionServers, and MCPServerInfo carries a server's parts (Program, Args,
// Env, Cwd) as well as its one-line Command. A daemon with only FeatureMCPAdmin
// answers those actions with "unknown mcp action", so a client offers editing
// and pausing only when this is present.
const FeatureMCPManage = "mcp_manage"

// FeatureMCPTools: MCPRequest also takes MCPActionTools, which answers with
// this daemon's own (built-in) tools and the policy on each, in
// MCPResponse.Tools, WITHOUT starting any third-party server -- what a
// settings page can ask every time it opens. A third-party server's tools are
// known only by starting it, which MCPActionList still does.
const FeatureMCPTools = "mcp_tools"

// FeatureMCPEnv: MCPRequest also takes MCPActionSetEnv, which gives this
// daemon the VALUE of a variable a server reads -- a key the user typed into
// the client, kept in its secret store -- so a server need not wait for one
// in the environment the editor was started in. MCPServerInfo then carries
// EnvMissing, State and StateDetail.
const FeatureMCPEnv = "mcp_env"

// FeatureMCPSecrets: the daemon keeps the values the user gives for servers'
// variables in ~/.mochiii/mcp-secrets.json (owner-only), so they survive a
// restart and are shared by every client. MCPActionSetEnv with a Name stores a
// value for that server only; add and update take EnvValues; MCPServerInfo
// carries EnvStored.
const FeatureMCPSecrets = "mcp_secrets"

// FeatureMCPCheck: MCPRequest also takes MCPActionCheck (start one server, or
// all, now, and say how each fared), MCPActionGet (one server in full) and
// MCPActionAddJSON (add one server from another MCP client's JSON entry);
// MCPServerInfo carries ToolCount, ToolsError, StatusLine and Warnings.
const FeatureMCPCheck = "mcp_check"

// FeatureMCPRemote: a server may be remote -- reached over HTTP at a URL rather
// than started here. MCPRequest takes Transport, URL and Headers for add and
// update, and set_env takes HeaderName; MCPServerInfo carries Transport, URL,
// Headers and HeadersMissing; ToolApprovalRequest carries Remote.
const FeatureMCPRemote = "mcp_remote"

// FeatureMCPOAuth: a remote server can be signed in to in the browser
// (MCPActionAuthStart, AuthWait, AuthComplete, AuthCancel, SignOut).
// MCPServerInfo carries SignedIn; State may be MCPStateNeedsAuth.
const FeatureMCPOAuth = "mcp_oauth"

// FeatureMCPProject: a project may PROPOSE servers in its .mcp.json; each is
// pending until the user approves it (MCPActionApprove, with the Digest the
// warning showed, and the server's name typed) or rejects it. MCPServerInfo
// carries Approval, Digest and ProjectFile, with Source MCPSourceProject.
const FeatureMCPProject = "mcp_project"

// FeatureMCPKeep: MCPRequest also takes MCPActionKeep and MCPActionKeepOff,
// which mark a server the user added to keep running between the messages of
// one chat (PromptRequest.Conversation), or to start fresh each request again.
// MCPServerInfo carries KeepRunning, Kept and KeptIdleSeconds.
const FeatureMCPKeep = "mcp_keep"

// PromptRequest carries a single user prompt. Sent by the client only after
// a successful handshake. Workspace is optional and additive: when set,
// it's the client's own absolute path for the workspace it expects
// grounding against, sent purely so the daemon can report back whether
// that matches its own configured grounding workspace (see
// GroundingInfo.WorkspaceMismatch below). It never changes what the daemon
// actually retrieves from — that's fixed at daemon startup by the daemon's
// own --workspace flag. Older daemons that don't know this field simply
// ignore it.
//
// History is optional and additive: prior turns of this same conversation,
// oldest first, for the daemon to include in the model call ahead of the
// current Prompt. Older daemons that don't know this field simply ignore
// it (identical, one-shot behavior); older clients that don't send it get
// identical behavior to today since a nil/empty History is a no-op.
//
// Reset is optional and additive: when true, Prompt and History are
// ignored entirely -- the daemon clears its persisted cross-session memory
// (see daemon/memory.go) for its own workspace and replies with a single
// TokenResponse{Done: true}, without calling the model at all. A daemon
// built before this field existed doesn't recognize it and will decode
// Reset as its zero value, processing the request as an ordinary (wasted,
// empty-prompt) one-shot call instead of a reset -- harmless (no crash, no
// data corruption), just a discarded round-trip. Daemon and client
// binaries are expected to be rebuilt together, so this mismatch is a
// documented edge case rather than a version-gated one.
//
// PromptKind is optional and additive: an explicit, client-stated signal
// (e.g. the TUI's "/reason "/"/refactor " commands -- see chat.go's
// parsePromptKind) that requests reasoning-tier escalation, fed into
// daemon/router.go's Route() as RouteInput.PromptKind. It is never
// inferred from Prompt's content. The daemon only reacts to a closed,
// exact set of values (see reasoningPromptKinds in daemon/router.go) --
// any other value, including one an older or different client might send,
// is inert and behaves identically to leaving it empty. A daemon built
// before this field existed simply ignores it (routes as if it were
// empty), exactly like Workspace/History above.
//
// Tier is optional and additive: the user's chosen models.json tier name
// (e.g. "minimax_m3", "qwen36_plus"). When set to an active tier with a
// non-empty slug, the router uses that model for this request and does not
// apply PromptKind escalation. Empty means "use default routing". An unknown
// or inactive name falls back to the default tier with a logged reason — it
// never invents a slug. Older daemons ignore the field.
type PromptRequest struct {
	ProtocolVersion int `json:"protocol_version"`
	// The absence of an "edit" or "undo" key on the wire is what implicitly
	// distinguishes this message as a PromptRequest rather than an ApplyEditRequest
	// or UndoRequest (see daemon/server.go's isApplyEditRequest).
	Prompt     string `json:"prompt"`
	Workspace  string `json:"workspace,omitempty"`
	History    []Turn `json:"history,omitempty"`
	Reset      bool   `json:"reset,omitempty"`
	PromptKind string `json:"prompt_kind,omitempty"`
	Tier       string `json:"tier,omitempty"`
	Mode       string `json:"mode,omitempty"`

	// Attached is command output sent with this one question (attached.go).
	Attached     []AttachedOutput `json:"attached,omitempty"`
	PromptExtras                  // fields added after 2026-12-05 (extras.go): this struct keeps its lines
	// ReasoningEffort asks the model to think before it answers, for THIS TURN
	// ONLY: "low", "medium" or "high". Absent means the tier's own setting, which
	// is what every existing client sends. Any other value is ignored (and
	// logged), never forwarded: providers refuse values they do not know, and a
	// refused effort must not cost the user their turn. Measured on Groq
	// 2026-10-06: qwen/qwen3.8-27b does not reason at all unless this is set, and
	// openai/gpt-oss-120b refuses anything but these three words.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// Pipeline names the specialist phases for THIS TURN ONLY, overriding
	// mcp.pipeline. Absent means use the configured shape, which is what every
	// existing client sends.
	//
	// EXPLICIT, NEVER INFERRED, and that is a decision with a measurement behind
	// it rather than a preference. docs/MULTI_AGENT_DESIGN.md §14 established
	// that the right number of phases depends on the question -- multi-hop
	// questions want specialists, single lookups want one agent at a quarter of
	// the cost -- and §15 then falsified two attempts to detect which is which
	// from local retrieval. Both failed for mechanical reasons, so the daemon
	// does not guess. The person who asked the question is told to say.
	//
	// This mirrors PromptKind above, which the model-tier router treats the same
	// way for the same reason (see daemon/router.go: "triggered by explicit
	// signals only -- never by reading or guessing at prompt content").
	//
	// IT CANNOT WIDEN WHAT A TURN MAY DO. A phase is a RESTRICTION: the
	// unorchestrated agent is a nil role, which is unrestricted, and every named
	// role allows exactly the tools it lists and no others. The budgets are
	// whole-turn and shared across phases, so naming more of them buys no extra
	// iterations, no extra time and no extra bytes. Unknown names are dropped
	// with a log line, and the count is capped (see maxRequestedPhases).
	Pipeline []string `json:"pipeline,omitempty"`

	// Spec names the ACTIVE SPEC for this turn: a Markdown file under the
	// project's specs/ folder that the user accepted. The daemon reads it (only
	// from there, and bounded) and puts it in the system message, so the work
	// stays anchored to what was agreed. Required by Modes "check", which
	// grades the project against it, and "build", which builds it.
	Spec string `json:"spec,omitempty"`

	// SpecGrants are the ToolApprovalRequest.SpecGrant values the user
	// answered ApprovalApproveForSpec to while Spec was active. Honoured only
	// with Spec set, and only for the exact command each one names; ignored
	// otherwise. The client sends them for the active spec and no other.
	SpecGrants []string `json:"spec_grants,omitempty"`

	// Task names a LONG TASK this request is about (daemon/longtask.go): the ID
	// from an earlier TaskStatus, or TaskLatest for the most recent task in this
	// workspace. Empty with a long-task Mode (task, debug, fix, refactor, hunt)
	// starts a new task.
	Task string `json:"task,omitempty"`

	// TaskAction says what to do with Task: "" or TaskActionResume runs it on,
	// TaskActionReview sends its saved changes for review without calling the
	// model, and TaskActionDiscard deletes it. Unknown values are refused.
	TaskAction string `json:"task_action,omitempty"`

	// TaskBudget tightens or widens this run's budget within the daemon's caps
	// (mcp.budget.task). Zero fields keep the configured value.
	TaskBudget *TaskBudget `json:"task_budget,omitempty"`

	// ChatRevision is the revision of the workspace chat that History was
	// built from (HandshakeResponse.ChatRevision). When the chat has moved on
	// since -- another client added to it, cleared it, or resumed another chat
	// -- History is missing what happened there, and the daemon answers from
	// the stored chat instead, so the model is never asked to continue a
	// conversation with half of it absent. Empty keeps the old behaviour:
	// History is used as sent.
	ChatRevision string `json:"chat_revision,omitempty"`

	// Session names one run of a client: the same value on every request it
	// sends from start to exit, chosen by the client at random. The daemon adds
	// up what a session has spent and holds it to a limit (SpendStatus). Empty
	// means a client that cannot name its session; its requests count toward
	// the day's limit only. It identifies nothing but itself, and at most
	// MaxSessionIDBytes of it are read.
	Session string `json:"session,omitempty"`

	// Conversation names one chat of that client run: a random id the client
	// makes anew on a new chat, a /resume and a /rewind. An MCP server the user
	// keeps running (MCPServerConfig keep_running, FeatureMCPKeep) is lent only
	// to turns of the chat that started it. Empty, as from an older client, a
	// headless run or a job, keeps nothing: every server starts fresh for the
	// request. At most MaxSessionIDBytes of it are read.
	Conversation string `json:"conversation,omitempty"`

	// BudgetAction asks about the spend limits and calls no model:
	// BudgetActionStatus reports them, BudgetActionMore allows one more
	// allotment of every limit that is at or past its warning mark. The answer
	// is one Done message carrying Spend. Unknown values are refused.
	BudgetAction string `json:"budget_action,omitempty"`

	// Trace is the client's id for this turn, so a client's own execution trace
	// (clients/tui, under -tags trace) can be joined to the daemon's. It is eight
	// lower-case hex digits (TraceIDBytes). It is read ONLY by a daemon built with
	// -tags trace and started with MOCHIII_TRACE=1, and only when it is exactly
	// that shape; anything else is ignored and the daemon mints its own id. In
	// every other daemon it is ignored without being looked at. It is UNTRUSTED
	// INPUT: the daemon never logs, echoes or writes it unless it is valid, and it
	// changes nothing about how the request is answered.
	//
	// Absent on the wire (omitempty) unless a traced client chose to send it, so
	// every request a shipped client sends is byte-for-byte what it was before this
	// field existed. It is not a discriminator key (daemon/requestfields.go), so it
	// cannot change which kind of request a body is, and it needed no
	// ProtocolVersion bump: an older daemon's decoder ignores a key it does not
	// know (TestAnOlderDaemonReadsATracedClientsRequestTheSameWay).
	Trace TraceID `json:"trace,omitempty"`
}

// TraceIDBytes is the length of PromptRequest.Trace: eight lower-case hex digits,
// the same shape as the id the daemon mints for a turn.
const TraceIDBytes = 8

// TraceID is PromptRequest.Trace's type, and it exists for one reason: a request
// must never fail, in any daemon, because of this field. A plain string field
// makes encoding/json refuse the whole request when the key arrives as a number,
// an array or an object, where an older daemon (which has no such field) would
// have skipped it. So UnmarshalJSON accepts any JSON at all, keeps a string only
// when it is a valid id (ValidTraceID) and otherwise leaves the id empty. The
// bytes the daemon uses for a trace never come from here (daemon/traceemit.go
// reads the raw body); this is what keeps the struct decode from being the
// thing a bad value breaks.
type TraceID string

// UnmarshalJSON never returns an error: see TraceID.
func (t *TraceID) UnmarshalJSON(b []byte) error {
	*t = ""
	var s string
	if json.Unmarshal(b, &s) == nil && ValidTraceID(s) {
		*t = TraceID(s)
	}
	return nil
}

// ValidTraceID reports whether s is a turn id a client may send and the daemon
// may use: exactly TraceIDBytes lower-case hex digits and nothing else. It is a
// byte-by-byte test, with no regular expression, no decoding, no trimming and no
// case folding, and it is the one definition: the daemon's recorder and the TUI's
// both call it.
func ValidTraceID(s string) bool {
	if len(s) != TraceIDBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// MaxSessionIDBytes bounds PromptRequest.Session.
const MaxSessionIDBytes = 64

// PromptRequest.BudgetAction values.
const (
	BudgetActionStatus = "status"
	BudgetActionMore   = "more"
)

// TaskLatest is the Task value that means "this workspace's most recent task".
const TaskLatest = "latest"

// PromptRequest.TaskAction values.
const (
	TaskActionResume  = "resume"
	TaskActionReview  = "review"
	TaskActionDiscard = "discard"
)

// TaskBudget is what one run of a long task may spend before it stops.
type TaskBudget struct {
	Minutes int     `json:"minutes,omitempty"`
	USD     float64 `json:"usd,omitempty"`
	Calls   int     `json:"calls,omitempty"`
}

// Turn is one prior message in a conversation, supplied by the client so
// the model can see conversation history. Role must be exactly "user" or
// "assistant" — the daemon drops any turn with a different role rather
// than passing it through, so a client can never use History to inject a
// message claiming system-level authority (see daemon/history.go).
// Incomplete, set only on an assistant turn, carries the IncompleteInfo.Reason
// slug for why THAT answer was cut off (see the Incomplete* constants). It is
// how the fact travels from the client's transcript back into the next
// request's context.
//
// It exists because the notice reached the screen and not the model. Both
// clients rendered a cut-off answer as visibly incomplete, then sent the
// truncated text back as ordinary history on the next turn with nothing
// marking it — so the model was re-shown its own half-finished output as if it
// had chosen to stop there, and would happily build on it, or repeat it, or
// answer a follow-up about a conclusion it never actually reached.
//
// A SLUG, deliberately, not a sentence. The daemon owns the wording it renders
// into the model's context (daemon/history.go); the client states only WHICH
// closed-set condition applied. That is what keeps the role rule above
// meaningful: a client that could attach prose here would have regained
// exactly the ability to inject text of the daemon's authority that dropping
// non-user/assistant roles takes away. An unrecognized slug annotates nothing.
type Turn struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	Incomplete string `json:"incomplete,omitempty"`
}

// TurnUsage is what one turn cost, AS THE PROVIDER BILLED IT: the usage report
// every model call ends with, summed over the turn's calls -- an agent turn's
// tool loop, a /team pipeline's phases and any retries included. Nothing here
// is estimated. It rides on the turn's final Done message; a turn that never
// reached the model carries none.
//
// ContextTokens is the prompt size of the turn's LAST call: how much context
// the model was last given, which is what fills the window. ContextWindow is
// that model's limit from models.json (0 when unknown). CostMissing says some
// call reported no cost, so CostUSD is a lower bound.
type TurnUsage struct {
	Calls            int     `json:"calls"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CachedTokens     int     `json:"cached_tokens,omitempty"`
	ReasoningTokens  int     `json:"reasoning_tokens,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	CostMissing      bool    `json:"cost_missing,omitempty"`
	ContextTokens    int     `json:"context_tokens,omitempty"`
	ContextWindow    int     `json:"context_window,omitempty"`
	Model            string  `json:"model,omitempty"`
}

// TokenResponse is one message in a streamed reply. The daemon sends, in
// order: at most one message carrying Grounding (before any tokens, once
// retrieval has been decided for this request), a sequence of messages
// with Token set, and exactly one final message with Done set to true
// (Error set instead if the stream failed). Grounding is additive: older
// clients that don't know this field simply ignore it.
//
// EditProposals is additive and carried only on the final (Done) message:
// SEARCH/REPLACE edit blocks the daemon parsed out of the just-completed
// response (see editapply.ParseEditBlocks), surfaced so a client can offer
// to review/apply them without reimplementing the parser itself. It is not
// an invitation to write anything — PrepareEdit's safety gates (exact-match,
// ambiguity-refuse, workspace confinement, secret-file refusal, syntax
// gate) still run only when the client actually sends an ApplyEditRequest
// for one of these. Older clients that don't know this field simply ignore
// it, exactly like Grounding.
//
// EditRejections is additive, carried on the SAME final (Done) message as
// EditProposals, and is the other half of it: blocks the parser found and
// could not read. A response with three edits of which one is malformed sends
// two proposals and one rejection, so a client can say "3 proposed, 1
// unreadable" instead of silently showing two. Until 2026-08-30 these went to
// the daemon log only, which is a place the person who wrote the prompt cannot
// see. Empty/omitted means nothing was rejected, which is the common case —
// not that parsing didn't run. Older clients ignore it, exactly like Grounding.
//
// It is NOT a retry channel. The model is not told about these; a rejection is
// shown to the human who can act on it. Feeding them back is a real option and
// a separate decision, with a per-rejection turn cost and a loop risk.
//
// Redactions is additive and, like Grounding, carried on its own message
// sent before any tokens: the kinds of secret-shaped text the daemon's
// heuristic scrubber (see daemon/scrub.go) found and replaced in the user's
// prompt before it was sent to the model API, e.g. ["openai_key"]. Never the
// matched text itself. Empty/omitted means nothing was redacted (the common
// case) — not that scrubbing didn't run. Older clients that don't know this
// field simply ignore it.
// ErrorClass, when set alongside Error, names the KIND of failure in a stable
// machine-readable form, so a client can react rather than only display: one of
// "rate_limited", "quota_exceeded", "context_too_large", "auth",
// "upstream_unavailable", "privacy_refused", "unknown". Every upstream failure
// used to arrive as the same opaque "calling model API failed", which left a
// client unable to tell a transient blip from an exhausted quota from a
// conversation too long to ever send.
//
// It classifies without disclosing: the class is DERIVED from upstream detail
// (HTTP status, response body) and never carries it, so no host, URL, provider
// name, status line or raw error text rides along. Older clients that don't
// know this field simply ignore it and keep showing Error, exactly like
// Grounding.
// KeyReplaceable is set only beside ErrorClass "auth" or "quota_exceeded", and
// says a key handed over with a ConnectRequest would be the one the very next
// request uses -- so a client can ask for a new key there and then, instead of
// leaving the user to find /connect behind an error that will repeat on every
// prompt. False in proxy mode (the proxy key is a different secret) and when a
// key in the daemon's environment outranks a stored one. The daemon owns this
// judgement for the same reason it owns HandshakeResponse.NeedsAPIKey. Additive:
// older clients ignore it and show Error, as before.
// History, when set, rides on the same pre-token message as Grounding and
// reports what the daemon did to the conversation turns the client sent (see
// HistoryInfo). Additive: older clients that don't know this field ignore it.
//
// Reasoning carries a reasoning-tier model's thinking tokens, streamed as they
// arrive on messages of their own. It is a SEPARATE field from Token, not a
// flavour of it: Token accumulates into the answer that gets parsed for edit
// blocks and written to conversation memory, and thinking must never enter
// that. A client may render it (a "thinking" area), collapse it, or ignore it
// entirely; what it must NOT do is append it to the reply text. Before this
// existed the daemon read only delta.content, so reasoning tokens were decoded
// and discarded and the user watched an empty screen while the model thought.
// Additive: older clients that don't know this field ignore it, which is the
// pre-existing behaviour.
// Degraded, when set, rides on the same pre-token message as Grounding and
// names every subsystem currently running in a REDUCED mode (see Degradation).
// It is the wire half of a pattern this daemon had systematically: internal
// state degraded gracefully and was reported honestly to stderr, while the
// response on the socket stayed byte-identical to a healthy one. A client --
// and therefore a user -- had no way to learn that hybrid retrieval had fallen
// back to semantic-only, or that conversation memory had stopped persisting,
// short of tailing the daemon's log and knowing what to look for.
//
// Empty/omitted means nothing is degraded, which is the common case. Additive:
// older clients that don't know this field simply ignore it, exactly like
// Grounding and Redactions.
//
// Incomplete, when set on the final (Done) message, reports that the model's
// answer was CUT OFF rather than finishing on its own -- the daemon observed a
// terminal SSE finish_reason that was not a natural "stop" (e.g. "length", the
// model hitting its output-token ceiling mid-sentence). Before this existed the
// daemon decoded only delta.content and never looked at finish_reason at all, so
// a truncated answer returned a Done message byte-identical to a complete one:
// the client rendered a sentence that stops mid-word as if it were the whole
// reply, with nothing to say it had been cut off. A client MUST render its
// presence as a visibly incomplete state (see IncompleteInfo), distinct from a
// finished answer.
//
// It covers ONLY the truncation the daemon can actually see -- an upstream-side
// output limit reported in the stream. A connection drop or a mid-stream daemon
// exit surfaces to the client as a transport close, not as this field (the
// daemon that died cannot annotate its own final message); those remain the
// client's to distinguish, and are a separate concern from this one. Empty/
// omitted is the common case (a natural "stop"). Additive: older clients that
// don't know this field simply ignore it, exactly like Grounding and Provider.
//
// Provider names the upstream provider OpenRouter reports as having served this
// turn (e.g. "DeepInfra"), surfaced from the daemon's own log-only observation
// (see daemon/provider.go's chatCompletionChunk.Provider / onProvider). Unlike
// Grounding, it is NOT known before tokens: the value only exists once the
// model response begins, so it rides on its OWN message, sent as soon as the
// provider is first observed in the stream (which in practice is at or before
// the first token). It is a plain factual "served by X" — deliberately NOT a
// judgement about ZDR status (that depends on the still-open provider allow-list
// and outreach) and deliberately NOT a claim about whether a fallback occurred
// (OpenRouter reports who served a request, not whether that was primary or a
// fallback — see BACKLOG's fallback-provider ZDR posture entry). Empty/omitted
// is a legitimate, non-error state: OpenRouter does not formally guarantee the
// field on every response (daemon/provider.go:67-73), so a turn may simply have
// no provider to show — clients must render its absence as nothing, never as a
// degraded/error state. Additive: older clients that don't know this field
// simply ignore it, exactly like Grounding and Redactions.
// ToolApproval is additive and carried on its own message, mid-stream: the
// daemon is asking permission to run one tool call and will not proceed until
// the client answers with a ToolApprovalResponse on the same connection. Only
// ever sent to a client that declared CapToolApproval at handshake.
//
// ToolActivity is additive and carried on its own messages throughout an agent
// turn: a running account of what the loop is doing. Purely observational --
// nothing in it needs an answer.
type TokenResponse struct {
	ProtocolVersion int                  `json:"protocol_version"`
	Token           string               `json:"token,omitempty"`
	Done            bool                 `json:"done"`
	Error           string               `json:"error,omitempty"`
	ErrorClass      string               `json:"error_class,omitempty"`
	KeyReplaceable  bool                 `json:"key_replaceable,omitempty"`
	Reasoning       string               `json:"reasoning,omitempty"`
	Grounding       *GroundingInfo       `json:"grounding,omitempty"`
	History         *HistoryInfo         `json:"history,omitempty"`
	EditProposals   []EditBlockWire      `json:"edit_proposals,omitempty"`
	EditRejections  []EditRejectionWire  `json:"edit_rejections,omitempty"`
	Redactions      []string             `json:"redactions,omitempty"`
	Degraded        []Degradation        `json:"degraded,omitempty"`
	Provider        string               `json:"provider,omitempty"`
	Incomplete      *IncompleteInfo      `json:"incomplete,omitempty"`
	ToolApproval    *ToolApprovalRequest `json:"tool_approval,omitempty"`
	ToolActivity    *ToolActivity        `json:"tool_activity,omitempty"`
	WorkingCopy     *WorkingCopyInfo     `json:"working_copy,omitempty"`
	SpecReport      *SpecReport          `json:"spec_report,omitempty"`
	Tasks           []TaskItem           `json:"tasks,omitempty"`
	// Usage is the turn's bill (TurnUsage), on the final Done message of a turn
	// that reached the model. Additive: a client that ignores it is unaffected.
	Usage *TurnUsage `json:"usage,omitempty"`
	// StoppedUsage is the bill of each turn the user stopped since the last
	// Done this daemon sent, oldest first. A stopped turn has nobody to send its
	// own Done to, so what it cost rides on the next one. Additive.
	StoppedUsage []TurnUsage `json:"stopped_usage,omitempty"`
	// TaskStatus is a long task's progress: sent as each segment starts, and
	// once more just before the Done. Additive.
	TaskStatus *TaskStatus `json:"task_status,omitempty"`
	// ChatRevision, on the final Done of a turn, is the workspace chat's
	// revision once this turn was saved into it, and ChatBehind says the chat
	// held something this client had not seen when the turn was saved:
	// another client wrote to it first. A client that sent ChatRevision and
	// gets ChatBehind false is level with the stored chat at ChatRevision;
	// with ChatBehind true it must fetch the chat again (HistoryCurrent with
	// no Since) before it can say what the conversation is. Additive.
	ChatRevision string `json:"chat_revision,omitempty"`
	ChatBehind   bool   `json:"chat_behind,omitempty"`
	// Spend is what this session and this day have spent against their limits, on
	// the final Done of a turn that reached the model and on a BudgetAction's answer.
	Spend       *SpendStatus `json:"spend,omitempty"`
	TokenExtras              // fields added after 2026-11-27 (extras.go): this struct keeps its lines
}

// SpendStatus is where spending stands against the two limits the daemon
// keeps: the SESSION's (one run of one client, PromptRequest.Session) and the
// DAY's (every project on this machine, by the local date).
//
// Both are counted from the provider's own bill, never estimated: tokens
// always, dollars where the provider reports them. A limit of zero means that
// measure is not limited -- and Session is all zero for a client that sent no
// Session.
//
// Notice is one sentence for the user when this turn crossed a limit's warning
// mark, and empty otherwise; Reached says a limit has been met, so the next
// question will be refused until it is raised (BudgetActionMore).
type SpendStatus struct {
	Session SpendMeter `json:"session"`
	Day     SpendMeter `json:"day"`
	Notice  string     `json:"notice,omitempty"`
	Reached bool       `json:"reached,omitempty"`
}

// SpendMeter is one limit: what has been spent, and what may be.
type SpendMeter struct {
	Tokens      int     `json:"tokens"`
	LimitTokens int     `json:"limit_tokens,omitempty"`
	USD         float64 `json:"usd,omitempty"`
	LimitUSD    float64 `json:"limit_usd,omitempty"`
}

// TaskStatus is where a long task stands: what it has spent against its
// budget, what it last verified, and whether it is still running.
type TaskStatus struct {
	ID      string `json:"id"`
	Mode    string `json:"mode"`
	Goal    string `json:"goal,omitempty"`
	State   string `json:"state"`
	Segment int    `json:"segment"`

	Calls      int     `json:"calls"`
	MaxCalls   int     `json:"max_calls"`
	USD        float64 `json:"usd"`
	MaxUSD     float64 `json:"max_usd"`
	Seconds    int     `json:"seconds"`
	MaxSeconds int     `json:"max_seconds"`

	FilesChanged    int    `json:"files_changed,omitempty"`
	Findings        int    `json:"findings,omitempty"`
	LastCheck       string `json:"last_check,omitempty"`
	LastCheckPassed bool   `json:"last_check_passed,omitempty"`
	// LastCheckStale says the task edited after LastCheck ran, so its verdict
	// is about an earlier version of the changes (WorkingCopyInfo.Stale).
	LastCheckStale bool `json:"last_check_stale,omitempty"`
	// Detail says why a task that is no longer running stopped.
	Detail string `json:"detail,omitempty"`
	// Judge is what a long task's judge has done, when it acts (daemon correction.go).
	Judge string `json:"judge,omitempty"`
}

// TaskStatus.State values.
const (
	TaskStateRunning  = "running"
	TaskStateFinished = "finished"
	TaskStateBlocked  = "blocked"
	TaskStateStuck    = "stuck"
	TaskStateBudget   = "budget"
	TaskStateStopped  = "stopped"
	TaskStateFailed   = "failed"
)

// TaskItem is one step of the plan a /spec build turn is working through,
// sent whenever the agent updates the list (TokenResponse.Tasks carries the
// WHOLE list each time), so the user sees what it is doing and what is left.
type TaskItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// TaskItem.Status values.
const (
	TaskPending = "pending"
	TaskActive  = "active"
	TaskDone    = "done"
	TaskBlocked = "blocked"
)

// Trust lanes for an MCP server, reported on ToolApprovalRequest.Lane. The
// distinction is the honest one, not a marketing one -- see Confined.
const (
	// LaneFirstParty: a server shipped with this product, whose workspace
	// mutations go through editapply's five gates like every model-proposed
	// edit does.
	LaneFirstParty = "first_party"

	// LaneThirdParty: any other configured server. It is an ordinary
	// subprocess running with the user's full privileges, and nothing in this
	// product can confine what it touches -- the five gates constrain OUR
	// writer, not somebody else's process. Consent and audit are the whole of
	// the protection here, which is exactly why this lane is off by default
	// and requires a per-server acknowledgement in config.
	LaneThirdParty = "third_party"
)

// Decisions a client may return on a ToolApprovalResponse.
const (
	// ApprovalApprove: run this one call, with these exact arguments. The
	// grant does not extend to the next call, even an identical one.
	ApprovalApprove = "approve"

	// ApprovalDeny: do not run it. The loop feeds the model a refusal and
	// continues, so the model can explain or take another route.
	ApprovalDeny = "deny"

	// ApprovalApproveForTurn: run this call and any later call to the SAME
	// tool for the remainder of THIS turn. Scoped to the turn on purpose: it
	// dies with the connection and the daemon never writes it anywhere, so a
	// grant can't outlive the task the user granted it for. This is the
	// deliberate stopping point short of a persistent allow -- a durable
	// "always allow" belongs in config, where the user writes it themselves
	// and can read it back later.
	ApprovalApproveForTurn = "approve_for_turn"

	// ApprovalCancelTurn: deny this call and abandon the whole turn.
	ApprovalCancelTurn = "cancel_turn"

	// ApprovalApproveForSpec: run this call, and the SAME command again -- in
	// this turn and in later ones -- while the same spec stays active. Valid
	// only as an answer to a request that offered it (ToolApprovalRequest.
	// SpecGrant); anything else is refused as malformed. The daemon keeps
	// nothing: the CLIENT holds the grant in memory, sends it back with each
	// turn (PromptRequest.SpecGrants), and forgets it when the spec is switched
	// off or changed, or the client exits.
	ApprovalApproveForSpec = "approve_for_spec"
)

// FeatureApprovalWaitsForAnswer: the daemon waits for the answer to a
// ToolApprovalRequest for as long as the person takes; only a client that goes
// away, or the daemon stopping, ends the wait. An older daemon stopped waiting
// after five minutes, took silence as a no and carried on with the turn -- so a
// client that could not send an answer says the question expired only to a
// daemon without this (clients/tui/approvallost.go).
const FeatureApprovalWaitsForAnswer = "approval_waits_for_answer"

// ToolApprovalRequest asks the client to show a pending tool call to the user
// and return a decision. Sent mid-stream on TokenResponse.ToolApproval.
//
// Arguments is the exact, complete JSON argument object the daemon will pass
// to the tool if approved -- not a summary. A consent prompt that shows less
// than what will run is not consent.
//
// ArgumentsSHA256 binds the decision to those bytes. The client echoes it back
// and the daemon re-checks it before dispatching, so the arguments shown and
// the arguments run are provably the same object rather than conventionally
// the same one. This closes the same class of window that VerifyUnchanged
// closes for edits (see editapply/apply.go): between rendering a thing for a
// human and acting on it, something must prove the thing did not change.
//
// ReadOnlyHint and Destructive are the MCP server's OWN claims about its tool.
// They are reported so a client can style the prompt, and they are NEVER a
// gate: a server that says readOnlyHint:true gets exactly the same policy
// applied to it as one that says nothing. Letting a server's self-description
// lower the bar it must clear would make consent optional for any server
// willing to lie, which is the whole population that matters.
type ToolApprovalRequest struct {
	CallID          string `json:"call_id"`
	Server          string `json:"server"`
	Tool            string `json:"tool"`
	Arguments       string `json:"arguments"`
	ArgumentsSHA256 string `json:"arguments_sha256"`
	Lane            string `json:"lane"`
	// Confined states whether this call's effects are constrained by the
	// five-gate pipeline. False is the honest answer for LaneThirdParty and
	// clients must render it plainly rather than softening it.
	Confined bool `json:"confined"`
	// ReachesNetwork states that running this call sends data to a host outside
	// this machine and brings data back. It is a SEPARATE question from
	// Confined, because a tool can be perfectly confined in its effects on the
	// workspace and still be the thing that puts the user's words on the wire.
	// Confined answers "what can it change here"; this answers "where does it
	// go". Clients must render it as plainly as they render Confined: a user
	// deciding about a search has to be told a search is leaving.
	ReachesNetwork bool `json:"reaches_network,omitempty"`
	// ExecutesCode states that this call runs arbitrary code -- sandbox_exec
	// (go/npm/make/cargo, whose build files it executes) and run_command (a real
	// shell). It is independent of Confined: sandbox_exec is filesystem-confined
	// by Landlock on a host that has it, yet its network reaches any address the
	// egress filter does not deny, so a build target that curls a file out runs
	// unreviewed. Auto-approve uses this to always ask for a code-execution call,
	// however well its FILES are confined (2026-11-30 red-team). Empty from a
	// daemon that predates the field; clients then fall back to Confined alone.
	ExecutesCode bool `json:"executes_code,omitempty"`
	// LaunchesSubprocess states that running this call starts another program
	// on this machine.
	//
	// THE THIRD QUESTION, AND IT EARNS ITS OWN FIELD FOR THE REASON THE SECOND
	// ONE DID. Confined answers "what can it change here"; ReachesNetwork
	// answers "where does it go"; this answers "what does it start". They are
	// independent: query_compiler_definition changes nothing, sends nothing to
	// the internet, and spawns a language server that reads project-supplied
	// configuration -- so both existing fields describe it accurately and
	// neither describes the thing worth knowing.
	//
	// It existed inside the daemon before it existed here. mcp.Tool gained the
	// flag, and it correctly drove the Confined stamp and plan-mode denial, so
	// the consent screen began saying "not sandboxed" about a go-to-definition
	// call and had no way to say WHY. Clients must render it as plainly as they
	// render the other two: a user is entitled to know that approving a lookup
	// starts gopls or tsserver against this repository.
	//
	// IT DESCRIBES THIS CALL, NOT THE TOOL. It was first copied from the tool's
	// static declaration, and a language server is started once and then kept
	// for the daemon's lifetime -- so every prompt after the first said "STARTS
	// ANOTHER PROGRAM" about a server already running, and the one approval
	// that actually started it was indistinguishable from all the rest
	// (register item 32). It is now true exactly when approving this call
	// starts Program.
	LaunchesSubprocess bool `json:"launches_subprocess,omitempty"`
	// Remote is the host a remote server's tool sends this call's arguments to
	// (FeatureMCPRemote). Empty for anything that runs on this machine.
	Remote string `json:"remote,omitempty"`
	// Program names the program this call starts, or -- with
	// LaunchesSubprocess false -- the one already running that it talks to.
	// Empty when the call involves no such program, or the daemon predates the
	// field; clients then fall back to the generic wording they always used.
	Program string `json:"program,omitempty"`
	// OutsidePath is the resolved absolute path a built-in read tool is asking
	// to read OUTSIDE the workspace. Set only for such a call, which config
	// "allow" never covers; clients state it as the thing being approved.
	// Empty for everything else, and from a daemon that predates the field.
	OutsidePath string `json:"outside_path,omitempty"`
	// InPlace is true when a command would run in the user's REAL project and
	// not in the turn's private working copy -- the project is too large to
	// copy, or working copies are switched off. What it writes then stays,
	// unreviewed, .git/hooks included, so config "allow" never covers it and
	// clients say so at the prompt. False for every other call, and from a
	// daemon that predates the field.
	InPlace       bool   `json:"in_place,omitempty"`
	ReadOnlyHint  bool   `json:"read_only_hint,omitempty"`
	Destructive   bool   `json:"destructive,omitempty"`
	Iteration     int    `json:"iteration"`
	MaxIterations int    `json:"max_iterations"`
	Detail        string `json:"detail,omitempty"`
	// SpecGrant, when set, offers ApprovalApproveForSpec for this call, and is
	// the grant a client that takes it stores and sends back (PromptRequest.
	// SpecGrants). It is offered only for a command-running tool that is really
	// sandboxed, in a turn with an active spec whose commands run in the
	// private working copy; it covers exactly this command, however spaced or ordered. Empty: not offered.
	SpecGrant      string `json:"spec_grant,omitempty"`
	ApprovalExtras        // fields added after 2026-12-07 (extras.go): this struct keeps its lines
}

// Phases reported on ToolActivity.Phase.
const (
	ToolPhaseRequested = "requested" // the model asked for this call
	ToolPhaseApproved  = "approved"
	ToolPhaseDenied    = "denied"
	ToolPhaseRunning   = "running"
	ToolPhaseSucceeded = "succeeded"
	ToolPhaseFailed    = "failed"

	// ToolPhaseStep is NOT a tool call. It marks the start of one specialist's
	// phase in an orchestrated turn (daemon/orchestrator.go), reusing this
	// message because a client already renders a stream of steps and a whole
	// new message type would mean older clients seeing nothing at all.
	//
	// It has its own value because the first attempt reused ToolPhaseRequested,
	// which BOTH shipping clients deliberately render as the empty string --
	// the user has just answered a modal about that exact call, so narrating it
	// back is noise. The result was that phase narration, the feature that tells
	// a user which specialist is working, was emitted by the daemon and dropped
	// on the floor by every client. A marker that renders as nothing is not a
	// marker.
	//
	// Tool carries the specialist's display name and Detail carries "step i/n".
	// CallID is EMPTY, because there is no call: a client keyed on CallID must
	// append these rather than collapsing them onto one line.
	ToolPhaseStep = "step"
)

// ToolActivity narrates one step of an agent turn so a user watching a loop
// can see what it is doing rather than a spinner. Observational only: it
// reports a decision already made, as GroundingInfo does, and never asks for
// anything. Detail follows Degradation.Detail's disclosure discipline: what
// happened and what it means, never a path, host, or raw error string -- those
// stay in the daemon log.
type ToolActivity struct {
	CallID     string `json:"call_id"`
	Server     string `json:"server"`
	Tool       string `json:"tool"`
	Phase      string `json:"phase"`
	Detail     string `json:"detail,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	// ResultBytes is what went back to the model: the bytes that leave the machine.
	ResultBytes int `json:"result_bytes,omitempty"`
	// Target is what a built-in tool acted on (path, command, query or URL), from
	// the model's arguments: the user's work told to the user, unlike Detail.
	Target string `json:"target,omitempty"`
	// Creates says the call makes a new file at Target (an edit with no search).
	Creates bool `json:"creates,omitempty"`
}

// ToolApprovalResponse is the client's answer to a ToolApprovalRequest, sent
// on the SAME connection the turn is streaming over. It is the only message a
// client sends after its initial request, and only ever in reply to an ask.
//
// Approval is the sniffed discriminator (daemon/requestfields.go) and is
// deliberately NOT omitempty, like every other typed request's: the daemon
// dispatches on the key's PRESENCE, so a false value that vanished from the
// wire would be read as a prompt.
//
// CallID and ArgumentsSHA256 must both echo the request. A mismatch on either
// is treated as a denial rather than an error -- if the client cannot prove it
// is answering the question that was asked, the safe reading of an ambiguous
// answer is "no".
type ToolApprovalResponse struct {
	ProtocolVersion int    `json:"protocol_version"`
	Approval        bool   `json:"approval"`
	CallID          string `json:"call_id"`
	ArgumentsSHA256 string `json:"arguments_sha256"`
	Decision        string `json:"decision"`
	// Auto says the client's auto-approve mode gave this answer, not a person
	// reading this call: the person turned the mode on (ctrl+space in the
	// terminal client, 2026-11-21) and it answers ApprovalApprove for them. It
	// is NOT a different permission -- the answer is verified exactly as a
	// person's is -- only a different story in the audit log (auto_approve
	// rather than user_approve). Omitted, it is false, which is what a daemon
	// older than it reads it as anyway.
	Auto bool `json:"auto,omitempty"`
}

// Stable, machine-readable reason slugs for IncompleteInfo.Reason. Named for
// the same reason ErrorClass and the Degraded* constants are: a client should be
// able to branch on WHICH kind of truncation happened (to word it, style it, or
// offer the specific remedy -- "ask me to continue" for a length cutoff) without
// string-matching prose that may later be reworded. The values are the OpenAI/
// OpenRouter finish_reason vocabulary, which is provider-neutral (it names the
// model's stopping condition, never a host, URL, or account) so surfacing it
// raises no Gate-7 disclosure concern.
const (
	// IncompleteLength: the model stopped because it hit its output-token
	// ceiling, not because it was done -- the answer is cut off mid-generation.
	IncompleteLength = "length"

	// IncompleteContentFilter: the provider's content filter halted generation
	// mid-stream, so the answer is partial.
	IncompleteContentFilter = "content_filter"

	// IncompleteBudgetExceeded: the managed proxy killed the stream mid-flight
	// because the request crossed its per-request spending ceiling, so the answer
	// stops wherever generation had got to.
	//
	// Unlike the two above, this reason does NOT come from the provider's
	// finish_reason vocabulary -- it is signalled by the proxy's own terminal
	// chunk, {"error":"budget_exceeded","truncated":true} (proxy/main.go's
	// writeBudgetExceeded), which carries no choices and therefore no
	// finish_reason to reuse. It shares the vocabulary anyway so clients keep one
	// branch point for "this answer is not whole", and it is equally
	// provider-neutral: it names a limit this product imposed, never a host,
	// account, or upstream string.
	IncompleteBudgetExceeded = "budget_exceeded"

	// IncompleteAgentBudget: an agent-mode turn hit one of the DAEMON's own
	// per-turn ceilings -- max iterations, wall clock, or cumulative tool
	// output -- and stopped with whatever the model had produced by then.
	//
	// Distinct from IncompleteBudgetExceeded above, which is the proxy killing
	// a single request on spend. This one is a local, configured limit on how
	// far one user action may go (see the mcp.budget section of models.json),
	// and it exists because a loop's natural failure mode is not stopping. The
	// remedy differs too, which is why it gets its own slug rather than reusing
	// the other: the user can re-ask to continue, or raise the ceiling in
	// config, neither of which is the answer to a spend kill.
	IncompleteAgentBudget = "agent_budget"

	// IncompleteUserCancelled: the user answered ApprovalCancelTurn at a tool
	// approval prompt, so the turn stopped because they said stop.
	//
	// Deliberately NOT IncompleteAgentBudget. Reusing that slug would tell a user
	// who just pressed "cancel" that they had exhausted some ceiling -- a false
	// explanation that would send them to raise a limit nothing had reached. Like
	// a budget stop it is not an error: the text already streamed is real work and
	// the user keeps it.
	IncompleteUserCancelled = "user_cancelled"

	// IncompleteProviderError: an agent-mode turn had already produced work when
	// the model provider failed on a later step, so it stopped there rather than
	// finishing.
	//
	// It is deliberately not an error. By the time this fires the user has
	// WATCHED the earlier iterations stream in; throwing that away to report a
	// failure would take back something they already have, lose any edit blocks
	// in it, and leave the turn absent from conversation memory. A first-iteration
	// failure has no work to keep and stays an ordinary error.
	IncompleteProviderError = "provider_error"
)

// IncompleteInfo reports that a streamed answer ended early rather than
// naturally, in the same report-a-decision-already-made spirit as GroundingInfo
// and HistoryInfo: a conclusion (Reason) plus a client-safe, human-readable
// explanation (Detail), never the internal detail behind it. Detail follows the
// Fix 8 / Degradation discipline -- it names WHAT happened and what it means for
// the user, and never a path, host, provider name, or raw upstream error string.
type IncompleteInfo struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// Stable, machine-readable component identifiers for Degradation.Component.
// Named constants for the same reason TokenResponse.ErrorClass has them: a
// client should be able to branch on WHICH subsystem is degraded (to style it,
// suppress it, or offer the specific remedy) without string-matching prose
// that may be reworded.
const (
	// DegradedLexicalRetrieval: the FTS5 keyword tier is unavailable while the
	// semantic tier still works. Retrieval continues, at reduced quality --
	// hybrid vector+lexical fusion collapses to semantic-only, which is exactly
	// the case terse, identifier-heavy code is worst served by.
	DegradedLexicalRetrieval = "lexical_retrieval"

	// DegradedMemory: cross-session conversation memory is unavailable. The
	// current conversation still works in full; nothing about it will survive
	// the client closing. Note this is only invisible on the PROMPT path --
	// SearchResponse.Error has always reported it correctly for searches.
	DegradedMemory = "memory"

	// DegradedIndexStale: the search index was built before the workspace's
	// current state, so grounding may cite code that has since changed.
	//
	// Unlike every other component here, this one is NOT constant for the
	// daemon's lifetime -- the workspace can change under a running daemon, and
	// re-indexing can clear it without a restart. It is therefore reported on
	// StatusResponse ONLY, never on the prompt path. See daemon's
	// statusDegradations for why that separation is structural.
	//
	// Metadata carries "changed_files" (int) and, when known, "index_built_at"
	// (RFC3339). Deliberately counts and timestamps, never paths: a path would
	// leak workspace content into a health response, which is exactly what the
	// Degradation contract above forbids.
	DegradedIndexStale = "index_stale"

	// DegradedProviderRouting: the configured provider-routing constraints are
	// weaker than the secure default (see ZDRConfig), so a request may be
	// served by an endpoint outside the zero-data-retention guarantee.
	//
	// Deliberately derived from CONFIGURATION, not from any given response:
	// OpenRouter reports which provider served a request but does NOT report
	// whether that provider was reached via a fallback, so a per-request "this
	// one fell back" signal would be fabricated. This says the honest, weaker,
	// checkable thing: fallbacks are PERMITTED for this daemon.
	DegradedProviderRouting = "provider_routing"

	// DegradedMCPServer: a configured MCP server is unavailable -- it failed to
	// start, exited, or stopped answering -- so the tools it provides are
	// missing from this turn. The turn still runs; the model simply has fewer
	// tools than the user configured, which is worth saying out loud because
	// the visible symptom is otherwise just an answer that quietly declines to
	// do something the user knows it can do.
	DegradedMCPServer = "mcp_server"

	// DegradedToolMenuTruncated: a pipeline step was not offered third-party
	// tools, because a specialist step only uses this daemon's own confined
	// ones.
	//
	// It used to be sent too whenever max_advertised_tools left tools off an
	// ordinary turn's menu. Since 2026-10-15 those tools stay reachable (the
	// model looks them up with find_tools, daemon/toolsearch.go), so that case
	// is no longer a degradation: it is logged by the daemon, not shown.
	DegradedToolMenuTruncated = "tool_menu_truncated"

	// DegradedWorkspaceTooLarge: the workspace has exceeded the maximum file count
	// limit, and indexing has been suspended to prevent resource exhaustion.
	DegradedWorkspaceTooLarge = "workspace_too_large"

	// DegradedPipelineShape: the specialist shape this turn ran is one that has
	// been MEASURED to do worse than the alternative, or it named a phase that
	// does not exist and that phase was skipped.
	//
	// A degradation rather than a refusal, and the distinction is the whole
	// design. Every shape a user can name is one they are entitled to run -- it
	// is their money and their repository, and a daemon that refused a legal
	// config because a three-question trial went against it would be
	// substituting its judgement for theirs. What they are NOT entitled to is
	// running it having never been told what happened when it was measured.
	//
	// It reaches the user rather than only the daemon log for the same reason:
	// a warning nobody reads is a comment with extra steps, and the person who
	// typed the command is not the person tailing the log.
	DegradedPipelineShape = "pipeline_shape"

	// DegradedWorkingCopy: this turn could not make its private working copy
	// of the project (see WorkingCopyInfo), so its edits are proposals the
	// agent could not run or test before the user reviews them -- the way
	// every turn worked before the working copy existed.
	DegradedWorkingCopy = "working_copy"
)

// SpecReport is the result of checking the project against its active spec
// (Mode "check"): one entry per success criterion, in the spec's order.
//
// Status is SpecMet, SpecUnmet or SpecUnknown. "met" is the daemon's word, not
// the model's: a claim of met without verifiable evidence (a command that
// passed in this turn, or a file:line that exists) is recorded as unknown, and
// Note says why. A criterion the check never recorded is unknown, "not checked".
type SpecReport struct {
	Spec     string                `json:"spec"`
	Criteria []SpecCriterionResult `json:"criteria"`
}

// SpecCriterionResult is one criterion's verdict.
type SpecCriterionResult struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Status   string `json:"status"`
	Evidence string `json:"evidence,omitempty"`
	Note     string `json:"note,omitempty"`
}

// SpecCriterionResult.Status values.
const (
	SpecMet     = "met"
	SpecUnmet   = "unmet"
	SpecUnknown = "unknown"
)

// WorkingCopyInfo reports on a turn whose edits were made in a private copy of
// the project: the agent could read its own changes and run commands against
// them, and EditProposals is the copy's net difference from the project.
//
// Checked is the last command the agent ran in the copy, and Passed whether it
// succeeded -- so the user sees, before reviewing, whether the change was ever
// built or tested, and how that went. Empty Checked means nothing was run.
//
// Stale says the changes on offer went on AFTER that command ran -- an edit
// made with a tool, or written in the answer -- so its verdict is about an
// earlier version of them, and what is offered was not run.
//
// NotOffered lists changes in the copy that are NOT among the proposals, each with why (a
// command's build output, a file the user changed meanwhile), workspace-relative.
type WorkingCopyInfo struct {
	Checked    string   `json:"checked,omitempty"`
	Passed     bool     `json:"passed,omitempty"`
	Stale      bool     `json:"stale,omitempty"`
	Output     string   `json:"output,omitempty"`
	NotOffered []string `json:"not_offered,omitempty"`
	// ByCommand names the files, among those offered for review, that a
	// COMMAND the agent ran changed -- each as "path (the command)". The agent
	// did not write those changes: a test, a build script or one of their
	// dependencies did, inside the working copy. They are offered like any
	// other change (a formatter or `go mod tidy` is supposed to change files)
	// and NAMED, because a hostile test can change one too. Clients show it
	// above the review; absent when no command changed an offered file.
	ByCommand     []string `json:"by_command,omitempty"`
	OutsideReview []string `json:"outside_review,omitempty"` // "path (the command)": changed in the REAL project, unreviewed
	TestsChanged  []string `json:"tests_changed,omitempty"`  // existing test files whose existing lines the changes alter
}

// Degradation names one subsystem running in a reduced mode, in the same
// report-a-decision-already-made spirit as GroundingInfo and HistoryInfo: it
// carries a conclusion, never the internal detail behind it.
//
// Component is a stable slug from the Degraded* constants above. Detail is a
// client-safe, human-readable explanation of what is reduced AND what that
// costs the user -- it deliberately follows the Fix 8 discipline established
// for retrieval's DisabledReason: it names WHAT is wrong and what it means,
// and never a path, host, or internal error string. Those stay in the daemon
// log, which keeps the full diagnostic.
type Degradation struct {
	Component string         `json:"component"`
	Detail    string         `json:"detail"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// HistoryInfo reports what the daemon did with the conversation turns a
// client sent in PromptRequest.History — the history-side counterpart of
// GroundingInfo, and deliberately the same shape of report: a decision already
// made server-side (see daemon/history.go's prepareHistory), never the turn
// content itself.
//
// Truncated is the field this type exists for. The daemon caps history by turn
// count AND by total bytes, dropping the oldest turns first; before this flag
// a client had no way to know that had happened, so "what was my first
// question?" could be answered confidently and wrongly from a conversation
// whose beginning had been silently dropped on the way out. It mirrors
// GroundingInfo.Truncated exactly, so the two asymmetric halves of one request
// now report the same way.
//
// Turns is how many turns actually reached the model. DroppedInvalid counts
// turns refused outright — a role other than "user"/"assistant" (which a
// client must never be able to use to claim system authority) or empty
// content.
type HistoryInfo struct {
	Turns          int  `json:"turns"`
	Truncated      bool `json:"truncated,omitempty"`
	DroppedInvalid int  `json:"dropped_invalid,omitempty"`
}

// EditBlockWire is the wire form of one parsed SEARCH/REPLACE edit block
// (see editapply.EditBlock) — a plain data mirror with json tags, since the
// daemon-only editapply package has no wire-format concerns of its own and
// protocol must not import it.
type EditBlockWire struct {
	FilePath string `json:"file_path"`
	Search   string `json:"search"`
	Replace  string `json:"replace"`
}

// EditRejectionWire is the wire form of one edit block the parser could not
// read (see editapply.BlockError) — a plain data mirror with json tags, the
// same arrangement as EditBlockWire and for the same reason: protocol must not
// import editapply.
//
// WHAT IT FIXES, recorded because the gap was deliberate and documented before
// it was closed. EditProposals carried accepted blocks only, so a model
// response containing three edits of which one was malformed reached every
// client as two edits and nothing else. The refusal went to the daemon log,
// where a user cannot see it, and daemon/server.go's comment recorded the
// decision not to surface it — including the argument against smuggling it
// through Degraded, which meant "this daemon is running in a reduced mode" and
// would have lost that meaning to buy one message. That argument still holds
// and this field is why it no longer has to be made: rejections have their own
// channel now. Registered as docs/OPEN_ITEMS.md item 15.
//
// Line is 1-indexed into the model's response text, not into any file.
type EditRejectionWire struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// ApplyEditRequest asks the daemon to apply one edit block through the
// existing editapply safety gates and write it to disk. Sent on its own
// fresh connection (after a HandshakeRequest, same as PromptRequest) —
// unlike PromptRequest, it carries the full edit block content rather than
// an ID, since the daemon keeps no state across connections and a client's
// only record of "which edit" is what it already received in a prior
// TokenResponse.EditProposals. Workspace is optional and additive, same
// convention as PromptRequest.Workspace: the daemon always resolves against
// its own configured workspace root regardless of what's sent here.
//
// BackupSessionDir is optional and additive: when set to a backup session
// directory this same daemon already returned via a prior
// ApplyEditResponse.BackupDir, the daemon reuses it instead of creating a
// fresh one — this is how a client applying several blocks from one
// response (see the VS Code extension's sequential edit review) shares a
// single backup session across all of them, so `edits undo` reverts the
// whole batch at once. Older clients that never send this field get today's
// behavior unchanged: a fresh backup dir per ApplyEditRequest.
type ApplyEditRequest struct {
	ProtocolVersion int    `json:"protocol_version"`
	Workspace       string `json:"workspace,omitempty"`
	// Edit is the explicit JSON discriminator distinguishing this message from
	// PromptRequest on the wire (via isApplyEditRequest).
	Edit             EditBlockWire `json:"edit"`
	BackupSessionDir string        `json:"backup_session_dir,omitempty"`
}

// ApplyEditResponse is the daemon's reply to an ApplyEditRequest. Applied is
// false whenever any safety gate refuses the edit or the write itself
// fails; Error then holds that gate's refusal string verbatim (the same
// text editapply.PrepareEdit/Apply would produce for the CLI or TUI) so a
// client can show the identical reason without reimplementing any gate.
// BackupDir is set only when Applied is true.
//
// SyntaxNote and MatchNote are additive, set only when Applied is true, and are
// what the daemon's gates LEARNED rather than what they decided. Until
// 2026-08-30 neither crossed this wire, and the asymmetry that created is worth
// stating because it looks like client neglect and is not: the CLI and the TUI
// both call editapply.PrepareEdit IN THEIR OWN PROCESS, so they have had these
// notes all along. VS Code is the only surface that applies an edit over the
// socket, so it was the only one that could not see them -- not a
// worse-served client, the only client actually using this path.
//
// SyntaxNote says which tier ran and what it found ("go/parser OK", or a Tier B
// delimiter advisory, or that nothing checked the language). MatchNote says what
// normalisation the match needed -- an edit that matched only after reconciling
// line endings or indentation applied correctly and is still worth knowing
// about, because it means the model's SEARCH text did not match the file byte
// for byte.
type ApplyEditResponse struct {
	ProtocolVersion int    `json:"protocol_version"`
	Applied         bool   `json:"applied"`
	Error           string `json:"error,omitempty"`
	BackupDir       string `json:"backup_dir,omitempty"`
	SyntaxNote      string `json:"syntax_note,omitempty"`
	MatchNote       string `json:"match_note,omitempty"`
}

// UndoRequest asks the daemon to revert a backup session -- the same
// restore the CLI's `mochiii-daemon edits undo` already performs (see
// daemon/apply_cmd.go's runUndoSession), reached over the socket instead of
// a terminal. Sent on its own fresh connection (after a HandshakeRequest,
// same as PromptRequest/ApplyEditRequest).
//
// Undo is the discriminator distinguishing this message from PromptRequest
// and ApplyEditRequest on the wire -- always true, deliberately without
// omitempty, so it's always present in the serialized JSON (mirroring how
// ApplyEditRequest.Edit is always present and non-nil, which is what
// isApplyEditRequest peeks for). Workspace is optional and additive, same
// convention as the other request types: the daemon always resolves
// against its own configured workspace root.
//
// BackupSessionDir is optional: a full path to a backup session directory
// (typically one a prior ApplyEditResponse.BackupDir already returned to
// this same client), confined to <workspace>/.mochiii/backups and
// still existing on disk. When empty, the daemon reverts the MOST RECENT
// session instead (mirroring `edits undo`'s no --session default) -- but a
// client that already knows its own session dir (like the VS Code panel,
// which received it in a prior ApplyEditResponse) should always send it
// explicitly rather than relying on "most recent", since another client
// could have started a newer apply run against the same workspace in the
// meantime.
type UndoRequest struct {
	ProtocolVersion  int    `json:"protocol_version"`
	Undo             bool   `json:"undo"`
	Workspace        string `json:"workspace,omitempty"`
	BackupSessionDir string `json:"backup_session_dir,omitempty"`
}

// UndoResponse is the daemon's reply to an UndoRequest. Restored is the
// number of files actually reverted -- which includes files the apply run had
// CREATED and undo therefore DELETED (see runUndoSession: reverting a create
// means removing the file, not restoring an empty one). The wire field does not
// distinguish the two, since both answer the question a client asks it, "did
// anything change on disk"; a client that wants to say which files were deleted
// needs a field that does not exist yet. Guarded lists (workspace-relative)
// paths that were left untouched because their on-disk content no longer
// matched the apply run's post-apply snapshot (hand-edited, or otherwise
// changed, since the apply) -- a client MUST surface this list rather than
// imply every file reverted when some were guarded, since runUndoSession
// deliberately never force-overwrites those without an explicit force flag,
// which this request does not expose. SessionDir reports which session
// directory was actually restored, useful when BackupSessionDir was empty
// and the daemon picked "most recent".
//
// Error is set when the session directory couldn't be resolved or validated
// at all (a hard refusal, Restored/Guarded at their zero values), and also
// when the restore itself failed. In that second case Restored and Guarded
// are still populated and still true of disk: the daemon reverts a session as
// one all-or-nothing batch (see runUndoSession), so a failed restore normally
// reports Restored 0 with nothing on disk changed -- but if the batch failed
// midway through its commit phase, Restored is the real, non-zero number of
// files left reverted. A client MUST therefore read Restored even when Error
// is set; treating an error as "nothing happened" is exactly the wrong
// assumption this field exists to prevent.
// Removed is the SUBSET of Restored that was reverted by DELETING the file,
// because the apply run had created it and the state being reverted to is "no
// file here" (Fix C). Restored stays the total number of files this undo
// changed on disk, so a client that never learned about Removed keeps reading
// the same number it always did.
//
// It exists because "restored 3 files" is not true of a run where two of them
// were deleted, and this protocol's whole standard is that what the client is
// told and what is on disk agree. The CLI has printed the breakdown since Fix
// C; a socket client could not, and had to say "restored" about a deletion.
// restored-minus-removed is the number of files genuinely put back.
type UndoResponse struct {
	ProtocolVersion int      `json:"protocol_version"`
	Restored        int      `json:"restored"`
	Removed         int      `json:"removed,omitempty"`
	Guarded         []string `json:"guarded,omitempty"`
	SessionDir      string   `json:"session_dir,omitempty"`
	Error           string   `json:"error,omitempty"`
}

// SearchRequest asks the daemon to run a lexical (FTS5, keyword/substring)
// search over its cross-session conversation memory for its own configured
// workspace — see daemon/search.go's MemoryStore.SearchTurns, the underlying
// implementation this just calls into with no logic of its own. Sent on its
// own fresh connection (after a HandshakeRequest, same as PromptRequest/
// ApplyEditRequest/UndoRequest). This is a purely lexical complement to the
// existing RAG/embedding retrieval — it searches what was actually said in
// past turns, not workspace code, and never touches the vector store.
//
// Search is the discriminator distinguishing this message from the other
// request types on the wire — always true, deliberately without omitempty,
// mirroring UndoRequest.Undo (see its doc comment for why: a real
// SearchRequest must always serialize this key so isSearchRequest's peek
// always catches it, and an older client that doesn't know this message
// only ever sends PromptRequest-shaped JSON with no "search" key, so it
// always falls through to the prompt path unaffected).
//
// Workspace is optional and additive, same convention as every other
// request type: the daemon always resolves against its own configured
// workspace root, never a client-supplied path — a client can't search
// another workspace's history by lying about which one it's asking for.
//
// Limit is optional: when omitted (zero or negative), the daemon applies
// its own default cap (see defaultSearchLimit in server.go), the same
// "client leaves it out, daemon picks a sensible default" shape
// UndoRequest.BackupSessionDir uses for "most recent session".
type SearchRequest struct {
	ProtocolVersion int    `json:"protocol_version"`
	Search          bool   `json:"search"`
	Workspace       string `json:"workspace,omitempty"`
	Query           string `json:"query"`
	Limit           int    `json:"limit,omitempty"`
}

// SearchResult is one lexical match, ordered by relevance (FTS5's bm25
// rank, most relevant first — see SearchTurns) and carrying enough for a
// client to render an inline snippet: which turn said it (Role, "user" or
// "assistant"), the matched text with surrounding context (Snippet, already
// containing FTS5 snippet() markers a client can turn into highlighting),
// and when (CreatedAt). Deliberately does not carry a turn ID — mirrors
// daemon/search.go's SearchHit exactly (Role/Snippet/CreatedAt only), since
// nothing in this slice's UI plan needs to reference a specific turn back
// again after showing it.
type SearchResult struct {
	Role      string `json:"role"`
	Snippet   string `json:"snippet"`
	CreatedAt string `json:"created_at"`
}

// SearchResponse is the daemon's reply to a SearchRequest. Results is empty
// (nil/omitted) when the search legitimately found nothing — that is NOT an
// error, exactly like SearchTurns's own no-match contract. Error is set
// only for an actual failure: the search couldn't run at all (e.g.
// cross-session memory is disabled or unavailable for this daemon, or the
// underlying query failed) — a client must not conflate "no results" with
// "search failed" the way it must never conflate UndoResponse's guarded
// files with a full revert.
type SearchResponse struct {
	ProtocolVersion int            `json:"protocol_version"`
	Results         []SearchResult `json:"results,omitempty"`
	Error           string         `json:"error,omitempty"`
}

// History actions (HistoryRequest.Action).
const (
	HistoryList   = "list"   // the current chat, then the saved ones, newest first
	HistorySave   = "save"   // save the current chat -- or update it, if it was saved before
	HistoryShow   = "show"   // one saved chat's turns, read-only
	HistoryResume = "resume" // make a saved chat the current one (its saved copy stays)
	HistoryDelete = "delete" // remove one saved chat
	// Bookmark and Unbookmark pin a saved chat (ID), or the current chat when ID
	// is empty -- saving it first. A bookmarked chat is never pruned.
	HistoryBookmark   = "bookmark"
	HistoryUnbookmark = "unbookmark"
	// Compact summarises the older part of the current chat with one model call
	// and keeps the summary plus the most recent turns as the current chat. The
	// whole chat is saved to history first, so nothing is lost.
	HistoryCompact = "compact"
	// Current returns the current chat as the daemon has stored it, for a
	// client keeping up with what another client of the same workspace added.
	// Since is the revision the client already shows: when the chat has only
	// grown since then, Turns is just the new part and Append is set; when it
	// was replaced (a new chat, a resume, a compact) or Since is empty or from
	// another daemon, Turns is the whole chat. Turns is empty, with Since
	// returned as ChatRevision, when nothing has changed.
	HistoryCurrent = "current"
)

// HistoryRequest asks the daemon about SAVED CHATS in its own workspace: the
// conversations the user chose to keep with /history save, kept compressed
// under the daemon's state directory (daemon/chatarchive.go). Nothing is saved
// unless the user asks -- ctrl+n discards. Sent on its own connection after a
// HandshakeRequest, like SearchRequest.
//
// Chats is the discriminator, always serialized for SearchRequest.Search's
// reason. It is NOT "history": PromptRequest already has a "history" field
// (the turns sent with a prompt), and one key must not select two things. Workspace is ignored exactly as SearchRequest's is: the daemon only
// ever reads its own workspace's chats. ID names a saved chat for show, resume
// and delete; it is checked against the archive's file-name pattern, so it can
// never name a path. Spec is the client's active spec: it labels the current
// chat in a list and is recorded with a chat when it is saved. Name is the
// optional name a save gives the chat; without one it is called by its first
// prompt, or keeps the name it was saved under before.
type HistoryRequest struct {
	ProtocolVersion int    `json:"protocol_version"`
	Chats           bool   `json:"chats"`
	Workspace       string `json:"workspace,omitempty"`
	Action          string `json:"action"`
	ID              string `json:"id,omitempty"`
	Spec            string `json:"spec,omitempty"`
	Name            string `json:"name,omitempty"`
	// Query narrows HistoryList to chats whose title or any turn contains it,
	// case-insensitively. Empty lists everything. Additive: older daemons
	// ignore it and list all, which a client renders the same way.
	Query string `json:"query,omitempty"`
	// Tier is the model the client has chosen (PromptRequest.Tier's meaning),
	// so HistoryCompact's summary is written by the model the chat is using.
	// Empty, or one the daemon does not offer, means the default.
	Tier string `json:"tier,omitempty"`
	// Since is HistoryCurrent's starting point: the ChatRevision the client already shows.
	Since                string `json:"since,omitempty"`
	HistoryRequestExtras        // fields added after 2026-11-28 (extras.go): this struct keeps its lines
}

// HistoryEntry is one chat in a list. Current marks the live conversation,
// which has no ID of its own: SavedAs names the saved chat it was saved as or
// resumed from, and Unsaved says it holds turns that saved copy does not (or
// that it was never saved at all). Title is the chat's name when it was given
// one, else its first prompt.
//
// The last three fields say whether the work was left HALF DONE:
// Incomplete is the reason the chat's last answer was cut off (an
// IncompleteInfo reason: "length", "user_cancelled", ...), and SpecOpen of
// SpecTotal success criteria in the chat's spec were still unticked when the
// list was made.
type HistoryEntry struct {
	ID         string `json:"id,omitempty"`
	Current    bool   `json:"current,omitempty"`
	Title      string `json:"title"`
	LastPrompt string `json:"last_prompt,omitempty"`
	Started    string `json:"started,omitempty"`
	Ended      string `json:"ended,omitempty"`
	Turns      int    `json:"turns"`
	Incomplete string `json:"incomplete,omitempty"`
	Spec       string `json:"spec,omitempty"`
	SpecOpen   int    `json:"spec_open,omitempty"`
	SpecTotal  int    `json:"spec_total,omitempty"`
	SavedAs    string `json:"saved_as,omitempty"`
	Unsaved    bool   `json:"unsaved,omitempty"`
	// Bookmarked chats are pinned: listed first by clients, and never pruned.
	Bookmarked bool `json:"bookmarked,omitempty"`
}

// HistoryResponse answers a HistoryRequest. Entries answers list; Turns and
// Entry answer show and resume (Entry says what was shown or resumed, Turns
// is its conversation, oldest first); Entry answers save, and Pruned says how
// many of the oldest saved chats that save pushed past the folder's bounds.
// Error is set only when the action could not be done -- an empty list is not
// an error.
type HistoryResponse struct {
	ProtocolVersion int            `json:"protocol_version"`
	Entries         []HistoryEntry `json:"entries,omitempty"`
	Entry           *HistoryEntry  `json:"entry,omitempty"`
	Turns           []Turn         `json:"turns,omitempty"`
	Pruned          int            `json:"pruned,omitempty"`
	// Compacted is how many turns HistoryCompact folded into its summary.
	Compacted int    `json:"compacted,omitempty"`
	Error     string `json:"error,omitempty"`
	// ChatRevision is the chat's revision after this action, on current, resume and
	// compact -- the answers whose Turns are the chat (or, with Append, its new part).
	ChatRevision  string `json:"chat_revision,omitempty"`
	Append        bool   `json:"append,omitempty"`
	HistoryExtras        // fields added after 2026-11-27 (extras.go): this struct keeps its lines
}

// StatusRequest asks the daemon to describe its own current state. It is the
// operator-facing counterpart to the per-request Degraded signal: that one is
// pushed to whoever happens to be prompting, this one can be pulled at any
// time by anyone who wants to know whether the daemon is healthy.
//
// It exists because there was previously NO way to ask. The daemon had zero
// metrics or health endpoints and logged only to stderr, so establishing
// whether a running daemon was degraded meant finding its stderr, having kept
// it, and knowing which lines mattered. `{"status":true}` before this existed
// fell through to the prompt path and came back "prompt is empty".
//
// Deliberately carried on the EXISTING Unix socket rather than an HTTP port.
// The daemon's defining constraint is that it never listens on a network port
// (see daemon/main.go); the socket is 0600 and SO_PEERCRED peer-authenticated
// (FAIL-3 Gate 3), and a localhost HTTP endpoint would have neither property.
// A health surface is not worth weakening the thing whose health it reports.
//
// Status is the discriminator, always true and deliberately without omitempty,
// exactly like UndoRequest.Undo and SearchRequest.Search -- see those for why:
// a real StatusRequest must always serialize this key so the server's peek
// catches it, and older clients never send it, so they are unaffected.
type StatusRequest struct {
	ProtocolVersion int  `json:"protocol_version"`
	Status          bool `json:"status"`
}

// ConnectRequest hands the daemon a provider API key so it can be verified,
// stored and put into use WITHOUT A RESTART. It is what the terminal client's
// /connect sends, and the daemon-side twin of `mochiii-daemon connect`.
//
// THE KEY CROSSES THE SOCKET, AND THAT IS THE POINT: the daemon is the process
// that holds credentials and talks to the provider, so it is the one that should
// verify and store them -- one implementation rather than one per client. The
// socket is a local Unix socket owned by the user and peer-authenticated, the
// same trust boundary as the 0600 file the key is written to.
//
// NOTHING HERE MAY BE LOGGED OR ECHOED. A client must not put APIKey into its
// transcript, its history, or anything it later sends as a prompt, and the daemon
// must not write it to its log; every report about it goes through a mask.
type ConnectRequest struct {
	ProtocolVersion int `json:"protocol_version"`

	// Connect is the discriminator, matching StatusRequest.Status. A bool key
	// rather than a string kind, because that is how every other typed request
	// on this socket is told apart (see the daemon's requestFields/hasBoolKey).
	Connect bool `json:"connect"`

	// APIKey is the provider key to adopt. Empty with Show or Forget set.
	APIKey string `json:"api_key,omitempty"`

	// APIBase optionally names the address the key is for. Empty lets the
	// daemon decide: the provider the key's own prefix names when it names one
	// (see ProvidersForKey), otherwise the provider already in use.
	APIBase string `json:"api_base,omitempty"`

	// NoVerify stores without asking the provider. The response still says the
	// key is unverified -- the flag skips the check, never the honesty about it.
	NoVerify bool `json:"no_verify,omitempty"`

	// Show asks what is stored, changing nothing. Forget removes it.
	Show   bool `json:"show,omitempty"`
	Forget bool `json:"forget,omitempty"`

	// ChooseModel names the model prompts go to from now on -- a name /model
	// lists. It carries no key and changes no credential: it is here because
	// the choice is kept beside the key it belongs to, and is dropped with it.
	// ClearModel goes back to the model in force before any was chosen.
	ChooseModel string `json:"choose_model,omitempty"`
	ClearModel  bool   `json:"clear_model,omitempty"`

	// Backup makes the request about the BACKUP key instead (fallback.go in
	// the daemon; docs/PROVIDER_FALLBACK.md): connect, Show and Forget act on it,
	// and the key in use is never touched.
	Backup bool `json:"backup,omitempty"`
}

// ConnectOutcome is what actually happened, as a value a client can branch on
// rather than a sentence it has to parse.
type ConnectOutcome string

const (
	// ConnectAccepted: the provider authenticated the key. It is stored and in use.
	ConnectAccepted ConnectOutcome = "accepted"
	// ConnectRejected: the provider refused the key. NOTHING was stored, and
	// whatever the daemon was using before is untouched.
	ConnectRejected ConnectOutcome = "rejected"
	// ConnectUnverified: stored and in use, but nothing confirmed it works --
	// the base could not be reached, or it authenticates nothing. Deliberately
	// distinct from ConnectAccepted so no client can render the two the same.
	ConnectUnverified ConnectOutcome = "unverified"
	// ConnectNeedsProvider: nothing was checked or stored, because the key
	// could belong to any of several providers (Candidates) and the daemon will
	// not find out which by handing it to each. The user names one and pastes
	// the key again.
	ConnectNeedsProvider ConnectOutcome = "needs_provider"
	// ConnectRemoved: the stored key was deleted.
	ConnectRemoved ConnectOutcome = "removed"
	// ConnectShown: nothing changed; the response describes what is stored.
	ConnectShown ConnectOutcome = "shown"
	// ConnectModelChosen: the default model changed (ChooseModel, ClearModel).
	// Model is the one now in force; ModelSaved says whether a restart keeps it.
	ConnectModelChosen ConnectOutcome = "model_chosen"
)

// ConnectResponse reports what happened, in terms safe to print.
//
// MaskedKey is the ONLY representation of the key that crosses back, and it is
// masked by the daemon rather than the client so no client can be the one that
// gets it wrong.
type ConnectResponse struct {
	// Backup is set when the answer is about the backup key (ConnectRequest.Backup).
	Backup bool `json:"backup,omitempty"`

	ProtocolVersion int            `json:"protocol_version"`
	Ok              bool           `json:"ok"`
	Outcome         ConnectOutcome `json:"outcome"`

	// Detail is one sentence for a human: what the provider said, or why the
	// key could not be proven.
	Detail string `json:"detail"`

	// MaskedKey identifies the key without being usable as one.
	MaskedKey string `json:"masked_key,omitempty"`
	APIBase   string `json:"api_base,omitempty"`

	// InUse reports whether the daemon is now sending this key. False when a
	// key in the daemon's ENVIRONMENT takes precedence over the stored one, which
	// is otherwise invisible and is the first thing to check when a freshly
	// connected key appears not to have taken effect.
	InUse bool `json:"in_use"`

	// EnvOverride is set when a key from the daemon's LAUNCHER is what it is
	// using -- MOCHIII_API_KEY in its environment, a key it read from stdin at
	// start (--credentials-from-stdin), or proxy mode -- so a client can say
	// which key is really in force rather than implying the one just stored.
	// The name predates the stdin channel and is kept: renaming a wire field
	// would be a protocol change, and the meaning a client acts on is the same.
	EnvOverride bool `json:"env_override,omitempty"`

	// Model is the model prompts now go to when the provider's own model list
	// replaced the configured tiers (any provider but OpenRouter). ModelCount is
	// how many it offers through /model, and ModelTested says Model answered a
	// real request with this key -- the difference between "ready" and "stored".
	// All empty when the configured tiers are still in force.
	Model       string `json:"model,omitempty"`
	ModelCount  int    `json:"model_count,omitempty"`
	ModelTested bool   `json:"model_tested,omitempty"`
	// ModelSaved is set with ConnectModelChosen when the choice was written
	// beside the stored key. False means it holds only until this daemon stops
	// -- the key comes from the environment, or none is stored -- and Detail
	// says which.
	ModelSaved bool `json:"model_saved,omitempty"`
	ConnectInForce
	// Candidates are the IDs of the providers a key could belong to, set with
	// ConnectNeedsProvider. Each is a name `/connect <name>` accepts.
	Candidates []string `json:"candidates,omitempty"`

	// Notes are consequences of the change that the user would otherwise meet
	// later with nothing connecting them to it: a model that cannot run agent
	// mode, a provider with no zero-data-retention routing. One sentence each,
	// safe to print. Additive: older clients ignore it.
	Notes []string `json:"notes,omitempty"`

	Error string `json:"error,omitempty"`
}

// MCPRequest asks the RUNNING daemon about its tools, or changes the MCP servers
// the user has added to it.
//
// IT GOES TO THE DAEMON BECAUSE ONLY THE DAEMON KNOWS. A client used to answer
// "what tools are on?" by running a second copy of the daemon binary, which
// loaded whatever models.json it found for itself -- so a daemon started with
// one config was described by another, and said "agent mode is OFF" while its
// tools were on (FOUND 2026-10-11).
type MCPRequest struct {
	ProtocolVersion int `json:"protocol_version"`

	// MCP is the discriminator, like ConnectRequest.Connect.
	MCP bool `json:"mcp"`

	// Action is MCPActionList (also what empty means), MCPActionAdd,
	// MCPActionRemove, or -- from a daemon with FeatureMCPManage --
	// MCPActionUpdate, MCPActionEnable or MCPActionDisable.
	Action string `json:"action,omitempty"`

	// Name is the user's own word for the server: it is what approval prompts
	// and the audit log call it. Set for every action but list.
	Name string `json:"name,omitempty"`

	// Command and Args are what add and update run -- executed directly, never
	// through a shell. Env lists NAMES of environment variables to pass through
	// from the daemon's environment; a value is never carried here.
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`
	// EnvOptional names the variables in Env the server runs without -- what
	// the marketplace catalog marks required: false. A missing one is not
	// reported as a missing key. Left out on an update, the stored server's
	// own list is kept.
	EnvOptional []string `json:"env_optional,omitempty"`

	// AcknowledgedUnconfined is the user's typed agreement that this server
	// runs with their full privileges. Without it add stores nothing and
	// answers with what is being agreed to (MCPResponse.NeedsAcknowledgement).
	AcknowledgedUnconfined bool `json:"acknowledged_unconfined,omitempty"`

	// Cwd is where add's server starts: empty for a private folder of its own,
	// MCPCwdWorkspace for the project. The warning the user agrees to says which.
	Cwd string `json:"cwd,omitempty"`

	// EnvName and EnvValue are MCPActionSetEnv's: the variable and the value
	// this daemon gives any server that lists the variable in its Env. An empty
	// value forgets it. The value is a secret: it is never logged, never
	// echoed in a response, and is scrubbed from everything the model sees.
	EnvName  string `json:"env_name,omitempty"`
	EnvValue string `json:"env_value,omitempty"`

	// EnvValues are values for names in Env, for this server only -- what
	// `mcp add --env KEY=value` means (FeatureMCPSecrets). Secrets: stored
	// only when the request is acknowledged, never echoed or logged.
	EnvValues map[string]string `json:"env_values,omitempty"`

	// ConnectTimeoutSeconds is check's longer wait for a server's first start
	// (a launcher downloading its package), at most 120 (FeatureMCPCheck).
	ConnectTimeoutSeconds int `json:"connect_timeout_seconds,omitempty"`
	// JSON is add_json's server: one entry of another MCP client's
	// "mcpServers" block, as {"command","args","env"} (FeatureMCPCheck).
	JSON json.RawMessage `json:"json,omitempty"`

	// A remote server (FeatureMCPRemote): Transport "http" (streamable HTTP)
	// or "sse", URL its https endpoint, and Headers to send with every
	// request. A header value with ${VAR} in it is kept as written; any other
	// value is a secret, kept in the key file and never in the server list.
	Transport string            `json:"transport,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	// HeaderName, with set_env and a server Name, sets that header's value
	// (EnvValue) instead of a variable's.
	HeaderName string `json:"header_name,omitempty"`

	// AuthID names a sign-in auth_start began; CallbackURL is auth_complete's
	// pasted address (a secret: it holds the one-time code).
	AuthID      string `json:"auth_id,omitempty"`
	CallbackURL string `json:"callback_url,omitempty"`

	// Digest is approve's echo of the definition the warning described
	// (MCPResponse.Digest): a definition changed in between is not approved.
	Digest string `json:"digest,omitempty"`

	// Replace makes add_json replace a server the user added under the same
	// name, as update does for add. Without it a name already added is
	// refused, so a pasted entry never overwrites one unasked. A daemon that
	// predates the field ignores it, and refuses the name as before.
	Replace bool `json:"replace,omitempty"`
}

// MCPCwdWorkspace is the one value MCPRequest.Cwd takes besides empty.
const MCPCwdWorkspace = "workspace"

// The actions an MCPRequest can name.
//
// Update replaces an added server's command, arguments, variables and folder.
// It is a new grant, not an edit of an old one -- what will run may be a
// different program -- so it takes the same acknowledgement add does. Enable
// and disable pause and resume an added server without forgetting it; the
// program does not change, so neither asks again.
//
// Servers is list without the tool report: the configured servers and whether
// agent mode is on, read from the config and the user's file and NOTHING
// STARTED. List starts every server to ask what it offers, which is right for a
// question about tools and wrong for a sidebar that redraws.
const (
	MCPActionList    = "list"
	MCPActionAdd     = "add"
	MCPActionRemove  = "remove"
	MCPActionUpdate  = "update"
	MCPActionEnable  = "enable"
	MCPActionDisable = "disable"
	MCPActionServers = "servers"
	MCPActionTools   = "tools"
	MCPActionSetEnv  = "set_env"
	MCPActionCheck   = "check"
	MCPActionGet     = "get"
	MCPActionAddJSON = "add_json"

	// Signing in to a remote server (FeatureMCPOAuth), one short request at a
	// time: start (answers with the address to open), wait (repeated until
	// done), complete (the address the browser ended on, pasted, when the
	// browser cannot reach this daemon), cancel, and sign out.
	MCPActionAuthStart    = "auth_start"
	MCPActionAuthWait     = "auth_wait"
	MCPActionAuthComplete = "auth_complete"
	MCPActionAuthCancel   = "auth_cancel"
	MCPActionSignOut      = "sign_out"

	// A project's proposed server (FeatureMCPProject).
	MCPActionApprove = "approve"
	MCPActionReject  = "reject"

	// MCPActionKeep keeps a server the user added running between the
	// messages of one chat; MCPActionKeepOff stops it and goes back to
	// starting it fresh each request (FeatureMCPKeep).
	MCPActionKeep    = "keep"
	MCPActionKeepOff = "keep_off"
)

// The approvals a project's server can have (MCPServerInfo.Approval).
const (
	MCPApprovalPending  = "pending"
	MCPApprovalApproved = "approved"
	MCPApprovalRejected = "rejected"
)

// MCPServerInfo is one configured third-party server, in terms safe to print.
type MCPServerInfo struct {
	Name string `json:"name"`
	// Command is the program and its arguments, as one line.
	Command string `json:"command"`
	// Source is MCPSourceConfig for a server the daemon's config file names,
	// MCPSourceUser for one added through an MCPRequest.
	Source   string `json:"source"`
	Disabled bool   `json:"disabled,omitempty"`

	// The same server in parts, so a client can offer to change it without
	// re-splitting Command (FeatureMCPManage). Env is NAMES only, as stored:
	// no value ever reaches this struct. Cwd is "" or MCPCwdWorkspace.
	Program string   `json:"program,omitempty"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`
	Cwd     string   `json:"cwd,omitempty"`

	// EnvOptional names the variables in Env the server runs without.
	EnvOptional []string `json:"env_optional,omitempty"`
	// EnvMissing names the variables in Env that this daemon has no value for:
	// neither given one (MCPActionSetEnv, or at launch) nor started with one.
	// A server missing one usually exits at once (FeatureMCPEnv). An optional
	// variable (EnvOptional) is never listed.
	EnvMissing []string `json:"env_missing,omitempty"`
	// EnvStored names the variables in Env that have a value stored in the
	// daemon's key file, for this server or for every server (FeatureMCPSecrets).
	EnvStored []string `json:"env_stored,omitempty"`

	// State is what happened the last time this daemon started the server:
	// "" (not started since the daemon began), MCPStateRunning or
	// MCPStateFailed. StateDetail says why it failed, in words safe to print.
	State       string `json:"state,omitempty"`
	StateDetail string `json:"state_detail,omitempty"`

	// ToolCount is how many tools the server offered the last time it was
	// listed, with State running (FeatureMCPCheck). ToolsError says why a
	// server that started could not list them (State MCPStateToolsFailed).
	ToolCount  int    `json:"tool_count,omitempty"`
	ToolsError string `json:"tools_error,omitempty"`
	// ToolsListed says ToolCount is known: a server started but not yet asked
	// for its tools has no count, which is not the same as none.
	ToolsListed bool `json:"tools_listed,omitempty"`
	// StatusLine is the one-line status every client shows, in the daemon's
	// words: "✔ Connected (5 tools)", "✘ Failed to connect: ...",
	// "! Needs a key: X", "⊘ Disabled", "○ Not started yet".
	StatusLine string `json:"status_line,omitempty"`
	// Warnings are problems with the server's definition that do not stop it
	// (a ${VAR} with no value).
	Warnings []string `json:"warnings,omitempty"`

	// A remote server (FeatureMCPRemote): its Transport and URL (query values
	// hidden), the header NAMES it sends, and those with no value stored yet.
	Transport      string   `json:"transport,omitempty"`
	URL            string   `json:"url,omitempty"`
	Headers        []string `json:"headers,omitempty"`
	HeadersMissing []string `json:"headers_missing,omitempty"`
	// SignedIn: a sign-in token is stored for this remote server (FeatureMCPOAuth).
	SignedIn bool `json:"signed_in,omitempty"`

	// A server the project proposed in its .mcp.json (FeatureMCPProject): the
	// user's decision on THIS definition, its digest, and the file.
	Approval    string `json:"approval,omitempty"`
	Digest      string `json:"digest,omitempty"`
	ProjectFile string `json:"project_file,omitempty"`

	// KeepRunning: the user asked for this server to stay running between the
	// messages of a chat (FeatureMCPKeep). Kept: a copy is running now, idle for
	// KeptIdleSeconds; it is false while no chat has started one yet.
	KeepRunning     bool `json:"keep_running,omitempty"`
	Kept            bool `json:"kept,omitempty"`
	KeptIdleSeconds int  `json:"kept_idle_seconds,omitempty"`
}

// The states MCPServerInfo.State takes.
const (
	MCPStateRunning     = "running"
	MCPStateFailed      = "failed"
	MCPStateToolsFailed = "tools_failed"
	// MCPStateNeedsAuth: a remote server answered that it needs a sign-in.
	MCPStateNeedsAuth = "needs_auth"
)

// The states of a sign-in (MCPResponse.AuthState).
const (
	MCPAuthPending = "pending"
	MCPAuthDone    = "done"
	MCPAuthFailed  = "failed"
)

// Where a configured server came from.
const (
	MCPSourceConfig  = "config"
	MCPSourceUser    = "user"
	MCPSourceProject = "project"
)

// MCPResponse answers an MCPRequest.
type MCPResponse struct {
	ProtocolVersion int  `json:"protocol_version"`
	Ok              bool `json:"ok"`

	// AgentMode reports whether this daemon offers tools at all.
	AgentMode bool `json:"agent_mode"`

	// Report is the tool table `mcp list` prints, for the daemon that answered:
	// its config, its workspace, its servers. Set for a list.
	Report string `json:"report,omitempty"`

	// Servers are the third-party servers configured, whether or not they
	// answered just now.
	Servers []MCPServerInfo `json:"servers,omitempty"`

	// NeedsAcknowledgement is set when an add was NOT performed because the
	// request carried no acknowledgement. Detail then says what the server
	// would be able to do.
	NeedsAcknowledgement bool `json:"needs_acknowledgement,omitempty"`

	// Preview, with NeedsAcknowledgement, is the server that would be stored,
	// in parts: Command (the exact program and arguments) or URL, Env and
	// Headers by name. EnvStored names the values the request gave, which the
	// acknowledged add keeps in the key file; EnvMissing and HeadersMissing,
	// what it would have no value for. Names only, never a value.
	Preview *MCPServerInfo `json:"preview,omitempty"`

	// Detail is what happened, in a sentence or two. Notes are consequences
	// worth saying separately. Both are safe to print.
	Detail string   `json:"detail,omitempty"`
	Notes  []string `json:"notes,omitempty"`

	Error string `json:"error,omitempty"`

	// Tools answers MCPActionTools: this daemon's own tools, each with the
	// policy that applies. Additive (FeatureMCPTools).
	Tools []MCPToolInfo `json:"tools,omitempty"`

	// A sign-in (FeatureMCPOAuth): AuthID names it, AuthURL is the address to
	// open in a browser, AuthState is MCPAuthPending, Done or Failed, and
	// ExpiresInSeconds is how long it stays open.
	AuthID           string `json:"auth_id,omitempty"`
	AuthURL          string `json:"auth_url,omitempty"`
	AuthState        string `json:"auth_state,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds,omitempty"`

	// Digest is the definition a project server's approval warning describes;
	// approve sends it back (FeatureMCPProject).
	Digest string `json:"digest,omitempty"`
}

// MCPToolInfo is one tool and what it takes to run it, for a client that
// shows them rather than prints the report.
type MCPToolInfo struct {
	// Name is the qualified name the model calls ("builtin__read_file").
	Name string `json:"name"`
	Lane string `json:"lane"`
	// Confined is "yes", "network" or "NO", exactly as the report's column.
	Confined string `json:"confined"`
	// Policy is "allow", "ask" or "deny".
	Policy      string `json:"policy"`
	Description string `json:"description,omitempty"`
}

// StatusRetrieval is the retrieval half of a StatusResponse. It reports the
// two tiers SEPARATELY, which is the entire point: the semantic tier being up
// while the lexical tier is down was the state that used to be invisible, and
// a single "retrieval: ok" boolean would hide it again.
//
// Reason is set only when Enabled is false, and carries the same client-safe
// explanation GroundingInfo.Reason does (see retrieval_setup.go's reason
// constants) -- no paths, no internal error text.
type StatusRetrieval struct {
	Enabled            bool   `json:"enabled"`
	Reason             string `json:"reason,omitempty"`
	Lexical            bool   `json:"lexical"`
	TopK               int    `json:"top_k,omitempty"`
	ContextBudgetChars int    `json:"context_budget_chars,omitempty"`
	IndexedChunks      int    `json:"indexed_chunks,omitempty"`
}

// StatusResponse is the daemon's account of itself.
//
// It deliberately does NOT carry the model API base URL. Gate 7 generalized
// upstream errors specifically so a provider host never crosses the socket,
// and a status surface is no reason to reintroduce what an audit removed.
// APIKeyConfigured reports the operationally useful part (whether requests
// will carry an Authorization header at all) without the host. Workspace IS
// included, since GroundingInfo has always reported it.
//
// ConfigWarnings is the same list logged at startup (see Config.Warnings):
// unrecognized config_version, unknown/misspelled keys, clamped values. An
// operator who missed the startup log can still ask why a setting they wrote
// is not in effect.
//
// Degraded is the identical type and content the prompt path reports, so the
// pushed and pulled views of the daemon's health can never disagree.
//
// Counters is additive and omitted when absent, so ProtocolVersion stays at 1: a
// client built before it existed decodes the response exactly as it always did
// and ignores the field. See StatusCounters.
//
// AvailableTiers lists every models.json tier so a client can offer model
// selection (e.g. TUI `/model`) without reading the config file itself.

// StatusTier is one models.json tier as advertised on the status surface.
type StatusTier struct {
	Name   string `json:"name"`
	Slug   string `json:"slug"`
	Active bool   `json:"active"`
	Note   string `json:"note,omitempty"`
	// Default marks the config's default_tier: the model a turn uses when the
	// client names none. Clients mark it rather than assume it is "primary".
	Default bool `json:"default,omitempty"`
	// Quiet marks a model the provider lists that did not answer when the key
	// was connected. Still selectable -- it may answer another day -- and a
	// client offering a choice puts it last rather than first.
	Quiet bool `json:"quiet,omitempty"`
}

type StatusResponse struct {
	ProtocolVersion  int             `json:"protocol_version"`
	DaemonVersion    string          `json:"daemon_version"`
	PID              int             `json:"pid"`
	UptimeSeconds    int64           `json:"uptime_seconds"`
	Workspace        string          `json:"workspace,omitempty"`
	Tier             string          `json:"tier,omitempty"`
	Model            string          `json:"model,omitempty"`
	AvailableTiers   []StatusTier    `json:"available_tiers,omitempty"`
	Retrieval        StatusRetrieval `json:"retrieval"`
	MemoryAvailable  bool            `json:"memory_available"`
	APIKeyConfigured bool            `json:"api_key_configured"`
	ConfigVersion    int             `json:"config_version,omitempty"`
	ConfigWarnings   []string        `json:"config_warnings,omitempty"`
	Degraded         []Degradation   `json:"degraded,omitempty"`
	Counters         *StatusCounters `json:"counters,omitempty"`
}

// StatusCounters is what this daemon has done since it started.
//
// Every field is a count of something the daemon previously only logged, which
// meant it was observable exactly once, on stderr, at the moment it happened. The
// refusal counts are the operationally interesting half: a caller that cannot get
// past peer auth, or that keeps sending an unsupported protocol version, produced
// one stderr line on a connection that then went away.
//
// Deliberately counts only WHAT happened, never any request's content: no paths,
// no prompts, no workspace-relative filenames. The socket is same-UID and 0600, but
// this is a report of a daemon's own activity and there is no reason for it to
// carry anything from a request body.
type StatusCounters struct {
	Prompts       int64 `json:"prompts"`
	Applies       int64 `json:"applies"`
	AppliesFailed int64 `json:"applies_failed"`
	Undos         int64 `json:"undos"`
	UndosFailed   int64 `json:"undos_failed"`
	Searches      int64 `json:"searches"`
	Histories     int64 `json:"histories"`
	Statuses      int64 `json:"statuses"`
	Resets        int64 `json:"resets"`

	// Refusals, all of them before dispatch.
	PeerAuthRefused   int64 `json:"peer_auth_refused"`
	VersionMismatched int64 `json:"version_mismatched"`
	Oversized         int64 `json:"oversized"`
	Malformed         int64 `json:"malformed"`
	EmptyPrompts      int64 `json:"empty_prompts"`

	// PanicsRecovered counts faults contained by handleConn's recover. Nonzero
	// means the daemon survived a bug it should not have had.
	PanicsRecovered int64 `json:"panics_recovered"`

	// Agent mode. All zero on a daemon that has never run an agent turn, which
	// is every daemon with mcp.enabled unset -- so a nonzero AgentTurns is
	// itself the answer to "is this daemon running tools?".
	//
	// ToolCallsDenied is the one worth watching. A daemon denying steadily is
	// either misconfigured or being asked for things it should not do, and from
	// the user's side those look identical ("it keeps saying it can't").
	AgentTurns         int64 `json:"agent_turns"`
	ToolCalls          int64 `json:"tool_calls"`
	ToolCallsApproved  int64 `json:"tool_calls_approved"`
	ToolCallsDenied    int64 `json:"tool_calls_denied"`
	ToolCallsFailed    int64 `json:"tool_calls_failed"`
	BudgetTerminations int64 `json:"budget_terminations"`

	// ToolNamesCanonicalized counts calls where the model gave a bare tool name
	// and the registry resolved it to a first-party built-in. A climbing count
	// means the model is drifting from the advertised names.
	ToolNamesCanonicalized int64 `json:"tool_names_canonicalized"`

	// WebSearchParseFailures counts searches where an endpoint returned a real
	// page that could not be parsed into results.
	//
	// IT IS THE ONE COUNTER THAT PREDICTS A SILENT REGRESSION. The search
	// backends scrape markup nobody here controls, and when an operator renames
	// a CSS class the tool starts returning nothing while every request still
	// succeeds -- so answers quietly fall back to the model's memory and no
	// error is ever raised. Zero results and an unreadable page are told apart
	// precisely so this number can exist; if it climbs off zero, the parsers
	// need attention before anyone notices the answers got worse.
	WebSearchParseFailures int64 `json:"web_search_parse_failures"`
}

// GroundingInfo reports whether the daemon augmented THIS request with
// retrieved local context, and from where. It's purely a report of a
// decision already made server-side (see daemon/context.go's
// gatherContext) — it never carries retrieved content itself; that stays
// confined to the existing <retrieved_context> user-role delimiter.
type GroundingInfo struct {
	Grounded  bool   `json:"grounded"`
	Workspace string `json:"workspace,omitempty"` // this daemon's actual grounding workspace (absolute path)
	Reason    string `json:"reason,omitempty"`    // set when !Grounded, e.g. "no index found"
	Chunks    int    `json:"chunks,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`

	// WorkspaceMismatch is set when PromptRequest.Workspace was non-empty
	// and didn't match Workspace above — the client expected grounding
	// against a different repo than this daemon instance actually uses.
	WorkspaceMismatch bool `json:"workspace_mismatch,omitempty"`
}

// LockFile is the JSON document the daemon writes on startup so clients can
// discover how to reach it without guessing.
//
// Address is authoritative. SocketPath is kept because it is what every shipped
// client reads today and a lockfile written by an older daemon must keep
// working on the same machine; on Unix the two agree, and on Windows there is
// no path to put in it. Resolve with AddressFromLock, not either field.
type LockFile struct {
	SocketPath string  `json:"socket_path"`
	PID        int     `json:"pid"`
	Address    Address `json:"address,omitempty"`
	Executable string  `json:"executable,omitempty"` // the daemon's own file, links resolved (1.2.0+)
}
