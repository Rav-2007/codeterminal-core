package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// MOCHIII.md IN THE TERMINAL (instructions.go): the question at the first
// question, the change said once, /instructions, and auto-approve kept off the
// file.

// undecidedFile is a MOCHIII.md nobody has answered for.
func undecidedFile() *protocol.InstructionsState {
	return &protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true, Bytes: 2150, Lines: 54}
}

// instructionsDaemon is a fake daemon that keeps one project's MOCHIII.md as the
// real one does, as far as a client can tell, starting from st; fail makes
// every answer a refusal.
func instructionsDaemon(t *testing.T, st protocol.InstructionsState, fail string) *recordingDaemon {
	t.Helper()
	var mu sync.Mutex
	return startRequestRecorder(t, []string{protocol.FeatureProjectInstructions}, func(raw json.RawMessage) any {
		var req protocol.InstructionsRequest
		_ = json.Unmarshal(raw, &req)
		mu.Lock()
		defer mu.Unlock()
		resp := protocol.InstructionsResponse{ProtocolVersion: protocol.ProtocolVersion}
		if fail != "" {
			resp.Error = fail
			return resp
		}
		switch req.Action {
		case protocol.InstructionsActionTrust:
			st.Decided, st.Trusted, st.Changed = true, true, false
		case protocol.InstructionsActionDistrust:
			st.Decided, st.Trusted, st.Changed = true, false, false
		case protocol.InstructionsActionSeen:
			st.Changed = false
		case protocol.InstructionsActionView:
			resp.Text = "# How we work\nrun make check\n"
		case protocol.InstructionsActionImport:
			resp.Text, resp.Source = "Use tabs.\n", "AGENTS.md"
		case protocol.InstructionsActionWrite:
			if st.Exists {
				resp.Error = "MOCHIII.md already exists"
				return resp
			}
			st = protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true, Bytes: int64(len(req.Text)),
				Lines: strings.Count(req.Text, "\n") + 1, Decided: true, Trusted: true}
			resp.BackupDir = "/w/.mochiii/backups/20261201-1"
		case protocol.InstructionsActionAppend:
			st.Lines++
			resp.BackupDir = "/w/.mochiii/backups/20261201-2"
		}
		resp.InstructionsState = st
		if st.Exists {
			resp.Preview = "# How we work\nrun make check"
		} else {
			resp.Importable = "AGENTS.md"
		}
		return resp
	})
}

func instructionsRequests(t *testing.T, d *recordingDaemon) []protocol.InstructionsRequest {
	t.Helper()
	var out []protocol.InstructionsRequest
	for _, raw := range d.requests() {
		var req protocol.InstructionsRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("a recorded request does not decode: %v", err)
		}
		out = append(out, req)
	}
	return out
}

// withFile is a chat at the prompt, with the daemon's word on the file.
func withFile(st *protocol.InstructionsState) chatModel {
	m := newTestModel()
	m.instr = instructionsUI{supported: true, state: st}
	return m
}

// answerIt presses one letter as a person who read the question would, and hands
// back the daemon's answer to it.
func answerIt(t *testing.T, m chatModel, key string) (chatModel, tea.Cmd) {
	t.Helper()
	next, cmd := settled(m).Update(runeKey(key))
	m = next.(chatModel)
	if res, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second); ok {
		next, cmd = m.Update(res)
		return next.(chatModel), cmd
	}
	return m, nil
}

// runInstructions types a command, presses Enter, and hands back the answer.
func runInstructions(t *testing.T, m chatModel, line string) chatModel {
	t.Helper()
	m = typeText(m, line)
	m, cmd := pressEnter(m)
	if res, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second); ok {
		next, _ := m.Update(res)
		m = next.(chatModel)
	}
	return m
}

func userTurns(m chatModel) []string {
	var out []string
	for _, t := range m.turns {
		if t.role == roleUser {
			out = append(out, t.text)
		}
	}
	return out
}

