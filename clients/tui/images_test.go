package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// IMAGES WITH A QUESTION (images.go, clipimage.go). Each test names the guard
// it pins; the removal check takes the guard out and expects that test to fail.

// picture writes a file with a picture's name (and a PNG's first bytes) and
// returns its absolute path.
func picture(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("\x89PNG\r\n\x1a\nnot really"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func imgPaste(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true}
}

func imgPress(m chatModel, k tea.KeyMsg) (chatModel, tea.Cmd) {
	next, cmd := m.Update(k)
	return next.(chatModel), cmd
}

// WHAT A DRAGGED FILE LOOKS LIKE in a paste, from each kind of terminal.
//
// Neuter checks: drop the file:// case; drop its host check; drop the
// existence check.
func TestPastedImagePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the matrix below is written in Unix paths")
	}
	dir := t.TempDir()
	plain := picture(t, dir, "shot.png")
	spaced := picture(t, dir, "my shot.JPG")
	_ = picture(t, dir, "b.png")
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	inHome := picture(t, home, "h.gif")

	for _, c := range []struct {
		paste, want string
	}{
		{plain, plain},
		{plain + " ", plain},
		{"'" + plain + "'", plain},
		{`"` + spaced + `"`, spaced},
		{strings.ReplaceAll(spaced, " ", `\ `), spaced},
		{"file://" + strings.ReplaceAll(spaced, " ", "%20"), spaced},
		{"~/h.gif", inHome},
		{notes, ""},                                 // not a picture's name
		{filepath.Join(dir, "missing.png"), ""},     // not there
		{"shot.png", ""},                            // not a whole path
		{"'" + plain + "' '" + dir + "/b.png'", ""}, // two paths
		{plain + "\n" + plain, ""},                  // two lines
		{"file://elsewhere.example" + plain, ""},    // another host's file
		{"look at " + plain, ""},                    // a sentence
	} {
		got, ok := pastedImagePath(c.paste)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("pastedImagePath(%q) = %q, %v; want %q", c.paste, got, ok, c.want)
		}
	}
}

// A PASTED PICTURE'S PATH IS A CHIP, not text; the privacy line is said once.
//
// Neuter checks: make imageKey ignore pastes; drop the noted flag.
func TestAPastedPathBecomesAChip(t *testing.T) {
	dir := t.TempDir()
	m := newTestModel()
	m, _ = imgPress(m, imgPaste(picture(t, dir, "error.png")))
	m, _ = imgPress(m, imgPaste(picture(t, dir, "second.png")))
	if m.input.Value() != "" || len(m.images.chips) != 2 {
		t.Fatalf("the paste went as text %q, chips %+v", m.input.Value(), m.images.chips)
	}
	if n := strings.Count(transcriptText(m), "secret scrubber reads text, not pictures"); n != 1 {
		t.Errorf("the privacy line was said %d times, want once", n)
	}
	if view := m.View(); !strings.Contains(view, "[image 1: error.png") || !strings.Contains(view, "[image 2: second.png") {
		t.Errorf("the chips are not drawn:\n%s", view)
	}
	// Text that is not a picture's path is pasted as ever.
	m, _ = imgPress(m, imgPaste("just words"))
	if m.input.Value() != "just words" {
		t.Errorf("an ordinary paste became %q", m.input.Value())
	}
}

