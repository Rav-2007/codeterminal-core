package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/editapply"
	"mochiii/protocol"
)

// REWIND IN THE TERMINAL (rewind.go): the list, the keys, what is sent, and
// what the chat looks like after.

// rewindDaemon plays the daemon's side: three stored questions, and a reply
// to each rewind built by answer.
type rewindDaemon struct {
	mu   sync.Mutex
	sent []protocol.RewindRequest
}

func (d *rewindDaemon) last(t *testing.T) protocol.RewindRequest {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.sent) == 0 {
		t.Fatal("no rewind was sent")
	}
	return d.sent[len(d.sent)-1]
}

// storedQuestions is the daemon's list, newest first. A function, not a var:
// its ages are not a time budget (testpolicy_guard_test.go).
func storedQuestions() []protocol.RewindQuestion {
	return []protocol.RewindQuestion{
		{Text: "third", At: time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)},
		{Text: "second", At: time.Now().Add(-9 * time.Minute).UTC().Format(time.RFC3339Nano)},
		{Text: "first", At: time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339Nano)},
	}
}

func serveRewind(t *testing.T, answer func(protocol.RewindRequest) protocol.HistoryResponse) *rewindDaemon {
	t.Helper()
	d := &rewindDaemon{}
	serveHistory(t, func(req protocol.HistoryRequest) protocol.HistoryResponse {
		if req.Action != protocol.HistoryRewind || req.Rewind == nil {
			return protocol.HistoryResponse{Error: "not a rewind"}
		}
		if req.Rewind.List {
			return protocol.HistoryResponse{ChatRevision: "rev-1",
				HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Questions: storedQuestions()}}}
		}
		d.mu.Lock()
		d.sent = append(d.sent, *req.Rewind)
		d.mu.Unlock()
		return answer(*req.Rewind)
	})
	return d
}

func rewound(removed, restored int, kept ...string) func(protocol.RewindRequest) protocol.HistoryResponse {
	return func(protocol.RewindRequest) protocol.HistoryResponse {
		return protocol.HistoryResponse{ChatRevision: "rev-2", Turns: []protocol.Turn{{Role: "user", Content: "first"}, {Role: "assistant", Content: "one"}},
			HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Removed: removed, Restored: restored, Kept: kept}}}
	}
}

// chatOfThree is a transcript of three questions; the second and third each
// had a review that applied edits.
func chatOfThree() chatModel {
	m := newTestModel()
	m.chatRev = "rev-1"
	m.turns = []turn{
		{role: roleUser, text: "first"}, {role: roleAssistant, text: "one"},
		{role: roleAssistant, local: true, text: "/help's list"},
		{role: roleUser, text: "second", mark: &rewindMark{sessions: []string{"/p/.mochiii/backups/s2"}, files: 2}},
		{role: roleAssistant, text: "two"}, {role: roleSystem, text: "edits: 2 applied"},
		{role: roleUser, text: "third", mark: &rewindMark{sessions: []string{"/p/.mochiii/backups/s3a", "/p/.mochiii/backups/s3b"}, files: 1}},
		{role: roleAssistant, text: "three"},
	}
	return m
}

func pressRewind(t *testing.T, m chatModel, keys ...tea.KeyMsg) (chatModel, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range keys {
		var next tea.Model
		next, cmd = m.Update(k)
		m = next.(chatModel)
	}
	return m, cmd
}

var (
	escKey  = tea.KeyMsg{Type: tea.KeyEsc}
	downKey = tea.KeyMsg{Type: tea.KeyDown}
)

// deliver runs a command and hands its message to the model.
func deliverRewind(t *testing.T, m chatModel, cmd tea.Cmd) chatModel {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command to run")
	}
	next, _ := m.Update(cmd())
	return next.(chatModel)
}

// openRewind types /rewind and takes the list the daemon sends.
func openRewind(t *testing.T, m chatModel) chatModel {
	t.Helper()
	m.input.SetValue("/rewind")
	m, cmd := pressRewind(t, m, enterKey)
	if !m.rewind.open {
		t.Fatal("/rewind did not open the list")
	}
	return deliverRewind(t, m, cmd)
}

