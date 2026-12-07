package protocol

// HEADLESS RUNS: `mochiii -p "..." --allow ... --output json`, from a script or
// CI (2026-12-01; the approved plan's PR 7).
//
// Nobody is there to answer a question, so what may happen is decided before
// the run starts, and THE DAEMON ENFORCES IT, not the client: a connection that
// declares CapUnattended is never offered, and never runs, what an unattended
// run must not do whatever its flags say (daemon/headless.go). The client then
// answers every question the daemon does ask from its flags, at once, so a CI
// job never waits on an answer nobody will give.
//
// Every one of these is a capability, declared in the handshake, rather than a
// field of the request: what a connection may do is settled when it connects,
// and PromptRequest keeps its lines (protocol.go must not grow).

// FeatureUnattended: the daemon understands CapUnattended and the capabilities
// below. A client refuses to run unattended against a daemon that does not say
// so, since an older one would ignore them.
const FeatureUnattended = "unattended"

// CapUnattended: nobody will answer a question on this connection. The daemon
// withholds run_command, code execution it cannot confine, and every
// third-party tool the client did not name (CapAllowMCPPrefix); refuses a read
// outside the project and a command in the project itself before anyone is
// asked; and audits an answer the client gives as headless_allow.
const CapUnattended = "unattended"

// CapTrustProject: an unattended run uses the project's MOCHIII.md. Without it
// an unattended run uses none, whatever the user answered in the chat: a CI
// checkout is not the project the user said yes to.
const CapTrustProject = "trust_project"

// CapNoPersist: the connection's turns are not stored in a chat.
const CapNoPersist = "no_persist"

// CapAllowMCPPrefix, followed by a server's name, lets an unattended run use
// that third-party server's tools ("allow_mcp:github").
const CapAllowMCPPrefix = "allow_mcp:"

// CapProposeOnly: this run writes no edits (no --allow edit). Every edit the
// model proposes is reported as a diff for a person to apply, so the daemon
// tells the model so, and it does not say a file was changed (2026-12-02: a
// real model said "I fixed the typo" over an edit that was never written).
const CapProposeOnly = "propose_only"

// FeatureUnattendedLimits: the daemon ends an unattended turn itself at the
// limits below, with an answer from what was done and the turn's bill, instead
// of the client hanging up on it (a hung-up turn's bill was lost, 2026-12-02).
// A long task's segments keep their own budget; the client enforces these for
// --task runs, and against a daemon without this feature.
const FeatureUnattendedLimits = "unattended_limits"

// CapMaxCallsPrefix and CapTimeoutMSPrefix, each followed by a positive
// number, are the run's --max-calls (tool calls) and --timeout (milliseconds):
// "max_calls:20", "timeout_ms:600000".
const (
	CapMaxCallsPrefix  = "max_calls:"
	CapTimeoutMSPrefix = "timeout_ms:"
)

// The Incomplete reasons of a turn the daemon stopped at those limits; the
// same words the client uses when it stops a run itself.
const (
	IncompleteMaxCalls = "max-calls"
	IncompleteTimeout  = "timeout"
)

// FeatureUnattendedSpend: the daemon holds a run's spend caps below, and ends a
// long task's segment at all of a run's limits too (--max-calls, --timeout, and
// these), with an answer and the bill. A client must not run a capped run
// against a daemon without it: it would run uncapped.
const FeatureUnattendedSpend = "unattended_spend"

// CapMaxUSDMicrosPrefix and CapMaxTokensPrefix, each followed by a positive
// number, are the run's --max-usd (in millionths of a dollar, so the number is
// whole) and --max-tokens (prompt and completion tokens over all its calls):
// "max_usd_micros:500000" for $0.50, "max_tokens:200000".
const (
	CapMaxUSDMicrosPrefix = "max_usd_micros:"
	CapMaxTokensPrefix    = "max_tokens:"
)

// The Incomplete reasons of a run the daemon stopped at its spend caps.
const (
	IncompleteMaxUSD    = "max-usd"
	IncompleteMaxTokens = "max-tokens"
)
