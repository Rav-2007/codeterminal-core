package tui

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// @FILE MENTIONS (mention.go). Each test names the guard it pins; the removal
// check takes the guard out and expects that test to fail.

// THE NAMES A QUESTION MENTIONS, as the daemon is sent them.
//
// Neuter check: drop the word-start delimiter from mentionPattern.
func TestParseMentions(t *testing.T) {
	cases := []struct {
		text string
		want []string // path:lines
	}{
		{"why does @app/retry.go:40-90 give up", []string{"app/retry.go:40-90"}},
		{"@main.go", []string{"main.go:"}},
		{"see @app/main.go.", []string{"app/main.go:"}},
		{"mail me@example.com", nil},
		{`open @"my dir/x.go" now`, []string{"my dir/x.go:"}},
		{"(@a.go) and [@b.go:3]", []string{"a.go:", "b.go:3"}},
		{"@a.go and @a.go again, @a.go:2", []string{"a.go:", "a.go:2"}},
		{"what is in @app/ and @.", []string{"app/:", ".:"}},
		{"https://x.com/@user/status", nil},
	}
	for _, c := range cases {
		var got []string
		for _, a := range parseMentions(c.text) {
			if a.Kind != protocol.AttachedKindFile || a.Output != "" || a.Command != "" {
				t.Errorf("%q: a mention went as %+v", c.text, a)
			}
			got = append(got, a.Path+":"+a.Lines)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("parseMentions(%q) = %v, want %v", c.text, got, c.want)
		}
	}
	var many strings.Builder
	for i := 0; i < 40; i++ {
		many.WriteString(" @f" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".go")
	}
	if n := len(parseMentions(many.String())); n != maxMentionsSent {
		t.Errorf("a question naming 40 files sends %d names, want at most %d", n, maxMentionsSent)
	}
}

// THE @WORD UNDER THE CURSOR, and only at a word's start.
func TestMentionWord(t *testing.T) {
	cases := []struct {
		value  string
		cursor int
		query  string
		ok     bool
	}{
		{"@", 1, "", true},
		{"why @ret", 8, "ret", true},
		{"why @ret now", 8, "ret", true},
		{"why @ret now", 12, "", false},
		{"mail me@x", 9, "", false},
		{"@app/x.go:4", 11, "", false},
		{`@"my dir/x`, 10, "my dir/x", true},
		{`@"my dir/x.go" `, 15, "", false},
		{"a\n@b", 4, "b", true},
		{"@b\nc", 4, "", false},
	}
	for _, c := range cases {
		_, _, q, ok := mentionWord(c.value, c.cursor)
		if ok != c.ok || q != c.query {
			t.Errorf("mentionWord(%q, %d) = %q, %v; want %q, %v", c.value, c.cursor, q, ok, c.query, c.ok)
		}
	}
}

// withList is m with the daemon's answer for the @word being typed.
func withList(t *testing.T, m chatModel, paths ...string) chatModel {
	t.Helper()
	if !m.mention.active {
		t.Fatalf("no @word is being typed in %q", m.input.Value())
	}
	next, _ := m.Update(mentionFilesMsg{seq: m.mention.seq, paths: paths})
	return next.(chatModel)
}

// THE LIST OPENS FOR AN @ AT A WORD'S START, and asks the daemon after a pause.
//
// Neuter check: make followMention return nil before setting active.
func TestTheListOpensForAnAtWordOnly(t *testing.T) {
	m := typeText(newTestModel(), "mail me@x")
	if m.mention.active {
		t.Fatalf("an @ inside a word opened the list")
	}
	m = typeText(m, " and @re")
	if !m.mention.active || m.mention.query != "re" {
		t.Fatalf("the list is not following @re: %+v", m.mention)
	}
	next, cmd := mentionFollow(m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")}))
	m = next.(chatModel)
	if cmd == nil || m.mention.query != "ret" {
		t.Fatalf("typing on in the word did not ask again: %+v", m.mention)
	}
	m = withList(t, m, "app/retry.go", "app/retry_test.go")
	if box, rows := m.renderSlashPopup(); rows == 0 || !strings.Contains(box, "app/retry.go") || !strings.Contains(m.View(), "app/retry_test.go") {
		t.Errorf("the list is not drawn:\n%s", box)
	}
}

// TAB TAKES THE HIGHLIGHTED NAME, the arrows move it, and the word becomes the
// name with a space after it.
//
// Neuter check: make completeMention return m unchanged.
func TestTabTakesTheHighlightedName(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "why does @ret"), "app/retry.go", "app/retry_test.go")
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyTab)
	if got := m.input.Value(); got != "why does @app/retry_test.go " {
		t.Errorf("the prompt reads %q after tab", got)
	}
	if m.mention.active || m.mentionShowing() {
		t.Errorf("the list stayed open after a file was taken: %+v", m.mention)
	}
}

