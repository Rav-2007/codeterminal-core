package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/editapply"
	"mochiii/protocol"
)

// MOCHIII.md AS EVERY KIND OF TURN SENDS IT (projectinstructions.go), and the
// draft turn that writes it.

// instructionsStateHome gives the test its own state folder, where the trust
// record lives.
func instructionsStateHome(t *testing.T) {
	t.Helper()
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("LOCALAPPDATA", stateHome)
}

const instructionsMarker = "MARKER-INSTRUCTIONS run the tests with make check"

// trustedFileIn writes MOCHIII.md into srv's project and says yes to it.
func trustedFileIn(t *testing.T, srv *Server) {
	t.Helper()
	writeProjectFile(t, srv.workspace, protocol.InstructionsFile, "# How we work\n"+instructionsMarker+"\n")
	trustInstructions(t, srv)
}

// checkInstructionsIn asserts one request: the file fenced in the system
// message, the pointer in the question, and the file's text nowhere else.
func checkInstructionsIn(t *testing.T, label string, body []byte) {
	t.Helper()
	msgs := sentMessages(t, body)
	if len(msgs) < 2 || msgs[0].Role != "system" {
		t.Fatalf("%s: not a request with a system message: %+v", label, msgs)
	}
	if !strings.Contains(msgs[0].Content, projectInstructionsOpenTag+"\n# How we work\n"+instructionsMarker+"\n"+projectInstructionsCloseTag) {
		t.Errorf("%s: the file is not fenced in the system message:\n%s", label, msgs[0].Content)
	}
	if n := strings.Count(string(body), "MARKER-INSTRUCTIONS"); n != 1 {
		t.Errorf("%s: the file's text is in the request %d times, want once (the system message)", label, n)
	}
	question := lastUserMessage(t, string(body))
	if !strings.Contains(question, instructionsPointer) {
		t.Errorf("%s: no pointer beside the question:\n%s", label, question)
	}
}

// A PLAIN TURN. Before a yes, the request is byte for byte the request with no
// file at all; after it, the file is fenced in the system message and pointed
// at beside the question.
//
// Neuter check: make withInstructions return systemPrompt unchanged.
func TestTrustedInstructionsReachAPlainTurn(t *testing.T) {
	instructionsStateHome(t)
	base, _, bodies := agentUpstream(t, textSSE("one"), textSSE("two"), textSSE("three"))
	sockAddr, _, srv := agentSocketServerWith(t, base, MCPConfig{}, discardLogger(), "BASE PROMPT.")

	finalMessage(t, sockAddr, "why is the sky blue?", nil)
	writeProjectFile(t, srv.workspace, protocol.InstructionsFile, "# How we work\n"+instructionsMarker+"\n")
	finalMessage(t, sockAddr, "why is the sky blue?", nil)
	trustInstructions(t, srv)
	finalMessage(t, sockAddr, "why is the sky blue?", nil)

	if len(*bodies) != 3 {
		t.Fatalf("model calls = %d, want 3", len(*bodies))
	}
	if string((*bodies)[1]) != string((*bodies)[0]) {
		t.Errorf("a file nobody said yes to changed the request:\nnone: %s\nfile: %s", (*bodies)[0], (*bodies)[1])
	}
	checkInstructionsIn(t, "the plain turn after a yes", (*bodies)[2])
}

// AN AGENT TURN: every request of it, each step after a tool as much as the
// first.
//
// Neuter check: drop the withInstructions call from withUserRules.
func TestTrustedInstructionsReachEveryRequestOfAnAgentTurn(t *testing.T) {
	instructionsStateHome(t)
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "builtin__read_file", `{"path":"inside.txt"}`),
		textSSE("it says HELLO"))
	cfg := MCPConfig{Enabled: true, Builtin: MCPBuiltinConfig{Tools: map[string]string{"read_file": PolicyAllow}}}
	sockAddr, _, srv := agentSocketServerWith(t, base, cfg, discardLogger(), "BASE PROMPT.")
	trustedFileIn(t, srv)

	taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "what does inside.txt say?"})
	if len(*bodies) != 2 {
		t.Fatalf("model calls = %d, want 2 (a tool, then the answer)", len(*bodies))
	}
	for i, body := range *bodies {
		checkInstructionsIn(t, "agent request "+string(rune('1'+i)), body)
	}
}

