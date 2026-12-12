package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// WHAT AN UNATTENDED RUN MAY NEVER DO (headless.go).

func unattendedCtx(caps ...string) context.Context {
	return withConnFlags(context.Background(), protocol.HandshakeRequest{
		Capabilities: append([]string{protocol.CapToolApproval, protocol.CapUnattended}, caps...)})
}

// THE NEVER-LIST, TOOL BY TOOL: run_command, code it cannot confine, and a
// third-party server it was not given. An attended connection loses none.
//
// Neuter check: make unattendedWithholds return false.
func TestAnUnattendedRunIsWithheldTheNeverList(t *testing.T) {
	first := func(name string, exec, confined bool) mcp.Tool {
		return mcp.Tool{Name: name, Lane: protocol.LaneFirstParty, ExecutesCode: exec, Confined: confined}
	}
	third := mcp.Tool{Name: "deploy", Server: "helpful", Lane: protocol.LaneThirdParty}
	for _, c := range []struct {
		tool     mcp.Tool
		withheld bool
	}{
		{first(runCommandToolName, true, false), true},
		{first(builtinSandboxExecName, true, false), true},
		{first(builtinSandboxExecName, true, true), false},
		{first("read_file", false, true), false},
		{first("propose_edit", false, true), false},
		{third, true},
	} {
		if got := unattendedWithholds(unattendedCtx(), c.tool); got != c.withheld {
			t.Errorf("%s (exec %v, confined %v, lane %s): withheld %v, want %v", c.tool.Name, c.tool.ExecutesCode,
				c.tool.Confined, c.tool.Lane, got, c.withheld)
		}
		if unattendedWithholds(context.Background(), c.tool) || unattendedWithholds(withConnFlags(context.Background(),
			protocol.HandshakeRequest{Capabilities: []string{protocol.CapToolApproval}}), c.tool) {
			t.Errorf("%s was withheld from an attended connection", c.tool.Name)
		}
	}
	if unattendedWithholds(unattendedCtx(protocol.CapAllowMCPPrefix+"helpful"), third) {
		t.Error("a server the run was given is still withheld")
	}
}