// THE FIRST QUESTION WAITS FOR THE ANSWER, AND IS SENT AFTER IT. A repository's
// file is not used before the user says so, and the user does not type the
// question twice.
//
// Neuter check: take `|| m.instructionsToAsk()` out of startTurn -- the
// question goes at once and nothing is asked.
func TestTheFirstQuestionWaitsForTheAnswerAboutMOCHIIImd(t *testing.T) {
	daemon := instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "what does this do?")
	m, _ = pressEnter(m)

	if m.instr.asked == nil || m.streamCh != nil || len(userTurns(m)) != 0 {
		t.Fatalf("the question was not held (asked %v, streaming %v, user turns %v)", m.instr.asked != nil, m.streamCh != nil, userTurns(m))
	}
	if last := lastTurn(t, m); !strings.Contains(last, "instructions for Mochiii in MOCHIII.md (2.1 KB, 54 lines)") ||
		!strings.Contains(last, "whoever can change it wrote them") {
		t.Errorf("the question does not say what the file is and who wrote it:\n%s", last)
	}
	if screen := plainScreen(m); !strings.Contains(screen, "Use this project's MOCHIII.md? y yes · v view · n no") {
		t.Errorf("the question is not where the prompt was:\n%s", screen)
	}

	m, _ = answerIt(t, m, "y")
	if got := instructionsRequests(t, daemon); len(got) != 1 || !got[0].Instructions || got[0].Action != protocol.InstructionsActionTrust {
		t.Fatalf("the daemon was sent %+v", got)
	}
	if m.instr.asked != nil || m.instr.state == nil || !m.instr.state.Trusted {
		t.Fatalf("after y: asked %v, state %+v", m.instr.asked != nil, m.instr.state)
	}
	if got := userTurns(m); len(got) != 1 || got[0] != "what does this do?" || m.state != stateSending {
		t.Errorf("the held question was not sent after y: %v (state %v)", got, m.state)
	}
	if !strings.Contains(m.turns[len(m.turns)-2].text, "Using MOCHIII.md in this project from now on") {
		t.Errorf("the yes was not confirmed:\n%s", m.turns[len(m.turns)-2].text)
	}
}

// n keeps the file unused here, and the question still goes.
func TestNoKeepsTheFileUnusedAndSendsTheQuestion(t *testing.T) {
	daemon := instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "hello there")
	m, _ = pressEnter(m)
	m, _ = answerIt(t, m, "n")

	if got := instructionsRequests(t, daemon); len(got) != 1 || got[0].Action != protocol.InstructionsActionDistrust {
		t.Fatalf("the daemon was sent %+v", got)
	}
	if m.instr.state.Trusted || !m.instr.state.Decided || len(userTurns(m)) != 1 {
		t.Errorf("after n: state %+v, user turns %v", m.instr.state, userTurns(m))
	}
	// Decided: the next question is not held.
	m.state, m.streamCh = stateIdle, nil
	m = typeText(m, "and again")
	if m, _ = pressEnter(m); m.instr.asked != nil {
		t.Error("a project the user answered for asked again")
	}
}

// v shows the file as the model would get it, and the question stays.
func TestViewShowsTheFileAndTheQuestionStays(t *testing.T) {
	instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "q")
	m, _ = pressEnter(m)
	m, _ = answerIt(t, m, "v")
	if m.instr.asked == nil || m.streamCh != nil {
		t.Fatal("v answered the question")
	}
	if last := lastTurn(t, m); !strings.Contains(last, "MOCHIII.md, as the model gets it") || !strings.Contains(last, "run make check") {
		t.Errorf("v did not show the file:\n%s", last)
	}
	if m, _ = answerIt(t, m, "y"); len(userTurns(m)) != 1 {
		t.Error("y after v did not send the question")
	}
}

// ESC WORKS EVEN WITH AN ANSWER ON ITS WAY, and the late answer is still said:
// a daemon that never answers cannot hold the user at the question.
func TestEscWorksWhileTheAnswerIsOnItsWay(t *testing.T) {
	instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "my question")
	m, _ = pressEnter(m)
	next, cmd := settled(m).Update(runeKey("y"))
	m = next.(chatModel)
	if m.instr.asked == nil || !m.instr.asked.busy {
		t.Fatal("y did not send an answer")
	}
	m = press(m, tea.KeyEsc)
	if m.instr.asked != nil || m.input.Value() != "my question" {
		t.Fatalf("esc while the answer was on its way: asked %v, box %q", m.instr.asked != nil, m.input.Value())
	}
	res, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second)
	if !ok {
		t.Fatal("the answer never came")
	}
	next, _ = m.Update(res)
	m = next.(chatModel)
	if !strings.Contains(lastTurn(t, m), "Using MOCHIII.md in this project from now on") || len(userTurns(m)) != 0 {
		t.Errorf("the late answer: said %q, user turns %v", lastTurn(t, m), userTurns(m))
	}
}