// esc twice, close together, with nothing running and nothing typed, opens
// the list; apart, or with text in the prompt, or mid-turn, it does not.
func TestRewind_EscEscOpensTheList(t *testing.T) {
	now := time.Now()
	m := chatOfThree()
	m.clock = func() time.Time { return now }
	if m, _ := pressRewind(t, m, escKey, escKey); !m.rewind.open || !m.rewind.loading {
		t.Fatal("esc esc did not open the list")
	}

	m = chatOfThree()
	m.clock = func() time.Time { return now }
	m, _ = pressRewind(t, m, escKey)
	now = now.Add(rewindEscGap + time.Millisecond)
	if m, _ = pressRewind(t, m, escKey); m.rewind.open {
		t.Error("two esc presses far apart opened the list")
	}

	m = chatOfThree()
	m.clock = func() time.Time { return now }
	m.input.SetValue("half a question")
	if m, _ = pressRewind(t, m, escKey, escKey); m.rewind.open {
		t.Error("esc esc opened the list over typed text")
	}

	m = chatOfThree()
	m.clock = func() time.Time { return now }
	m.state = stateStreaming
	if m, _ = pressRewind(t, m, escKey, escKey); m.rewind.open {
		t.Error("esc esc opened the list during a turn")
	}
}

// The list is the daemon's, newest first, with how long ago and how many
// files; choosing the second and c sends that place, its text, the revision,
// and the sessions of it and of every question after it, newest first.
func TestRewind_TheChoiceSendsItsPlaceAndSessions(t *testing.T) {
	d := serveRewind(t, rewound(4, 3))
	m := openRewind(t, chatOfThree())
	view, _ := m.rewindPopup()
	for _, want := range []string{"Rewind to before which question?", `"third" · 2 min ago · 1 file`, `"second" · 9 min ago · 2 files`, `"first" · 3 h ago`} {
		if !strings.Contains(view, want) {
			t.Errorf("the list lacks %q:\n%s", want, view)
		}
	}
	if !strings.Contains(m.View(), "Rewind to before which question?") {
		t.Errorf("the list is not on the screen:\n%s", m.View())
	}
	m, _ = pressRewind(t, m, downKey, enterKey)
	if view, _ := m.rewindPopup(); !strings.Contains(view, "c conversation and files") {
		t.Fatalf("no choice offered:\n%s", view)
	}
	m, cmd := pressRewind(t, m, runesKey("c"))
	m = deliverRewind(t, m, cmd)

	got := d.last(t)
	want := []string{"/p/.mochiii/backups/s3b", "/p/.mochiii/backups/s3a", "/p/.mochiii/backups/s2"}
	if got.Drop != 2 || got.Question != "second" || got.Revision != "rev-1" || !got.Chat || !got.Files ||
		strings.Join(got.Sessions, ",") != strings.Join(want, ",") {
		t.Fatalf("sent %+v", got)
	}
	if m.rewind.open || len(m.turns) != 4 || m.turns[2].text != "/help's list" || m.chatRev != "rev-2" {
		t.Errorf("after: open=%v turns=%q rev=%q", m.rewind.open, transcriptOf(m), m.chatRev)
	}
	if m.input.Value() != "second" {
		t.Errorf("the question is not back in the prompt: %q", m.input.Value())
	}
	if note := m.turns[3].text; !strings.Contains(note, `rewound to before "second": 4 messages removed, 3 files put back`) {
		t.Errorf("the note: %q", note)
	}
}

// o sends the conversation only, without sessions; f the files only, and the
// transcript stays, its marks spent.
func TestRewind_TheModesSendWhatTheyName(t *testing.T) {
	d := serveRewind(t, rewound(2, 0))
	m := openRewind(t, chatOfThree())
	m, cmd := pressRewind(t, m, enterKey, runesKey("o"))
	deliverRewind(t, m, cmd)
	if got := d.last(t); !got.Chat || got.Files || len(got.Sessions) != 0 {
		t.Errorf("o sent %+v", got)
	}

	d = serveRewind(t, rewound(0, 1, "a.go: changed since"))
	m = openRewind(t, chatOfThree())
	m, cmd = pressRewind(t, m, enterKey, runesKey("f"))
	m = deliverRewind(t, m, cmd)
	if got := d.last(t); got.Chat || !got.Files || len(got.Sessions) != 2 {
		t.Errorf("f sent %+v", got)
	}
	if len(m.turns) != 9 || m.turns[6].mark != nil || m.input.Value() != "" {
		t.Errorf("files only: the transcript stays and its last mark is spent: %d turns, mark %v", len(m.turns), m.turns[6].mark)
	}
	if note := m.turns[8].text; !strings.Contains(note, "1 file put back, 1 left as it is (a.go: changed since)") {
		t.Errorf("the note: %q", note)
	}
}