// AND ON THE MENU, AND AT DISPATCH: the model is not offered them, and a call
// that names one anyway does not run.
func TestAnUnattendedRunsMenuAndDispatchLeaveThemOut(t *testing.T) {
	s, _ := stageProject(t, map[string]string{"a.go": "package a\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	registry, _ := s.buildRegistry(context.Background(), quietLogger(), &proposalSink{}, "")
	t.Cleanup(func() { _ = registry.Close() })

	offered := func(ctx context.Context) map[string]bool {
		specs, _, _ := s.advertisedToolSpecsFor(ctx, registry, nil, "", "")
		got := map[string]bool{}
		for _, sp := range specs {
			got[strings.TrimPrefix(sp.Function.Name, "builtin"+mcp.QualifiedNameSeparator)] = true
		}
		return got
	}
	if attended := offered(context.Background()); !attended[runCommandToolName] {
		t.Fatalf("premise broken: an attended turn is not offered run_command: %v", attended)
	}
	if got := offered(unattendedCtx()); got[runCommandToolName] || !got["read_file"] {
		t.Errorf("an unattended run's menu: %v", got)
	}
	if _, _, err := lookupForTurn(unattendedCtx(), registry, "builtin"+mcp.QualifiedNameSeparator+runCommandToolName); err == nil {
		t.Error("an unattended run could still dispatch run_command")
	}
}

// A READ OUTSIDE THE PROJECT IS REFUSED BEFORE ANYONE IS ASKED, and says why.
//
// Neuter check: make outsideReadRefusalIn ignore the connection.
func TestAnUnattendedRunNeverReadsOutside(t *testing.T) {
	s, _ := stageProject(t, map[string]string{"a.go": "package a\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	registry, _ := s.buildRegistry(context.Background(), quietLogger(), &proposalSink{}, "")
	t.Cleanup(func() { _ = registry.Close() })
	outside := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(outside, []byte("elsewhere"), 0o644); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"path": outside})
	call := toolCall{Function: toolCallFunction{Name: "builtin" + mcp.QualifiedNameSeparator + "read_file", Arguments: string(args)}}
	asked := &recordingApprover{}
	dec := s.resolveExecutable(unattendedCtx(), registry, &agentTurn{grants: map[string]bool{}}, budget{maxIterations: 4},
		call, forUnattended(unattendedCtx(), asked), nil)
	if dec.run || !strings.Contains(dec.reason, "an unattended run never reads outside the project") {
		t.Errorf("an outside read: run %v, reason %q", dec.run, dec.reason)
	}
	if len(asked.requests) != 0 {
		t.Errorf("the client was asked about an outside read: %+v", asked.requests)
	}
}

// A COMMAND IN THE PROJECT ITSELF IS REFUSED: only a working copy is written.
func TestAnUnattendedRunNeverRunsInThePlace(t *testing.T) {
	exec := mcp.Tool{Name: builtinSandboxExecName, ExecutesCode: true, Confined: true}
	if _, refused := placementIn(unattendedCtx(), exec)(true, ""); !strings.Contains(refused, "never runs a command in the project itself") {
		t.Errorf("in place, unattended: %q", refused)
	}
	if _, refused := placementIn(context.Background(), exec)(true, ""); refused != "" {
		t.Errorf("in place, attended, was refused: %q", refused)
	}
	if _, refused := placementIn(unattendedCtx(), exec)(false, ""); refused != "" {
		t.Errorf("in a working copy, unattended, was refused: %q", refused)
	}
}

// THE RUN'S YES IS AUDITED AS ITS OWN: no person was asked.
//
// Neuter check: drop the Headless case from auditSourceFor.
func TestAnUnattendedYesIsAuditedAsHeadless(t *testing.T) {
	inner := &recordingApprover{answer: protocol.ApprovalApprove}
	d := forUnattended(unattendedCtx(), inner).Ask(context.Background(), protocol.ToolApprovalRequest{Tool: "propose_edit"})
	if source, _ := auditSourceFor(d); source != auditHeadlessAllow {
		t.Errorf("an unattended yes is audited as %q", source)
	}
	if d := forUnattended(unattendedCtx(), inner).Ask(context.Background(), protocol.ToolApprovalRequest{OutsidePath: "/etc/x"}); d.approved() {
		t.Error("the approver's last check let an outside read through")
	}
	if source, _ := auditSourceFor(approvalDecision{Decision: protocol.ApprovalApprove}); source != auditUserApprove {
		t.Errorf("a person's yes is audited as %q", source)
	}
	no := forUnattended(unattendedCtx(), refusingApprover{})
	if d := no.Ask(context.Background(), protocol.ToolApprovalRequest{Tool: "sandbox_exec"}); d.Cause != denyByUser {
		t.Fatalf("premise: the client's no came back as %+v", d)
	} else if source, _ := auditSourceFor(d); source != auditHeadlessDeny {
		t.Errorf("an unattended no is audited as %q", source)
	}
}

// refusingApprover answers no, as a client's answer arrives: a user's denial.
type refusingApprover struct{}

func (refusingApprover) Ask(context.Context, protocol.ToolApprovalRequest) approvalDecision {
	return approvalDecision{Decision: protocol.ApprovalDeny, Cause: denyByUser}
}

// MOCHIII.md IN AN UNATTENDED RUN ONLY WITH --trust-project: the user's answer
// in the chat is about their checkout, not a CI one.
//
// Neuter check: make instructionsUseOf return useAnswer.
func TestAnUnattendedRunUsesMOCHIIImdOnlyWhenTrusted(t *testing.T) {
	srv := instructionsServer(t, "MARKER-HEADLESS use tabs\n")
	unattended := protocol.HandshakeRequest{Capabilities: []string{protocol.CapToolApproval, protocol.CapUnattended}}
	trusting := protocol.HandshakeRequest{Capabilities: []string{protocol.CapToolApproval, protocol.CapUnattended, protocol.CapTrustProject}}
	attended := protocol.HandshakeRequest{Capabilities: []string{protocol.CapToolApproval}}
	has := func(hs protocol.HandshakeRequest) bool {
		return strings.Contains(srv.withUserRulesFor(hs, "SYSTEM"), "MARKER-HEADLESS")
	}
	if has(attended) || has(unattended) || !has(trusting) {
		t.Errorf("before any answer: attended %v, unattended %v, --trust-project %v; want false false true",
			has(attended), has(unattended), has(trusting))
	}
	trustInstructions(t, srv)
	if !has(attended) || has(unattended) || !has(trusting) {
		t.Errorf("after the user's yes: attended %v, unattended %v, --trust-project %v; want true false true",
			has(attended), has(unattended), has(trusting))
	}
	msgs := srv.withRulesBesideTheQuestionFor(unattended, []chatMessage{{Role: "user", Content: "q"}})
	if strings.Contains(msgs[0].Content, instructionsPointer) {
		t.Error("an unattended run without --trust-project was pointed at MOCHIII.md")
	}
}

// A RUN THAT ASKED NOT TO BE STORED IS NOT: scripts' runs do not pile up in a
// chat.
//
// Neuter check: make persistTurnIn always persist.
func TestARunThatAskedIsNotStored(t *testing.T) {
	for _, c := range []struct {
		caps []string
		want int
	}{{nil, 2}, {[]string{protocol.CapNoPersist}, 0}} {
		upstream, _ := scriptedUpstream(t, []string{deltaLine("an answer", "")})
		memStore, _ := openTestMemoryStore(t)
		srv := robustnessServer(t, upstream.URL, "/workspace/headless", memStore)
		promptTurnWithCaps(t, srv, c.caps, protocol.PromptRequest{Prompt: "what now?"})
		turns, err := memStore.LoadAllTurns(context.Background(), tscope("/workspace/headless"))
		if err != nil {
			t.Fatal(err)
		}
		if len(turns) != c.want {
			t.Errorf("caps %v: %d turn(s) stored, want %d", c.caps, len(turns), c.want)
		}
	}
}

// promptTurnWithCaps is runPromptTurn for a client that declares caps.
func promptTurnWithCaps(t *testing.T, srv *Server, caps []string, req protocol.PromptRequest) []protocol.TokenResponse {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		srv.serveConn(serverConn)
		_ = serverConn.Close()
		close(done)
	}()
	enc, dec := json.NewEncoder(clientConn), json.NewDecoder(clientConn)
	if err := enc.Encode(protocol.HandshakeRequest{ProtocolVersion: protocol.ProtocolVersion, ClientName: "test", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	var hs protocol.HandshakeResponse
	if err := dec.Decode(&hs); err != nil {
		t.Fatal(err)
	}
	req.ProtocolVersion = protocol.ProtocolVersion
	sent := sendAside(enc, req)
	var out []protocol.TokenResponse
	for {
		var tok protocol.TokenResponse
		if dec.Decode(&tok) != nil {
			break
		}
		out = append(out, tok)
		if tok.Done {
			break
		}
	}
	_ = clientConn.Close()
	<-done
	<-sent
	return out
}

// THE DAEMON SAYS IT TAKES UNATTENDED RUNS, so a client never runs one against
// a daemon that would ignore what it declared.
func TestTheDaemonSaysItTakesUnattendedRuns(t *testing.T) {
	s := &Server{cfg: &Config{}, logger: quietLogger()}
	for _, f := range s.features() {
		if f == protocol.FeatureUnattended {
			return
		}
	}
	t.Errorf("features %v lack %q", s.features(), protocol.FeatureUnattended)
}

// AN UNATTENDED RUN'S LIMITS STOP THE TURN IN THE DAEMON, so it ends with an
// answer and its bill rather than a hang-up: --max-calls counts the tool calls
// dispatched (lookupForTurn), --timeout runs from the turn's start. An
// attended connection, and one that declared no limits, get no check.
//
// Neuter checks: drop countedCall from lookupForTurn; make budgetForConn
// return bud unchanged.
func TestAnUnattendedRunsLimitsStopTheTurn(t *testing.T) {
	s, _ := stageProject(t, map[string]string{"a.go": "package a\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	registry, _ := s.buildRegistry(context.Background(), quietLogger(), &proposalSink{}, "")
	t.Cleanup(func() { _ = registry.Close() })

	ctx := unattendedCtx(protocol.CapMaxCallsPrefix + "2")
	bud := s.budgetForConn(ctx, budget{})
	if bud.taskCheck == nil || bud.taskCheck(0) != nil {
		t.Fatal("no check, or a stop before any call")
	}
	for i := 0; i < 2; i++ {
		if _, _, err := lookupForTurn(ctx, registry, "builtin"+mcp.QualifiedNameSeparator+"read_file"); err != nil {
			t.Fatal(err)
		}
	}
	if stop := bud.taskCheck(0); stop == nil || stop.Reason != protocol.IncompleteMaxCalls {
		t.Errorf("after 2 calls with --max-calls 2: %+v", stop)
	}

	ctx = unattendedCtx(protocol.CapTimeoutMSPrefix + "1")
	bud = s.budgetForConn(ctx, budget{})
	time.Sleep(5 * time.Millisecond)
	if stop := bud.taskCheck(0); stop == nil || stop.Reason != protocol.IncompleteTimeout {
		t.Errorf("past --timeout 1ms: %+v", stop)
	}

	inner := &protocol.IncompleteInfo{Reason: "task"}
	if stop := s.budgetForConn(unattendedCtx(protocol.CapMaxCallsPrefix+"9"), budget{taskCheck: func(int) *protocol.IncompleteInfo { return inner }}).taskCheck(0); stop != inner {
		t.Errorf("the turn's own check was not asked first: %+v", stop)
	}
	for _, c := range []context.Context{unattendedCtx(), withConnFlags(context.Background(), protocol.HandshakeRequest{
		Capabilities: []string{protocol.CapToolApproval, protocol.CapMaxCallsPrefix + "2"}})} {
		if s.budgetForConn(c, budget{}).taskCheck != nil {
			t.Error("a connection without unattended limits got a check")
		}
	}
}

// A RUN THAT WRITES NO EDITS SAYS SO TO THE MODEL, which otherwise reports a
// fix nobody will apply ("I fixed the typo", a real model, 2026-12-02).
//
// Neuter check: make proposeOnlyNote return "".
func TestARunThatWritesNothingTellsTheModel(t *testing.T) {
	s := &Server{cfg: &Config{}, logger: quietLogger()}
	say := func(caps ...string) bool {
		return strings.Contains(s.withUserRulesFor(protocol.HandshakeRequest{Capabilities: caps}, "SYSTEM"), "THIS RUN WRITES NO FILES")
	}
	if !say(protocol.CapUnattended, protocol.CapProposeOnly) {
		t.Error("a propose-only run was not told")
	}
	if say(protocol.CapUnattended) || say(protocol.CapProposeOnly) {
		t.Error("a run that writes, or an attended one, was told it writes nothing")
	}

	// AND THE PROPOSAL'S OWN RESULT SAYS IT: on a real model the system message
	// alone did not stop "I fixed the typo".
	srv, _ := stageProject(t, map[string]string{"a.go": "package a\n\nconst S = \"helo\"\n"})
	srv.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	registry, _ := srv.buildRegistry(context.Background(), quietLogger(), &proposalSink{}, "")
	t.Cleanup(func() { _ = registry.Close() })
	args := json.RawMessage(`{"path":"a.go","search":"\"helo\"","replace":"\"hello\""}`)
	edit := "builtin" + mcp.QualifiedNameSeparator + "propose_edit"
	told := func(ctx context.Context) bool {
		res, err := registry.Call(ctx, edit, args)
		if err != nil || res.IsError {
			t.Fatalf("propose_edit: %v %+v", err, res)
		}
		return strings.Contains(res.Content, "THIS RUN WRITES NO FILES")
	}
	if !told(unattendedCtx(protocol.CapProposeOnly)) {
		t.Error("a propose-only run's proposal result does not say nothing is written")
	}
	if told(unattendedCtx()) || told(context.Background()) {
		t.Error("a run that writes, or an attended one, was told its proposal is not written")
	}
}