// ENTER TAKES THE NAME, then sends; a name already typed out is sent at once.
func TestEnterTakesTheNameThenSends(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "why does @ret"), "app/retry.go")
	m, _ = pressEnter(m)
	if m.input.Value() != "why does @app/retry.go " || m.turnInFlight() {
		t.Fatalf("enter did not take the name first: %q (in flight %v)", m.input.Value(), m.turnInFlight())
	}

	for _, typed := range []string{"explain @app/retry.go", "explain @app/", "explain @app"} {
		m = withList(t, typeText(newTestModel(), typed), "app/retry.go", "app/", "app/retry_test.go")
		if typed != "explain @app/retry.go" {
			m = withList(t, m, "app/", "app/retry.go")
		}
		m, _ = pressEnter(m)
		if !m.turnInFlight() {
			t.Errorf("enter on %q, typed out, did not send the question; the prompt reads %q", typed, m.input.Value())
		}
	}
}

// A FOLDER is taken with its slash and the list opens inside it.
func TestAFolderOpensTheListInsideIt(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "@ap"), "app/")
	next, cmd := m.mentionKeyFor(tea.KeyTab)
	m = next
	if m.input.Value() != "@app/" || !m.mention.active || m.mention.query != "app/" || cmd == nil {
		t.Errorf("a folder did not open the list inside it: %q %+v", m.input.Value(), m.mention)
	}
}

// A NAME WITH A SPACE is quoted, and reads back as one name.
func TestANameWithASpaceIsQuoted(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "see @my"), "my dir/notes.md")
	m = press(m, tea.KeyTab)
	if got := m.input.Value(); got != `see @"my dir/notes.md" ` {
		t.Fatalf("the prompt reads %q", got)
	}
	if got := parseMentions(m.input.Value()); len(got) != 1 || got[0].Path != "my dir/notes.md" {
		t.Errorf("the quoted name reads back as %+v", got)
	}
}

// ESC CLOSES THE LIST and stops nothing; the next letter opens it again.
//
// Neuter check: drop the KeyEsc case in mentionKey.
func TestEscClosesTheList(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "@ret"), "app/retry.go")
	m = press(m, tea.KeyEsc)
	if m.mentionShowing() {
		t.Fatalf("esc did not close the list")
	}
	if m.input.Value() != "@ret" {
		t.Errorf("esc changed the prompt: %q", m.input.Value())
	}
	m = typeText(m, "r")
	if m.mention.closed {
		t.Errorf("typing on did not open the list again")
	}
}

// AN ANSWER TO AN OLDER WORD IS DROPPED: the list is for what is typed now.
//
// Neuter check: drop the seq comparison in handleMentionFiles.
func TestAStaleListIsDropped(t *testing.T) {
	m := typeText(newTestModel(), "@re")
	old := m.mention.seq
	m = typeText(m, "t")
	next, _ := m.Update(mentionFilesMsg{seq: old, paths: []string{"README.md"}})
	if m = next.(chatModel); len(m.mention.paths) != 0 {
		t.Errorf("a list for an older word was shown: %v", m.mention.paths)
	}
}

// daemonAnsweringFiles is a fake daemon that answers every FilesRequest with
// paths and hands the request to asked.
func daemonAnsweringFiles(t *testing.T, features, paths []string, asked chan<- protocol.FilesRequest) {
	t.Helper()
	addr := testAddress(t)
	lockPath := filepath.Join(t.TempDir(), "daemon.lock")
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	data, _ := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err := os.WriteFile(lockPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setLockPathForTest(t, lockPath))
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
				var hs protocol.HandshakeRequest
				if dec.Decode(&hs) != nil {
					return
				}
				_ = enc.Encode(protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true, Features: features})
				var req protocol.FilesRequest
				if dec.Decode(&req) != nil {
					return
				}
				asked <- req
				_ = enc.Encode(protocol.FilesResponse{Paths: paths})
			}(conn)
		}
	}()
}