// AT MOST maxImageChips, and backspace on an empty prompt takes the last.
//
// Neuter checks: drop the bound; drop the empty-prompt condition.
func TestChipsAreBoundedAndBackspaceRemovesTheLast(t *testing.T) {
	dir := t.TempDir()
	m := newTestModel()
	for _, n := range []string{"1.png", "2.png", "3.png", "4.png", "5.png"} {
		m, _ = imgPress(m, imgPaste(picture(t, dir, n)))
	}
	if len(m.images.chips) != maxImageChips || !strings.Contains(transcriptText(m), "5.png not added: at most 4") {
		t.Fatalf("five pastes made %d chips", len(m.images.chips))
	}
	m = typeText(m, "ab")
	m, _ = imgPress(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.input.Value() != "a" || len(m.images.chips) != maxImageChips {
		t.Fatalf("backspace in text took a chip: %q, %d chips", m.input.Value(), len(m.images.chips))
	}
	m, _ = imgPress(m, tea.KeyMsg{Type: tea.KeyBackspace})
	m, _ = imgPress(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if len(m.images.chips) != maxImageChips-1 || m.images.chips[2].name != "3.png" {
		t.Errorf("backspace on an empty prompt did not take the last chip: %+v", m.images.chips)
	}
}

// THE QUESTION CARRIES ITS PICTURES: labelled in its text (shown, sent and
// stored as typed), and their paths beside it, once.
//
// Neuter checks: make labelImages return m; make takeImages return nil.
func TestTheQuestionCarriesItsImages(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 1)
	daemonTakingPrompts(t, []string{protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles, protocol.FeatureAttachedImages}, requests)
	shot := picture(t, t.TempDir(), "error.png")
	m, _ := imgPress(newTestModel(), imgPaste(shot))

	m, req := ask(t, m, requests, "what is wrong here")
	if req.Prompt != "[image 1: error.png] what is wrong here" {
		t.Errorf("the question went as %q", req.Prompt)
	}
	if len(req.Attached) != 1 || req.Attached[0] != (protocol.AttachedOutput{Kind: protocol.AttachedKindImage, Path: shot}) {
		t.Errorf("the request carried %+v, want the picture's path", req.Attached)
	}
	if len(m.images.chips) != 0 {
		t.Errorf("the chips stayed after the question took them: %+v", m.images.chips)
	}
}

// A COMMAND KEEPS THE CHIPS for the question they were meant for.
func TestACommandKeepsTheChips(t *testing.T) {
	m, _ := imgPress(newTestModel(), imgPaste(picture(t, t.TempDir(), "a.png")))
	m = typeText(m, "/help")
	if got := m.labelImages(tea.KeyMsg{Type: tea.KeyEnter}); got.input.Value() != "/help" {
		t.Errorf("a command was labelled: %q", got.input.Value())
	}
	m.appendTurn(turn{role: roleUser, text: "/help"})
	if atts := m.takeImages(); atts != nil || len(m.images.chips) != 1 {
		t.Errorf("a command took the chips: %+v", atts)
	}
}

// AN OLDER DAEMON is not sent pictures it would ignore, and the user is told.
//
// Neuter check: drop the FeatureAttachedImages check in streamPromptWith.
func TestAnOlderDaemonIsNotSentImages(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 1)
	daemonTakingPrompts(t, []string{protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles}, requests)
	ch := make(chan tea.Msg, 8)
	go streamPromptWith(context.Background(), "test", "/w", "[image 1: a.png] q", "", "", "", "", nil, nil, nil, "",
		taskFields{attached: []protocol.AttachedOutput{{Kind: protocol.AttachedKindImage, Path: "/tmp/a.png"}}}, ch)
	deadline := time.After(5 * time.Second)
	for told := false; !told; {
		select {
		case msg := <-ch:
			if r, ok := msg.(attachedReportMsg); ok && len(r.files) == 1 && strings.Contains(r.files[0].Refused, "predates images") {
				told = true
			}
		case <-deadline:
			t.Fatal("the stream never said the picture was not sent")
		}
	}
	select {
	case req := <-requests:
		if len(req.Attached) != 0 {
			t.Errorf("a daemon that predates images was sent one: %+v", req.Attached)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon never received the question")
	}
}

// THE LINE UNDER THE QUESTION is the daemon's report.
//
// Neuter check: drop the image case from attachedLine.
func TestTheImageReportIsTheLine(t *testing.T) {
	m := newTestModel()
	m.streamCh = make(chan tea.Msg)
	next, _ := m.Update(attachedReportMsg{files: []protocol.AttachedFile{
		{Kind: protocol.AttachedKindImage, Path: "error.png", Lines: "1568×882", Bytes: 245760},
		{Kind: protocol.AttachedKindImage, Path: "@docs/shot.png", Lines: "20×10", Bytes: 900},
		{Kind: protocol.AttachedKindImage, Path: "key.png", Refused: "it is in a credential location, which is never read"},
	}})
	shown := transcriptText(next.(chatModel))
	for _, want := range []string{
		"↳ image error.png · 1568×882 · 240 KB attached",
		"↳ @docs/shot.png · 20×10 · 900 bytes attached",
		"↳ image key.png not attached: it is in a credential location, which is never read",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("the transcript lacks %q:\n%s", want, shown)
		}
	}
}

// CTRL+V: with no clipboard program it stays quiet and asks nothing; with one,
// a picture on the clipboard becomes a chip, from a private file.
//
// Neuter checks: drop the clipboardToolAvailable condition; make
// handleClipImage ignore its message; make the folder 0755.
func TestCtrlVTakesAClipboardPicture(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clip")
	savedDir, savedReader, savedTool := clipImageDir, clipImageReader, clipboardToolAvailable
	t.Cleanup(func() { clipImageDir, clipImageReader, clipboardToolAvailable = savedDir, savedReader, savedTool })
	clipImageDir = func() (string, error) { return dir, nil }
	asked := 0
	clipImageReader = func(_ context.Context, path string) error {
		asked++
		return os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0o600)
	}

	clipboardToolAvailable = func() bool { return false }
	m := newTestModel()
	before := transcriptText(m)
	m, cmd := imgPress(m, tea.KeyMsg{Type: tea.KeyCtrlV})
	runCmdTree(cmd)
	if asked != 0 || transcriptText(m) != before || len(m.images.chips) != 0 {
		t.Fatalf("ctrl+v with no clipboard program did something: asked %d, chips %d", asked, len(m.images.chips))
	}

	clipboardToolAvailable = func() bool { return true }
	m, cmd = imgPress(m, tea.KeyMsg{Type: tea.KeyCtrlV})
	msg, ok := imgFindMsg(cmd, func(msg tea.Msg) bool { _, ok := msg.(clipImageMsg); return ok })
	if !ok {
		t.Fatal("ctrl+v did not ask the clipboard for a picture")
	}
	m, _ = imgSend(m, msg)
	if len(m.images.chips) != 1 || !strings.HasPrefix(m.images.chips[0].name, "clipboard-") {
		t.Fatalf("the clipboard's picture is not a chip: %+v", m.images.chips)
	}
	// Windows keeps no Unix mode bits; the folder is in the user's own profile.
	if info, err := os.Stat(dir); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o700) {
		t.Errorf("the clipboard folder is %v (%v), want 0700", info.Mode().Perm(), err)
	}
	// A probe answered after a newer one began is dropped.
	m.images.chips = nil
	m.images.clipSeq++
	if m2, _ := imgSend(m, msg); len(m2.images.chips) != 0 {
		t.Error("a stale probe's answer made a chip")
	}
}

// imgSend sends any message.
func imgSend(m chatModel, msg tea.Msg) (chatModel, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(chatModel), cmd
}

// imgFindMsg runs cmd and the batches it makes, and returns the first message
// match accepts.
func imgFindMsg(cmd tea.Cmd, match func(tea.Msg) bool) (tea.Msg, bool) {
	if cmd == nil {
		return nil, false
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(5 * time.Second):
		return nil, false
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if m, ok := imgFindMsg(c, match); ok {
				return m, true
			}
		}
		return nil, false
	}
	return msg, msg != nil && match(msg)
}