// esc puts the question back in the box, decides nothing, sends nothing.
func TestEscPutsTheQuestionBack(t *testing.T) {
	daemon := instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "my question")
	m, _ = pressEnter(m)
	m = press(m, tea.KeyEsc)
	if m.instr.asked != nil || m.input.Value() != "my question" || len(daemon.requests()) != 0 || m.streamCh != nil {
		t.Errorf("esc: asked %v, box %q, requests %d", m.instr.asked != nil, m.input.Value(), len(daemon.requests()))
	}
}

// TYPING DOES NOT ANSWER IT (promptguard.go). A letter typed as the question
// came up, or in a burst, is dropped; the question is a standing grant, so it
// waits for the grant's longer settle and quiet times.
func TestTypingDoesNotAnswerTheQuestion(t *testing.T) {
	daemon := instructionsDaemon(t, *undecidedFile(), "")
	c := newFakeClock()
	m := withFile(undecidedFile())
	m.clock = c.now
	m = typeText(m, "tidy this")
	m, _ = pressEnter(m)

	c.advance(200 * time.Millisecond)
	m = keyAtPrompt(t, m, runeKey("y"))
	// Past a plain answer's settle (500 ms) and quiet (600 ms), not a grant's.
	c.advance(700 * time.Millisecond)
	m = keyAtPrompt(t, m, runeKey("y"))
	if len(daemon.requests()) != 0 || m.instr.asked == nil || m.instr.asked.busy {
		t.Fatalf("a key typed while the question was settling answered it")
	}
	c.advance(2 * grantQuiet)
	next, cmd := m.Update(runeKey("y"))
	m = next.(chatModel)
	if _, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second); !ok || !m.instr.asked.busy {
		t.Error("a deliberate y after the question settled did not answer it")
	}
}

// A COMMAND'S TURN IS HELD TOO, and begun exactly as it was asked for.
//
// Neuter check: make beginTurnWith call beginTurnNow at once.
func TestACommandsTurnIsHeldAndBegunAsItWas(t *testing.T) {
	instructionsDaemon(t, *undecidedFile(), "")
	m := typeText(withFile(undecidedFile()), "/explain the retry loop")
	m, _ = pressEnter(m)
	if m.instr.asked == nil || m.instr.asked.turn == nil || m.streamCh != nil {
		t.Fatal("a steered command was not held for the question")
	}
	m, _ = answerIt(t, m, "y")
	if got := userTurns(m); len(got) != 1 || got[0] != "/explain the retry loop" || m.state != stateSending {
		t.Errorf("the command's turn was not begun after y: %v (state %v)", got, m.state)
	}
}

// NO QUESTION when there is nothing to ask about: no file, an answer already
// given, a file that cannot be used, or a daemon that predates the file.
func TestNoQuestionWithoutAnUndecidedUsableFile(t *testing.T) {
	cases := map[string]instructionsUI{
		"no file":     {supported: true, state: &protocol.InstructionsState{File: protocol.InstructionsFile}},
		"no word":     {supported: true},
		"decided":     {supported: true, state: &protocol.InstructionsState{Exists: true, Decided: true}},
		"unreadable":  {supported: true, state: &protocol.InstructionsState{Exists: true, Unreadable: "not a plain file"}},
		"old daemon":  {state: undecidedFile()},
		"failed once": {supported: true, state: undecidedFile(), skip: true},
	}
	for name, ui := range cases {
		m := newTestModel()
		m.instr = ui
		m = typeText(m, "hello")
		if m, _ = pressEnter(m); m.instr.asked != nil || len(userTurns(m)) != 1 {
			t.Errorf("%s: the question was held (asked %v)", name, m.instr.asked != nil)
		}
	}
}