// A question this transcript does not hold (a resumed chat's) rewinds the
// conversation and takes the daemon's chat whole; it sends no sessions.
func TestRewind_AQuestionNotOnScreenTakesTheChatWhole(t *testing.T) {
	d := serveRewind(t, rewound(6, 0))
	m := chatOfThree()
	m.turns = m.turns[3:] // "first" is not on screen
	m = openRewind(t, m)
	m, cmd := pressRewind(t, m, downKey, downKey, enterKey, runesKey("c"))
	m = deliverRewind(t, m, cmd)
	if got := d.last(t); got.Drop != 3 || len(got.Sessions) != 0 {
		t.Errorf("sent %+v", got)
	}
	if !strings.HasPrefix(transcriptOf(m), "first | one | ⟲ rewound") {
		t.Errorf("the chat was not taken whole: %q", transcriptOf(m))
	}
}

// A refusal is said and changes nothing: the chat moved, a file step stopped,
// or the daemon is older.
func TestRewind_ARefusalChangesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		resp protocol.HistoryResponse
		want string
	}{
		"moved":   {protocol.HistoryResponse{Error: "the chat changed since the list was made; open /rewind again"}, "not rewound: the chat changed"},
		"stopped": {protocol.HistoryResponse{HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Stopped: "disk full", Restored: 1}}}, "stopped putting files back (disk full); the conversation is as it was. 1 file put back"},
		"older":   {protocol.HistoryResponse{Error: "unknown history action; use list"}, "predates /rewind"},
	} {
		t.Run(name, func(t *testing.T) {
			serveRewind(t, func(protocol.RewindRequest) protocol.HistoryResponse { return tc.resp })
			m := openRewind(t, chatOfThree())
			m, cmd := pressRewind(t, m, enterKey, runesKey("c"))
			m = deliverRewind(t, m, cmd)
			if len(m.turns) != 9 || !strings.Contains(m.turns[8].text, tc.want) || m.input.Value() != "" {
				t.Errorf("turns %d, note %q, prompt %q", len(m.turns), m.turns[len(m.turns)-1].text, m.input.Value())
			}
		})
	}
}

// /undo sends the last question's files at once, the conversation kept.
func TestRewind_UndoPutsBackTheLastAnswersFiles(t *testing.T) {
	d := serveRewind(t, rewound(0, 1))
	m := chatOfThree()
	m.input.SetValue("/undo")
	m, cmd := pressRewind(t, m, enterKey)
	next, cmd := m.Update(cmd()) // the list: /undo sends at once
	m = next.(chatModel)
	if !m.rewind.sending || cmd == nil {
		t.Fatal("/undo did not send at once")
	}
	m = deliverRewind(t, m, cmd)
	if got := d.last(t); got.Drop != 1 || got.Question != "third" || got.Chat || !got.Files ||
		strings.Join(got.Sessions, ",") != "/p/.mochiii/backups/s3b,/p/.mochiii/backups/s3a" {
		t.Errorf("sent %+v", got)
	}
	if len(m.turns) != 9 || !strings.Contains(m.turns[8].text, "↶ undone: the last answer's changes: 1 file put back") {
		t.Errorf("turns %d, note %q", len(m.turns), m.turns[len(m.turns)-1].text)
	}
}

// Nothing opens during a turn, and the chat says why.
func TestRewind_NotDuringATurn(t *testing.T) {
	m := chatOfThree()
	m.state = stateStreaming
	next, _ := m.rewindCommand(false)
	if cm := next.(chatModel); cm.rewind.open || !strings.Contains(lastNote(t, cm).text, "not while") {
		t.Errorf("open=%v note=%q", cm.rewind.open, lastNote(t, cm).text)
	}
}

// esc closes the list, and keys typed while it is open go nowhere else.
func TestRewind_EscClosesAndKeysStayInTheList(t *testing.T) {
	serveRewind(t, rewound(0, 0))
	m := openRewind(t, chatOfThree())
	m, _ = pressRewind(t, m, runesKey("x"))
	if m.input.Value() != "" || !m.rewind.open {
		t.Errorf("a key went to the prompt: %q", m.input.Value())
	}
	m, _ = pressRewind(t, m, enterKey, escKey)
	if !m.rewind.open || m.rewind.chosen {
		t.Error("esc on the choice goes back to the list")
	}
	if m, _ = pressRewind(t, m, escKey); m.rewind.open {
		t.Error("esc did not close the list")
	}
}