// THE LOOKUP is one FilesRequest with what was typed; a daemon that predates
// @files is not asked, and the list then stays shut.
func TestTheLookupAsksTheDaemon(t *testing.T) {
	asked := make(chan protocol.FilesRequest, 2)
	daemonAnsweringFiles(t, []string{protocol.FeatureAttachedFiles}, []string{"app/retry.go"}, asked)
	paths, err := fetchMentionFiles("test", "ret")
	if err != nil || len(paths) != 1 || paths[0] != "app/retry.go" {
		t.Fatalf("fetchMentionFiles = %v, %v", paths, err)
	}
	if req := <-asked; !req.Files || req.Query != "ret" || req.Limit != mentionLimit {
		t.Errorf("the daemon was asked %+v", req)
	}

	daemonAnsweringFiles(t, nil, []string{"x"}, asked)
	if _, err := fetchMentionFiles("test", "ret"); err != errDaemonPredatesFiles {
		t.Errorf("an older daemon was asked anyway: %v", err)
	}
	m := typeText(newTestModel(), "@r")
	next, _ := m.Update(mentionFilesMsg{seq: m.mention.seq, err: errDaemonPredatesFiles})
	if m = next.(chatModel); !m.mention.unsupported || typeText(m, "e").mention.seq != m.mention.seq+1 {
		t.Errorf("an older daemon is not remembered: %+v", m.mention)
	}
}

// ON SEND, THE QUESTION'S @NAMES GO AS NAMES, the typed text stays as typed,
// and nothing is said for them until the daemon's answer says it.
//
// Neuter check: make takeAttached ignore mentionedFiles.
func TestTheQuestionsMentionsGoAsNames(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 1)
	daemonTakingPrompts(t, []string{protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles}, requests)

	m, req := ask(t, newTestModel(), requests, "why does @app/retry.go:40-90 give up")
	if len(req.Attached) != 1 || req.Attached[0] != (protocol.AttachedOutput{Kind: protocol.AttachedKindFile, Path: "app/retry.go", Lines: "40-90"}) {
		t.Errorf("the request carried %+v, want the name app/retry.go lines 40-90", req.Attached)
	}
	if req.Prompt != "why does @app/retry.go:40-90 give up" {
		t.Errorf("the question went as %q, want what was typed", req.Prompt)
	}
	if shown := transcriptText(m); strings.Contains(shown, "attached") {
		t.Errorf("a line about the file was drawn before the daemon said anything:\n%s", shown)
	}
}

// AN OLDER DAEMON is not sent the names, and the user is told.
//
// Neuter check: drop the FeatureAttachedFiles check in streamPromptWith.
func TestAnOlderDaemonIsNotSentMentionsAndTheUserIsTold(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 1)
	daemonTakingPrompts(t, []string{protocol.FeatureAttachedOutput}, requests)

	ch := make(chan tea.Msg, 8)
	go streamPromptWith(context.Background(), "test", "/w", "why @a.go", "", "", "", "", nil, nil, nil, "",
		taskFields{attached: []protocol.AttachedOutput{{Kind: protocol.AttachedKindFile, Path: "a.go"}}}, ch)

	var told *mentionsNotSentMsg
	deadline := time.After(5 * time.Second)
	for told == nil {
		select {
		case msg := <-ch:
			if n, ok := msg.(mentionsNotSentMsg); ok {
				told = &n
			}
		case <-deadline:
			t.Fatalf("the stream never said the names were not attached")
		}
	}
	if told.names != "@a.go" || told.count != 1 {
		t.Errorf("the notice names %q (%d)", told.names, told.count)
	}
	select {
	case req := <-requests:
		if len(req.Attached) != 0 {
			t.Errorf("a daemon that predates @files was sent names: %+v", req.Attached)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the daemon never received the question")
	}
}