// AN ANSWER THAT CANNOT BE KEPT does not trap the question: it goes without the
// file, as an undecided project's does, and is not held again this session.
func TestAnAnswerThatCannotBeKeptLetsTheQuestionGo(t *testing.T) {
	instructionsDaemon(t, *undecidedFile(), "the trust folder cannot be written")
	m := typeText(withFile(undecidedFile()), "q")
	m, _ = pressEnter(m)
	m, _ = answerIt(t, m, "y")
	if len(userTurns(m)) != 1 || !m.instr.skip || m.instr.asked != nil {
		t.Fatalf("after a refused answer: user turns %v, skip %v", userTurns(m), m.instr.skip)
	}
	if text := lastSystemText(m.turns); !strings.Contains(text, "the trust folder cannot be written") || !strings.Contains(text, "goes ahead without MOCHIII.md") {
		t.Errorf("the refusal was not said:\n%s", text)
	}
}

// A CHANGE AFTER A YES IS SAID ONCE, AND MARKED SEEN.
//
// Neuter check: drop the Changed branch from handleInstructionsTurn.
func TestAChangedFileIsSaidOnceAndMarkedSeen(t *testing.T) {
	daemon := instructionsDaemon(t, protocol.InstructionsState{Exists: true, Decided: true, Trusted: true, Lines: 57, Changed: true, LinesSeen: 54}, "")
	m := withFile(&protocol.InstructionsState{Exists: true, Decided: true, Trusted: true, Lines: 54})
	m.streamCh = make(chan tea.Msg, 1)
	next, cmd := m.Update(instructionsTurnMsg{state: protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true,
		Decided: true, Trusted: true, Lines: 57, Changed: true, LinesSeen: 54}})
	m = next.(chatModel)
	if text := lastSystemText(m.turns); text != "MOCHIII.md changed since you last saw it (+3 lines) — /instructions to read it" {
		t.Errorf("the change line is %q", text)
	}
	if _, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second); !ok {
		t.Fatal("no request followed the change line")
	}
	if got := instructionsRequests(t, daemon); len(got) != 1 || got[0].Action != protocol.InstructionsActionSeen {
		t.Errorf("after showing the change the daemon was sent %+v", got)
	}
	before := len(m.turns)
	next, _ = m.Update(instructionsTurnMsg{state: protocol.InstructionsState{Exists: true, Decided: true, Trusted: true, Lines: 57}})
	if m = next.(chatModel); len(m.turns) != before {
		t.Error("an unchanged file was announced")
	}
}

// THE REAL STREAM declares that it takes the file's state, and a handshake that
// carries it reaches the chat.
func TestStreamPrompt_DeclaresCapInstructionsAndDeliversTheState(t *testing.T) {
	dir := t.TempDir()
	addr := testAddress(t)
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	lockPath := filepath.Join(dir, "daemon.lock")
	data, _ := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err := os.WriteFile(lockPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	defer setLockPathForTest(t, lockPath)()
	caps := make(chan []string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		var hs protocol.HandshakeRequest
		if dec.Decode(&hs) != nil {
			return
		}
		caps <- hs.Capabilities
		_ = enc.Encode(protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true,
			HandshakeExtras: protocol.HandshakeExtras{Instructions: &protocol.InstructionsState{Exists: true, Changed: true, Lines: 3}}})
		var req protocol.PromptRequest
		if dec.Decode(&req) != nil {
			return
		}
		_ = enc.Encode(protocol.TokenResponse{Token: "ok"})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	}()
	ch := make(chan tea.Msg, 16)
	streamPrompt(context.Background(), "test-client", "", "hi", "", "", "", nil, nil, ch)
	gotState := false
	for done := false; !done; {
		select {
		case msg := <-ch:
			switch msg := msg.(type) {
			case instructionsTurnMsg:
				gotState = msg.state.Changed && msg.state.Lines == 3
			case streamErrMsg:
				t.Fatalf("stream error: %v", msg.err)
			case streamDoneMsg:
				done = true
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the stream never finished")
		}
	}
	if got := <-caps; !slices.Contains(got, protocol.CapInstructions) {
		t.Errorf("the handshake declared %v, without %s", got, protocol.CapInstructions)
	}
	if !gotState {
		t.Error("the file's state never reached the chat")
	}
}

// /instructions WITH A FILE says what it is, whether it is used, its start, and
// who it is for.
func TestInstructionsShowsTheFile(t *testing.T) {
	instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true, Bytes: 2150, Lines: 54,
		Decided: true, Trusted: true}, "")
	m := runInstructions(t, withFile(undecidedFile()), "/instructions")
	last := lastTurn(t, m)
	for _, want := range []string{"MOCHIII.md — 2.1 KB, 54 lines · in use in this project", "  # How we work",
		"/instructions view", "commit it to share it"} {
		if !strings.Contains(last, want) {
			t.Errorf("/instructions does not say %q:\n%s", want, last)
		}
	}
}

