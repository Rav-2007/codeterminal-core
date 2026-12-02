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