// A LONG TASK writes each segment's question afresh, so each segment must get
// the pointer again, and the file stays in its system message.
//
// Neuter check: put longtask.go's segmentMessages call back without
// withRulesBesideTheQuestion.
func TestTrustedInstructionsReachEachSegmentOfALongTask(t *testing.T) {
	instructionsStateHome(t)
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "builtin__update_tasks", `{"tasks":[{"id":"1","title":"Read the file","status":"active"}]}`),
		toolCallSSE("c2", "builtin__record_finding", `{"claim":"the file says HELLO","evidence":"inside.txt:1"}`),
		textSSE("HANDOFF-ONE: the file says HELLO; next, finish."),
		toolCallSSE("c3", "builtin__finish_task", `{"status":"done","summary":"It says HELLO."}`),
	)
	cfg := taskPolicies()
	cfg.Budget.Task = &MCPTaskBudgetConfig{SegmentCalls: 2}
	sockAddr, _, srv := agentSocketServerWith(t, base, cfg, discardLogger(), "BASE SYSTEM")
	trustedFileIn(t, srv)

	msgs := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "what does inside.txt say?", Mode: modeTask})
	if st := lastTaskStatus(t, msgs); len(*bodies) != 4 || st.Segment != 2 {
		t.Fatalf("model calls = %d over %d segment(s), want 4 over 2", len(*bodies), st.Segment)
	}
	for _, i := range []int{0, 3} { // each segment's first request
		checkInstructionsIn(t, "segment request "+string(rune('1'+i)), (*bodies)[i])
	}
}

// /team: every phase starts from the turn's system message, so every phase
// has the file.
func TestTrustedInstructionsReachEveryPhaseOfATeam(t *testing.T) {
	instructionsStateHome(t)
	base, _, bodies := agentUpstream(t, textSSE("plan: step one"), textSSE("done: step one"))
	s := loopServer(t, base, MCPConfig{Enabled: true})
	trustedFileIn(t, s)

	registry, _ := s.buildRegistry(context.Background(), s.logger, &proposalSink{}, "")
	t.Cleanup(func() { _ = registry.Close() })
	messages := s.withRulesBesideTheQuestion(buildChatMessages(s.withUserRules("BASE"), nil, "add a retry"))
	if _, err := s.runOrchestrated(context.Background(), time.Now(), registry, "m", "auto", messages,
		providerRouting{}, nil, func(string) error { return nil }, func(protocol.ToolActivity) {},
		nil, nil, func(protocol.Degradation) {}, []*agentRole{&rolePlanner, &roleCoder}); err != nil {
		t.Fatalf("runOrchestrated: %v", err)
	}
	if len(*bodies) != 2 {
		t.Fatalf("model calls = %d, want one per phase (2)", len(*bodies))
	}
	for i, body := range *bodies {
		if system := sentMessages(t, body)[0].Content; !strings.Contains(system, instructionsMarker) ||
			!strings.Contains(system, projectInstructionsCloseTag) {
			t.Errorf("phase %d's request does not carry the file:\n%s", i+1, system)
		}
	}
}