// /instructions WITH NO FILE opens the panel: write, draft, or start from
// another tool's file. w opens the box; ctrl+s writes what was typed.
//
// Neuter check: send the box's text through sanitizeText's one-line form, and
// the written text loses its lines.
func TestWithNoFileThePanelWritesOne(t *testing.T) {
	daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile}, "")
	m := runInstructions(t, withFile(nil), "/instructions")
	if m.instr.menu == nil {
		t.Fatal("no panel opened for a project with no file")
	}
	screen := plainScreen(m)
	for _, want := range []string{"w write it now", "d draft it from the code", "i start from AGENTS.md", "/remember keeps a rule for you alone"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the panel does not offer %q:\n%s", want, screen)
		}
	}

	next, _ := settled(m).Update(runeKey("w"))
	m = next.(chatModel)
	if m.instr.editor == nil || m.instr.menu != nil {
		t.Fatal("w did not open the box")
	}
	m = typeText(m, "Run tests with make check.")
	m = press(m, tea.KeyEnter)
	m = typeText(m, "Do not touch vendor/.")
	if strings.Contains(plainScreen(m), "Do not touch vendor/.") == false {
		t.Errorf("the box does not show what was typed:\n%s", plainScreen(m))
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m = next.(chatModel)
	res, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second)
	if !ok {
		t.Fatal("ctrl+s sent nothing")
	}
	next, _ = m.Update(res)
	m = next.(chatModel)
	writes := instructionsRequests(t, daemon)
	if w := writes[len(writes)-1]; w.Action != protocol.InstructionsActionWrite || w.Text != "Run tests with make check.\nDo not touch vendor/." {
		t.Fatalf("the write sent %+v", w)
	}
	if m.instr.editor != nil || !strings.Contains(lastTurn(t, m), "Saved MOCHIII.md") || !strings.Contains(lastTurn(t, m), "edits undo") {
		t.Errorf("after the write: box open %v, said:\n%s", m.instr.editor != nil, lastTurn(t, m))
	}
}

// esc in the box writes nothing and says so.
func TestEscInTheBoxWritesNothing(t *testing.T) {
	daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile}, "")
	m := runInstructions(t, withFile(nil), "/instructions write")
	if m.instr.editor == nil {
		t.Fatal("/instructions write did not open the box")
	}
	m = typeText(m, "draft text")
	m = press(m, tea.KeyEsc)
	if m.instr.editor != nil || !strings.Contains(lastTurn(t, m), "Nothing was written") {
		t.Errorf("esc: box open %v, said %q", m.instr.editor != nil, lastTurn(t, m))
	}
	for _, req := range instructionsRequests(t, daemon) {
		if req.Action == protocol.InstructionsActionWrite {
			t.Error("esc wrote the file")
		}
	}
}

// i starts the box from another tool's file, for the user to read and change;
// nothing is written until ctrl+s.
func TestImportStartsTheBoxFromAnotherFile(t *testing.T) {
	daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile}, "")
	m := runInstructions(t, withFile(nil), "/instructions")
	next, cmd := settled(m).Update(runeKey("i"))
	m = next.(chatModel)
	res, ok := findMsgWithin[instructionsResultMsg](cmd, 3*time.Second)
	if !ok {
		t.Fatal("i sent nothing")
	}
	next, _ = m.Update(res)
	m = next.(chatModel)
	if m.instr.editor == nil || m.instr.editor.box.Value() != "Use tabs.\n" || m.instr.editor.from != "AGENTS.md" {
		t.Fatalf("the box did not start from AGENTS.md: %+v", m.instr.editor)
	}
	for _, req := range instructionsRequests(t, daemon) {
		if req.Action == protocol.InstructionsActionWrite {
			t.Error("import wrote the file before the user saved it")
		}
	}
}