// THE LINE UNDER THE QUESTION IS THE DAEMON'S REPORT, one line a name.
//
// Neuter check: make handleAttachedReport append nothing.
func TestTheDaemonsReportIsTheLine(t *testing.T) {
	m := newTestModel()
	m.streamCh = make(chan tea.Msg)
	m.appendTurn(turn{role: roleUser, text: "why @app/retry.go:40-90 @.env @app/"})
	next, cmd := m.Update(attachedReportMsg{files: []protocol.AttachedFile{
		{Path: "app/retry.go", Lines: "40-90", Bytes: 2150},
		{Path: ".env", Refused: "it looks like a secrets file, which is never sent"},
		{Path: "app/", Bytes: 900, Names: 200, More: 40},
		{Path: "big.log", Lines: "1-900", Bytes: 65000, Cut: 2 << 20},
	}})
	m = next.(chatModel)
	if cmd == nil {
		t.Errorf("the stream was not read on after the report")
	}
	shown := transcriptText(m)
	for _, want := range []string{
		"↳ @app/retry.go lines 40-90 · 2 KB attached",
		"↳ @.env not attached: it looks like a secrets file, which is never sent",
		"↳ @app/ · 200 names listed, 40 more not",
		"↳ @big.log lines 1-900 · 63 KB attached, 2.0 MB more not sent: ask for the rest by line",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("the transcript lacks %q:\n%s", want, shown)
		}
	}
	if history := buildHistory(m.turns); len(history) != 1 {
		t.Errorf("the report went into the history the next question carries: %+v", history)
	}
}

// mentionKeyFor presses one key at the list and returns the model and command.
func (m chatModel) mentionKeyFor(k tea.KeyType) (chatModel, tea.Cmd) {
	next, cmd := m.keyOrCopyView(tea.KeyMsg{Type: k})
	return next.(chatModel), cmd
}

// THE LIST SHOWS ONLY WHILE THE PROMPT TAKES A QUESTION: not during a turn, an
// approval, or a panel's question.
//
// Neuter check: make mentionOpen return true.
func TestTheListShowsOnlyWhileThePromptTakesAQuestion(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "@ret"), "app/retry.go")
	if !m.mentionShowing() {
		t.Fatalf("the list is not showing to begin with")
	}
	for _, st := range []chatState{stateSending, stateToolApproval, stateEditReview} {
		busy := m
		busy.state = st
		if busy.mentionShowing() {
			t.Errorf("the list shows in state %v", st)
		}
	}
	asking := m
	asking.quitChatArmed = true
	if asking.mentionShowing() {
		t.Errorf("the list shows while the quit question is asked")
	}
}

// THE STREAM PASSES THE DAEMON'S REPORT ON, ahead of the answer.
//
// Neuter check: drop the tok.Attached delivery in streamPromptWith.
func TestTheStreamPassesTheReportOn(t *testing.T) {
	addr := testAddress(t)
	lockPath := filepath.Join(t.TempDir(), "daemon.lock")
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	data, _ := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err := os.WriteFile(lockPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setLockPathForTest(t, lockPath))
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
		_ = enc.Encode(protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true,
			Features: []string{protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles}})
		var req protocol.PromptRequest
		if dec.Decode(&req) != nil {
			return
		}
		_ = enc.Encode(protocol.TokenResponse{TokenExtras: protocol.TokenExtras{Attached: []protocol.AttachedFile{{Path: "a.go", Bytes: 10}}}})
		_ = enc.Encode(protocol.TokenResponse{Token: "ok"})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	}()

	ch := make(chan tea.Msg, 16)
	go streamPromptWith(context.Background(), "test", "/w", "why @a.go", "", "", "", "", nil, nil, nil, "",
		taskFields{attached: []protocol.AttachedOutput{{Kind: protocol.AttachedKindFile, Path: "a.go"}}}, ch)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-ch:
			if r, ok := msg.(attachedReportMsg); ok {
				if len(r.files) != 1 || r.files[0].Path != "a.go" {
					t.Errorf("the report passed on is %+v", r.files)
				}
				return
			}
			if _, ok := msg.(streamDoneMsg); ok {
				t.Fatalf("the stream ended without passing the report on")
			}
		case <-deadline:
			t.Fatalf("the stream never passed the report on")
		}
	}
}

// A NEWLINE INSIDE A PASTE is not a press of enter, list or no list: it stays
// typedpaste.go's space.
//
// Neuter check: drop the keyIsTypedPaste case in mentionKey.
func TestANewlineInAPasteDoesNotTakeAName(t *testing.T) {
	m := withList(t, typeText(newTestModel(), "see @ret"), "app/retry.go")
	saved := typedPasteGap
	typedPasteGap = time.Hour
	t.Cleanup(func() { typedPasteGap = saved })
	m.typedKeys.keyAt = m.now()
	m, _ = pressEnter(m)
	if got := m.input.Value(); got != "see @ret " || m.turnInFlight() {
		t.Errorf("a pasted newline was taken as enter: the prompt reads %q (in flight %v)", got, m.turnInFlight())
	}
}