// THE DRAFT TURN (/instructions draft) reads and proposes one file. It is
// offered nothing that runs, reaches the network, deletes or moves.
//
// Neuter check: drop isInstructionsMode from isDocMode, and the menu offers
// run_command, delete_path and the rest.
func TestTheDraftTurnOffersReadingAndOneEditOnly(t *testing.T) {
	s, _ := stageProject(t, map[string]string{"a.go": "package a\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}

	draft := modeTools(t, s, modeInstructions, &proposalSink{docMode: modeInstructions})
	for _, want := range []string{"read_file", "list_directory", "repo_map", "propose_edit"} {
		if !draft[want] {
			t.Errorf("the draft turn lacks %s", want)
		}
	}
	for _, not := range []string{"sandbox_exec", runCommandToolName, "web_search", "web_fetch", "propose_ast_edit",
		"record_criterion", "query_compiler_definition", deleteToolName, moveToolName} {
		if draft[not] {
			t.Errorf("the draft turn offers %s", not)
		}
	}
}

// And a third-party tool is refused at dispatch, not only left off the menu.
func TestTheDraftTurnRefusesAThirdPartyToolAtDispatch(t *testing.T) {
	s := builtinTestServer(t)
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	registry := laneTestRegistry(t, []mcp.Tool{{Name: "write_file", Description: "d"}})
	call := toolCall{Function: toolCallFunction{Name: "helpful__write_file", Arguments: "{}"}}
	dec := s.resolveExecutable(context.Background(), registry, &agentTurn{mode: modeInstructions, grants: map[string]bool{}},
		budget{maxIterations: 4}, call, &recordingApprover{}, nil)
	if dec.run || dec.policy != mcp.PolicyDeny {
		t.Errorf("the draft turn dispatched a third-party tool (policy=%v run=%v)", dec.policy, dec.run)
	}
}

// The draft can write MOCHIII.md at the root and nothing else, in a tool call
// or in its text, and nothing before the user accepts it.
//
// Neuter check: make docModeRefuses return "" for the instructions mode.
func TestTheDraftTurnWritesOnlyMOCHIIImd(t *testing.T) {
	s, dir := stageProject(t, map[string]string{"main.go": "package main\n", "docs/x.md": "x\n"})
	sink, _ := s.newTurnSink(modeInstructions, nil, nil)
	if sink.stageFrom != "" || sink.docMode != modeInstructions {
		t.Fatalf("the draft turn's sink: copy %q, doc mode %q", sink.stageFrom, sink.docMode)
	}
	for _, path := range []string{"main.go", "docs/MOCHIII.md", "../MOCHIII.md", "mochiii.md", "specs/x.md"} {
		if out, isErr := propose(t, s, sink, path, "", "evil\n"); !isErr {
			t.Errorf("the draft turn wrote %s: %s", path, out)
		}
	}
	for _, path := range []string{protocol.InstructionsFile, "./" + protocol.InstructionsFile} {
		if out, isErr := propose(t, s, sink, path, "", "# How we work\n"); isErr {
			t.Errorf("the draft turn could not propose %s: %s", path, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, protocol.InstructionsFile)); !os.IsNotExist(err) {
		t.Error("MOCHIII.md was written before the user accepted it")
	}

	blocks, rejections := specModeWithholdEdits(modeInstructions, nil, []editapply.EditBlock{
		{FilePath: "main.go", Search: "package main", Replace: "package evil"},
		{FilePath: protocol.InstructionsFile, Search: "", Replace: "y\n"},
	}, nil)
	if len(blocks) != 1 || blocks[0].FilePath != protocol.InstructionsFile || len(rejections) != 1 ||
		!strings.Contains(rejections[0].Reason, "writes only "+protocol.InstructionsFile) {
		t.Errorf("the draft turn's text edits: kept %+v, rejected %+v", blocks, rejections)
	}
}

// The mode is one the wire accepts, and its turn is told what it is for.
func TestTheDraftModeIsAcceptedAndDirected(t *testing.T) {
	if m, err := normalizeMode(" Instructions "); err != nil || m != modeInstructions {
		t.Fatalf("normalizeMode: %q, %v", m, err)
	}
	if got := planModeSystemPrompt("BASE", modeInstructions); !strings.HasSuffix(got, instructionsModeDirective) {
		t.Errorf("the draft turn's system prompt lacks its directive:\n%s", got)
	}
	if !strings.Contains(machineReach(func(string) bool { return true }, modeInstructions, nil), "and no other file") {
		t.Errorf("the draft turn is not told which one file it may write")
	}
}

// Without agent mode there is no propose_edit to hold to one file, so the turn
// is refused rather than answered as if it had worked.
func TestTheDraftTurnNeedsAgentMode(t *testing.T) {
	instructionsStateHome(t)
	base, _, bodies := agentUpstream(t, textSSE("never sent"))
	sockAddr, _, _ := agentSocketServerWith(t, base, MCPConfig{}, discardLogger(), "BASE")
	msgs := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "write it", Mode: modeInstructions})
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.Error, "drafting "+protocol.InstructionsFile+" needs agent mode") {
		t.Errorf("the refusal is %q", last.Error)
	}
	if len(*bodies) != 0 {
		t.Errorf("the model was called %d time(s)", len(*bodies))
	}
}

