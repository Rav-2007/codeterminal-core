package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	proposeOnly  bool            // it writes no edits (protocol.CapProposeOnly)
	mcp          map[string]bool // third-party servers an unattended run may use
	// maxCalls and timeout are the run's own limits (protocol.CapMaxCallsPrefix,
	// CapTimeoutMSPrefix), and limits what the connection has used of them.
	maxCalls int
	timeout  time.Duration
	limits   *connLimits
}

// connLimits is what an unattended connection has used of its limits: the
// tool calls it has dispatched, and the deadline its first turn set.
type connLimits struct {
	once     sync.Once
	deadline time.Time
	calls    atomic.Int64
}

type connFlagsKey struct{}

// withConnFlags carries a connection's declaration into its context: set once,
// where the handshake is read, so every request on the connection has it.
func withConnFlags(ctx context.Context, hs protocol.HandshakeRequest) context.Context {
	f := connFlags{
		unattended:   hs.HasCapability(protocol.CapUnattended),
		trustProject: hs.HasCapability(protocol.CapTrustProject),
		noPersist:    hs.HasCapability(protocol.CapNoPersist),
		proposeOnly:  hs.HasCapability(protocol.CapProposeOnly),
	}
	for _, c := range hs.Capabilities {
		if name, ok := strings.CutPrefix(c, protocol.CapAllowMCPPrefix); ok && name != "" {
			if f.mcp == nil {
				f.mcp = map[string]bool{}
			}
			f.mcp[name] = true
		}
		if n, ok := positiveAfter(c, protocol.CapMaxCallsPrefix); ok {
			f.maxCalls = n
		}
		if n, ok := positiveAfter(c, protocol.CapTimeoutMSPrefix); ok {
			f.timeout = time.Duration(n) * time.Millisecond
		}
	}
	if f.unattended && (f.maxCalls > 0 || f.timeout > 0) {
		f.limits = &connLimits{}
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

// positiveAfter is the positive number after prefix in c.
func positiveAfter(c, prefix string) (int, bool) {
	v, ok := strings.CutPrefix(c, prefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n > 0
}

// AN UNATTENDED RUN'S LIMITS END ITS TURN HERE, NOT BY A HANG-UP. The client
// used to close the connection at --max-calls or --timeout, and a turn whose
// client hung up sends no Done: what it had billed was lost (usage 0 in the
// json, 2026-12-02). The daemon now stops the turn at them as at any ceiling
// (budgetStop asks taskCheck first), answers from what was done, and sends
// the Done with the bill. Not a long task's segment, whose own check replaces
// this one (agentloop.go): the client still enforces them for --task runs.

// budgetForConn is bud with the connection's limits, if it declared any.
func (s *Server) budgetForConn(ctx context.Context, bud budget) budget {
	f := connFlagsOf(ctx)
	if f.limits == nil {
		return bud
	}
	f.limits.once.Do(func() {
		if f.timeout > 0 {
			f.limits.deadline = time.Now().Add(f.timeout)
		}
	})
	reserve := min(maxWrapUpReserve, f.timeout/5) // time kept for the answer, as turnreport.go keeps it
	inner := bud.taskCheck
	bud.taskCheck = func(calls int) *protocol.IncompleteInfo {
		if inner != nil {
			if stop := inner(calls); stop != nil {
				return stop
			}
		}
		return f.limits.reached(f.maxCalls, f.timeout, reserve)
	}
	return bud
}

// reached is the limit the run has met, or nil.
func (l *connLimits) reached(maxCalls int, timeout, reserve time.Duration) *protocol.IncompleteInfo {
	if maxCalls > 0 && l.calls.Load() >= int64(maxCalls) {
		return &protocol.IncompleteInfo{Reason: protocol.IncompleteMaxCalls,
			Detail: fmt.Sprintf("this run reached its --max-calls of %d tool calls before finishing.", maxCalls)}
	}
	if !l.deadline.IsZero() && time.Now().After(l.deadline.Add(-reserve)) {
		return &protocol.IncompleteInfo{Reason: protocol.IncompleteTimeout,
			Detail: fmt.Sprintf("this run reached its --timeout of %s before finishing.", timeout)}
	}
	return nil
}

// countedCall counts a tool call dispatched on an unattended connection with
// limits (lookupForTurn), and passes err through.
func countedCall(ctx context.Context, err error) error {
	if l := connFlagsOf(ctx).limits; l != nil && err == nil {
		l.calls.Add(1)
	}
	return err
}

// proposeOnlyNote is what the system message adds for an unattended run that
// writes no edits: the model is told, so its answer does not say it changed a
// file nobody will change.
func proposeOnlyNote(hs protocol.HandshakeRequest) string {
	if f := connFlagsOf(withConnFlags(context.Background(), hs)); !f.unattended || !f.proposeOnly {
		return ""
	}
	return "\n\nTHIS RUN WRITES NO FILES. It was started by a script without --allow edit: every edit you " +
		"propose is reported to a person as a diff for them to apply, and nothing in the project is changed. " +
		"In your answer, say what you propose to change and why; never say that a file was fixed or changed."
}

// proposedIn is a proposal tool's result as an unattended run that writes no
// edits gives it to the model: "Done: changed lines ..." gains the line that
// nobody will apply it. The system message says so too (proposeOnlyNote), and
// on a real model that was not enough (2026-12-02): the tool's own "Done" is
// what the answer echoes. Used as proposedIn(ctx)(handler(...)).
func proposedIn(ctx context.Context) func(mcp.Result, error) (mcp.Result, error) {
	return func(res mcp.Result, err error) (mcp.Result, error) {
		if f := connFlagsOf(ctx); err == nil && !res.IsError && f.unattended && f.proposeOnly {
			res.Content += "\n\nTHIS RUN WRITES NO FILES (it was started without --allow edit): this change is " +
				"only reported to a person as a diff to apply. In your answer, say you propose it; do not say " +
				"the file was fixed or changed."
		}
		return res, err
	}
}