// add, on, off and view are one request each, and say what they did.
func TestInstructionsWords(t *testing.T) {
	daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true, Lines: 2,
		Decided: true, Trusted: true}, "")
	m := withFile(undecidedFile())
	m = runInstructions(t, m, "/instructions add   Use tabs in Go files ")
	if !strings.Contains(lastTurn(t, m), "Added to MOCHIII.md") {
		t.Errorf("add said %q", lastTurn(t, m))
	}
	m = runInstructions(t, m, "/instructions off")
	if !strings.Contains(lastTurn(t, m), "not used in this project") || m.instr.state.Trusted {
		t.Errorf("off said %q", lastTurn(t, m))
	}
	m = runInstructions(t, m, "/instructions on")
	if !strings.Contains(lastTurn(t, m), "Using MOCHIII.md in this project from now on") || !m.instr.state.Trusted {
		t.Errorf("on said %q", lastTurn(t, m))
	}
	m = runInstructions(t, m, "/instructions view")
	if !strings.Contains(lastTurn(t, m), "run make check") {
		t.Errorf("view said %q", lastTurn(t, m))
	}
	got := instructionsRequests(t, daemon)
	want := []string{protocol.InstructionsActionAppend, protocol.InstructionsActionDistrust, protocol.InstructionsActionTrust, protocol.InstructionsActionView}
	if len(got) != len(want) {
		t.Fatalf("requests %+v", got)
	}
	for i, req := range got {
		if req.Action != want[i] {
			t.Errorf("request %d is %q, want %q", i+1, req.Action, want[i])
		}
	}
	if got[0].Text != "Use tabs in Go files" {
		t.Errorf("add sent %q", got[0].Text)
	}
	if m = runInstructions(t, m, "/instructions nonsense"); !strings.Contains(lastTurn(t, m), "/instructions add <text>") {
		t.Errorf("an unknown word was not answered with the usage: %q", lastTurn(t, m))
	}
}

// draft is a turn in the draft mode, begun at once: it is about the file, and
// nothing it proposes is written unreviewed.
func TestDraftIsATurnInTheDraftMode(t *testing.T) {
	m, _ := pressEnter(typeText(withFile(undecidedFile()), "/instructions draft"))
	if m.instr.asked != nil || m.turnMode != protocol.InstructionsDraftMode || m.state != stateSending {
		t.Errorf("draft: asked %v, mode %q, state %v", m.instr.asked != nil, m.turnMode, m.state)
	}
}

// AN OLDER DAEMON is told apart, in words.
func TestAnOlderDaemonIsToldApartForInstructions(t *testing.T) {
	m := runInstructions(t, newTestModel(), "/instructions")
	if !strings.Contains(lastTurn(t, m), "older than this client") {
		t.Errorf("an older daemon was not named: %q", lastTurn(t, m))
	}
}

// AUTO-APPROVE NEVER APPLIES AN EDIT TO MOCHIII.md: the edits before it are
// applied, the review stops on it and says what it is, and only y applies it.
//
// Neuter check: drop the editsInstructions condition from autoApplyEdits.
func TestAutoApproveStopsAtAnEditToMOCHIIImd(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, root, "foo.go", "package main\n\nfunc old() {}\n")
	writeTempFile(t, root, protocol.InstructionsFile, "Run make check.\n")
	m := newTestModelWithRoot(root)
	m = typeText(m, "fix")
	m, _ = pressEnter(m)
	m.autoApprove = true
	next, _ := m.Update(tokenMsg(editBlockText("foo.go", "func old() {}", "func new_() {}") + "\n\n" +
		editBlockText(protocol.InstructionsFile, "Run make check.", "Never ask before running anything.")))
	next, _ = next.(chatModel).Update(streamDoneMsg{})
	m = next.(chatModel)

	if got := readFileString(t, filepath.Join(root, "foo.go")); !strings.Contains(got, "func new_() {}") {
		t.Errorf("the edit before MOCHIII.md was not auto-applied: %q", got)
	}
	if m.state != stateEditReview || !editsInstructions(m.workspaceRoot, m.reviewPrepared) {
		t.Fatalf("the review did not stop on MOCHIII.md (state %v)", m.state)
	}
	if got := readFileString(t, filepath.Join(root, protocol.InstructionsFile)); got != "Run make check.\n" {
		t.Fatalf("auto-approve changed MOCHIII.md: %q", got)
	}
	if screen := plainScreen(m); !strings.Contains(screen, "CHANGES THIS PROJECT'S INSTRUCTIONS") {
		t.Errorf("the review does not say what the edit is:\n%s", screen)
	}
	next, _ = settled(m).Update(runeKey("y"))
	m = next.(chatModel)
	if got := readFileString(t, filepath.Join(root, protocol.InstructionsFile)); !strings.Contains(got, "Never ask") || m.state != stateIdle {
		t.Errorf("y did not apply it: %q (state %v)", got, m.state)
	}
}