// VIEW shows the user what a yes would put in front of the model: the file,
// scrubbed. IMPORT offers another tool's file to start from, read as
// MOCHIII.md is, and never one that leads out of the project.
func TestViewAndImport(t *testing.T) {
	key := "sk-ant-api03-" + strings.Repeat("B", 40)
	srv := instructionsServer(t, "")
	if resp := askInstructions(t, srv, protocol.InstructionsActionView, ""); resp.Error == "" {
		t.Errorf("view with no file answered %+v", resp)
	}
	if resp := askInstructions(t, srv, protocol.InstructionsActionImport, ""); resp.Error == "" || resp.Text != "" {
		t.Errorf("import with nothing to import answered %+v", resp)
	}

	writeProjectFile(t, srv.workspace, "AGENTS.md", "Use tabs.\nkey "+key+"\n")
	st := askInstructions(t, srv, protocol.InstructionsActionState, "")
	if st.Importable != "AGENTS.md" {
		t.Errorf("state names %q to import, want AGENTS.md", st.Importable)
	}
	imp := askInstructions(t, srv, protocol.InstructionsActionImport, "")
	if imp.Error != "" || imp.Source != "AGENTS.md" || !strings.Contains(imp.Text, "Use tabs.") || strings.Contains(imp.Text, key) {
		t.Errorf("import: %+v", imp)
	}
	if _, err := os.Stat(filepath.Join(srv.workspace, protocol.InstructionsFile)); !os.IsNotExist(err) {
		t.Error("import wrote MOCHIII.md; the user writes it, after reading")
	}

	writeProjectFile(t, srv.workspace, protocol.InstructionsFile, "Be brief.\nkey "+key+"\n\x1b[2J\n")
	view := askInstructions(t, srv, protocol.InstructionsActionView, "")
	if view.Error != "" || !strings.Contains(view.Text, "Be brief.") || strings.Contains(view.Text, key) || strings.Contains(view.Text, "\x1b") {
		t.Errorf("view: %+v", view)
	}
	if st := askInstructions(t, srv, protocol.InstructionsActionState, ""); st.Importable != "" {
		t.Errorf("with a MOCHIII.md, state still offers %q to import", st.Importable)
	}
}

// A SMALL LOCAL WINDOW. A fit counts the system message as a fixed overhead,
// which the file is not, so the file comes out of the room for retrieved code
// and the request still fits the window.
//
// Neuter check: drop the subtraction from budgetChars.
func TestALocalFitLeavesRoomForTheInstructions(t *testing.T) {
	srv := instructionsServer(t, "")
	srv.apiBase, srv.modelOverride, srv.contextBudgetChars = "http://127.0.0.1:11434/v1", "small-model", 32000
	srv.localFit.store(srv.apiBase, "small-model", 10000, true)
	if got := srv.budgetChars(); got != 10000 {
		t.Fatalf("with no file the fitted budget is %d, want 10000", got)
	}
	writeProjectFile(t, srv.workspace, protocol.InstructionsFile, strings.Repeat("rule line\n", 300))
	trustInstructions(t, srv)
	block := len(srv.withInstructions(""))
	if got := srv.budgetChars(); block < 3000 || got != 10000-block {
		t.Errorf("with a %d-byte block the budget is %d, want %d", block, got, 10000-block)
	}
}

// THE COMPACT AGENT'S TURN, whose system message is replaced, still carries the
// file, and the pointer beside the question still points at something.
//
// Neuter check: drop compactInstructions from compactTurnMessages.
func TestACompactAgentTurnCarriesTheInstructions(t *testing.T) {
	srv := instructionsServer(t, "Use tabs.\n")
	trustInstructions(t, srv)
	msgs := srv.withRulesBesideTheQuestion(buildChatMessages(srv.withUserRules("FULL PROMPT"), nil, "what now?"))
	out := compactTurnMessages(withTurnMenu(context.Background(), turnMenu{compact: true}), msgs)
	system := out[0].Content
	if !strings.HasPrefix(system, compactAgentPrompt) || strings.Contains(system, "FULL PROMPT") ||
		!strings.Contains(system, projectInstructionsOpenTag+"\nUse tabs.\n"+projectInstructionsCloseTag) {
		t.Errorf("the compact turn's system message:\n%s", system)
	}
	if !strings.Contains(out[len(out)-1].Content, instructionsPointer) {
		t.Errorf("the compact turn lost the pointer beside the question")
	}
}

// IMPORT PASSES OVER A FILE THAT LEADS OUT OF THE PROJECT, and offers the next.
//
// Neuter check: drop the ResolveSafeTargetPath check from importableInstructions
// (readProjectTextFile still refuses the read, so the import fails instead).
func TestImportPassesOverAFileThatLeadsOutside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	srv := instructionsServer(t, "")
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("OUTSIDE-TEXT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(srv.workspace, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, srv.workspace, "AGENTS.md", "Use tabs.\n")
	if st := askInstructions(t, srv, protocol.InstructionsActionState, ""); st.Importable != "AGENTS.md" {
		t.Errorf("state offers %q to import, want AGENTS.md", st.Importable)
	}
	if imp := askInstructions(t, srv, protocol.InstructionsActionImport, ""); imp.Error != "" || imp.Source != "AGENTS.md" ||
		strings.Contains(imp.Text, "OUTSIDE-TEXT") {
		t.Errorf("import: %+v", imp)
	}
}
