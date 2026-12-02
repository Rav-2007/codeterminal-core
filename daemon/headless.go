package main

import (
	"context"
	"strings"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// WHAT AN UNATTENDED RUN MAY NEVER DO, WHATEVER IT ASKS (protocol/headless.go).
//
// A headless run (`mochiii -p ... --allow ...`) has nobody at the other end to
// answer a question, so its client answers every question from the flags it was
// started with. That is the client's half. This is the daemon's, and it is the
// half that holds when the client is wrong: a connection that declared
// CapUnattended is never offered, and is refused at dispatch, all of
//
//   - run_command: an unsandboxed shell with the user's whole environment, which
//     in CI means every token the job holds (it is withheld from long tasks
//     for the same reason: they run with nobody there to answer);
//   - code execution the daemon cannot confine (sandbox_exec where neither
//     bubblewrap nor Landlock is there);
//   - a third-party server's tools, unless the client named the server
//     (protocol.CapAllowMCPPrefix): a server can do anything;
//
// and it refuses before anyone is asked
//
//   - a read outside the project: in CI the home folder holds the runner's keys;
//   - a command in the project itself rather than in a working copy: what it
//     writes there, .git/hooks included, is never reviewed.
//
// Everything else that would ask is asked of the client, which answers at once,
// and its yes is audited as headless_allow: the log says no person said it.
//
// The network tools are left to the existing switch for them
// (protocol.CapNoNetworkTools), which a headless client declares unless it was
// allowed the web: off by default unattended, since an issue's text or a log
// is a way in, and a CI job is full of tokens.

// auditHeadlessAllow and auditHeadlessDeny are the audit sources of a yes and a
// no an unattended run's flags gave (auditSourceFor): no person was asked.
const (
	auditHeadlessAllow = "headless_allow"
	auditHeadlessDeny  = "headless_deny"
)

// connFlags is what a connection declared about how it is used.
type connFlags struct {
	unattended   bool
	trustProject bool
	noPersist    bool
	mcp          map[string]bool // third-party servers an unattended run may use
}

type connFlagsKey struct{}

// withConnFlags carries a connection's declaration into its context: set once,
// where the handshake is read, so every request on the connection has it.
func withConnFlags(ctx context.Context, hs protocol.HandshakeRequest) context.Context {
	f := connFlags{
		unattended:   hs.HasCapability(protocol.CapUnattended),
		trustProject: hs.HasCapability(protocol.CapTrustProject),
		noPersist:    hs.HasCapability(protocol.CapNoPersist),
	}
	for _, c := range hs.Capabilities {
		if name, ok := strings.CutPrefix(c, protocol.CapAllowMCPPrefix); ok && name != "" {
			if f.mcp == nil {
				f.mcp = map[string]bool{}
			}
			f.mcp[name] = true
		}
	}
	return context.WithValue(ctx, connFlagsKey{}, f)
}

func connFlagsOf(ctx context.Context) connFlags {
	f, _ := ctx.Value(connFlagsKey{}).(connFlags)
	return f
}

// unattendedWithholds reports whether an unattended connection is never
// offered tool, and is refused it if the model names it anyway (dropsForTurn,
// which both the menu and lookupForTurn ask).
func unattendedWithholds(ctx context.Context, tool mcp.Tool) bool {
	f := connFlagsOf(ctx)
	switch {
	case !f.unattended:
		return false
	case tool.Lane != protocol.LaneFirstParty:
		return !f.mcp[tool.Server]
	case tool.Name == runCommandToolName:
		return true
	case tool.ExecutesCode && !tool.Confined:
		return true
	}
	return false
}

// unattendedOutsideRead is outsideReadRefusal for this connection: every read
// outside the project, for an unattended one.
func outsideReadRefusalIn(ctx context.Context, spelt string) string {
	if connFlagsOf(ctx).unattended {
		return "an unattended run never reads outside the project"
	}
	return outsideReadRefusal(spelt)
}

// placementIn is the registry's placement of a call, and for an unattended
// connection a refusal of any command that would run in the project itself.
// Used as placementIn(ctx, spec)(registry.Placement(...)).
func placementIn(ctx context.Context, spec mcp.Tool) func(inPlace bool, refused string) (bool, string) {
	return func(inPlace bool, refused string) (bool, string) {
		if refused == "" && inPlace && spec.ExecutesCode && connFlagsOf(ctx).unattended {
			refused = "an unattended run never runs a command in the project itself, only in a working copy " +
				"(this one could not be made, or the configuration turns working copies off)"
		}
		return inPlace, refused
	}
}

// unattendedApprover asks the client for an unattended connection, and marks its
// answer as the run's (headless_allow in the audit). It refuses, without asking,
// what the daemon never lets such a run do: the checks above make those calls
// unreachable, and this is the last of them.
type unattendedApprover struct{ inner approver }

func (a unattendedApprover) Ask(ctx context.Context, req protocol.ToolApprovalRequest) approvalDecision {
	if req.OutsidePath != "" || req.InPlace {
		return denied(denyByNoChannel, 0)
	}
	d := askApproval(ctx, a.inner, req)
	d.Headless = true
	return d
}

// forUnattended is the approver a turn uses: appr itself, or for an unattended
// connection appr behind unattendedApprover.
func forUnattended(ctx context.Context, appr approver) approver {
	if !connFlagsOf(ctx).unattended {
		return appr
	}
	return unattendedApprover{inner: appr}
}

// persistTurnIn is persistTurn, unless the connection asked that its turns not
// be stored (protocol.CapNoPersist): a script's runs do not pile up in a chat.
// The chat's revision is reported as it stands.
func (s *Server) persistTurnIn(ctx context.Context, sc chatScope, prompt, answer string, incomplete *protocol.IncompleteInfo) (before, after string) {
	if !connFlagsOf(ctx).noPersist || s.memory == nil {
		return s.persistTurn(sc, prompt, answer, incomplete)
	}
	s.chatOf(sc).mu.Lock()
	defer s.chatOf(sc).mu.Unlock()
	rev := s.chatRevisionLocked(context.Background(), sc)
	return rev, rev
}

// instructionsUse is whose word decides whether a turn uses MOCHIII.md.
type instructionsUse int

const (
	useAnswer instructionsUse = iota // the user's answer for the project: the chat, the editor, a one-shot
	useForced                        // an unattended run started with --trust-project
	useNone                          // any other unattended run: a CI checkout is not the project said yes to
)

// instructionsUseOf is the use for a connection's flags.
func instructionsUseOf(f connFlags) instructionsUse {
	switch {
	case !f.unattended:
		return useAnswer
	case f.trustProject:
		return useForced
	}
	return useNone
}

// instructionsUseFor is instructionsUseOf for a handshake.
func instructionsUseFor(hs protocol.HandshakeRequest) instructionsUse {
	return instructionsUseOf(connFlagsOf(withConnFlags(context.Background(), hs)))
}