// A review's backup session is recorded on the question it answered, and
// pinned; leaving takes the pin off.
func TestRewind_AReviewMarksItsQuestionAndPinsItsBackups(t *testing.T) {
	old := daemonWindowID
	setDaemonWindowID("0123456789abcdef")
	t.Cleanup(func() { setDaemonWindowID(old); pinnedRoot = "" })
	root := realTempDir(t)
	session, err := editapply.NewBackupSessionDir(root)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithRoot(root)
	m.turns = []turn{{role: roleUser, text: "change it"}, {role: roleAssistant, text: "done"}}
	m.reviewApplied, m.reviewBackupDir, m.state = 2, session, stateEditReview
	next, _ := m.finishReview() // the review's end, as the last key of a review reaches it
	m = next.(chatModel)
	if m.turns[0].mark == nil || m.turns[0].mark.files != 2 || m.turns[0].mark.sessions[0] != session ||
		!strings.HasPrefix(m.turns[2].text, "edits: 2 applied") {
		t.Fatalf("mark %+v, turns %q", m.turns[0].mark, transcriptOf(m))
	}
	pin := filepath.Join(session, "pin-0123456789abcdef")
	if _, err := os.Stat(pin); err != nil {
		t.Fatalf("not pinned: %v", err)
	}
	m.quitNow(false)
	if _, err := os.Stat(pin); !os.IsNotExist(err) {
		t.Errorf("quitting left the pin: %v", err)
	}
	_ = editapply.PinBackupSession(session, daemonWindowID)
	startReset(context.Background(), m.clientName, make(chan tea.Msg, 1)) // ctrl+n and /clear; the command is not run
	if _, err := os.Stat(pin); !os.IsNotExist(err) {
		t.Errorf("clearing the chat left the pin: %v", err)
	}
	m.reviewApplied = 0
	m.withReviewMark(turn{role: roleSystem})
	if len(m.turns[0].mark.sessions) != 1 {
		t.Error("a review that applied nothing was recorded")
	}
}

// The command is in the catalog, and the files go only with a question's own
// place: rewindAnchor skips local lines and questions shown differently.
func TestRewind_TheAnchorIsTheQuestionsOwnPlace(t *testing.T) {
	if lookupSlash("rewind") == nil || lookupSlash("undo") == nil {
		t.Fatal("/rewind and /undo are not commands")
	}
	m := chatOfThree()
	for drop, want := range map[int]int{1: 6, 2: 3, 3: 0} {
		if got := rewindAnchor(m.turns, storedQuestions(), drop); got != want {
			t.Errorf("drop %d: anchor %d, want %d", drop, got, want)
		}
	}
	m.turns[3].text = "second, as shown"
	if got := rewindAnchor(m.turns, storedQuestions(), 2); got != -1 {
		t.Errorf("a question shown differently was anchored at %d", got)
	}
}

// In inline mode what was printed stays in the terminal's scrollback, and a
// rewind prints only its note under it: never the chat again below a rule.
// Found by the drill, 2026-12-11: the note was added before inline lined up
// with the shorter list, so the list looked replaced and was printed whole.
func TestRewind_InlinePrintsOnlyTheNote(t *testing.T) {
	for name, anchor := range map[string]int{"after the second": 3, "the first": 0} {
		t.Run(name, func(t *testing.T) {
			m := inlineModel(t)
			for _, tu := range chatOfThree().turns {
				m.appendTurn(tu)
			}
			m, _ = settlePrints(t, m)
			m.rewind = rewindUI{open: true, sending: true}
			_, text := step(t, m, rewindDoneMsg{anchor: anchor, req: protocol.RewindRequest{Drop: 2, Question: "second", Chat: true},
				resp: protocol.HistoryResponse{ChatRevision: "rev-2", HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Removed: 4}}}})
			if got := strings.TrimSpace(plain(text)); !strings.HasPrefix(got, "⟲ rewound to before") || strings.Contains(got, "───") || strings.Contains(got, "one") {
				t.Errorf("printed %q, want only the note", got)
			}
		})
	}
}