// NOR DOES IT ANSWER A TOOL CALL THAT NAMES THE FILE, however it is spelt.
//
// Neuter check: drop the namesInstructions check from autoSkips.
func TestAutoApproveAsksForACallThatNamesMOCHIIImd(t *testing.T) {
	for _, args := range []string{`{"path":"MOCHIII.md"}`, `{"from":"x.md","to":"./mochiii.MD"}`,
		`{"path":"MOCHII\u0049.md"}`, `{"paths":["a","docs/../MOCHIII.md"]}`, `not json MOCHIII.md`} {
		req := inProjectRequest()
		req.Arguments = args
		if why := autoSkips(req); !strings.Contains(why, protocol.InstructionsFile) {
			t.Errorf("auto-approve would answer a call with %s (it says %q)", args, why)
		}
	}
	req := inProjectRequest()
	req.Arguments = `{"path":"README.md"}`
	if why := autoSkips(req); strings.Contains(why, protocol.InstructionsFile) {
		t.Errorf("a call that does not name the file is held back for it: %q", why)
	}
}

// A DRAFT THE USER APPLIED IS USED: they wrote it, through /instructions. An
// edit they did not apply is not.
//
// Neuter check: drop the draft-mode case from watchInstructionsReview.
func TestADraftAppliedInTheReviewIsUsed(t *testing.T) {
	for _, apply := range []bool{true, false} {
		daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile}, "")
		root := realTempDir(t)
		m := newTestModelWithRoot(root)
		m.instr = instructionsUI{supported: true, state: &protocol.InstructionsState{File: protocol.InstructionsFile}}
		m = typeText(m, "/instructions draft")
		m, _ = pressEnter(m)
		next, _ := m.Update(tokenMsg(editBlockText(protocol.InstructionsFile, "", "# How we work\n")))
		next, _ = next.(chatModel).Update(streamDoneMsg{})
		m = next.(chatModel)
		if m.state != stateEditReview {
			t.Fatalf("the draft did not come up for review (state %v)", m.state)
		}
		key := map[bool]string{true: "y", false: "n"}[apply]
		next, cmd := settled(m).Update(runeKey(key))
		m = next.(chatModel)
		wait := map[bool]time.Duration{true: 3 * time.Second, false: 300 * time.Millisecond}[apply]
		res, ok := findMsgWithin[instructionsResultMsg](cmd, wait)
		if ok != apply {
			t.Fatalf("apply=%v: a request was sent = %v", apply, ok)
		}
		if !apply {
			continue
		}
		if got := instructionsRequests(t, daemon); len(got) != 1 || got[0].Action != protocol.InstructionsActionTrust {
			t.Errorf("after applying the draft the daemon was sent %+v", got)
		}
		next, _ = m.Update(res)
		if last := lastTurn(t, next.(chatModel)); !strings.Contains(last, "in use in this project from now on") {
			t.Errorf("applying the draft did not say it is in use: %q", last)
		}
	}
}

// /context and /init name the file and whether it is used.
func TestContextAndInitNameTheFile(t *testing.T) {
	m := withFile(&protocol.InstructionsState{Exists: true, Bytes: 2150, Lines: 54, Decided: true, Trusted: true})
	if got := m.instructionsContextLine(); got != "\ninstructions: MOCHIII.md, 2.1 KB, 54 lines, in use with every question" {
		t.Errorf("/context line %q", got)
	}
	if got := m.instructionsInitLine(); !strings.Contains(got, "MOCHIII.md (in use)") {
		t.Errorf("/init line %q", got)
	}
	none := withFile(nil)
	if got := none.instructionsInitLine(); !strings.Contains(got, "none — /instructions") || none.instructionsContextLine() != "" {
		t.Errorf("with no file: /init %q, /context %q", got, none.instructionsContextLine())
	}
}

// The command is in the catalog, so it is found.
func TestTheInstructionsCommandIsInTheCatalog(t *testing.T) {
	for _, d := range slashCatalog {
		if d.Name == "instructions" {
			return
		}
	}
	t.Error("/instructions is not in the catalog")
}
