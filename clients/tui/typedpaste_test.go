package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// The tests of this package run with the gap off (TestMain,
// renderprofile_test.go); the ones below turn it on with a clock they set.

// typedPasteModel is a ready chat whose keys arrive at the times a test says.
func typedPasteModel(t *testing.T) (chatModel, *time.Time) {
	t.Helper()
	typedPasteGap = 8 * time.Millisecond
	t.Cleanup(func() { typedPasteGap = 0 })
	m := newTestModel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	m.clock = func() time.Time { return now }
	return m, &now
}

func keyAt(t *testing.T, m chatModel, now *time.Time, after time.Duration, k tea.KeyMsg) (chatModel, tea.Cmd) {
	t.Helper()
	*now = now.Add(after)
	u, cmd := m.Update(k)
	return u.(chatModel), cmd
}

func runesKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var enterKey = tea.KeyMsg{Type: tea.KeyEnter}

// THE SCREENSHOT'S DEFECT: from a terminal that sends a paste as typing, an
// article's first newline was an Enter and its first paragraph went out alone.
//
// Neuter check: make enterIsTypedPaste return false and this sends "first
// paragraph." as a question.
func TestAPasteSentAsTypingIsOneQuestion(t *testing.T) {
	m, now := typedPasteModel(t)
	const us = time.Microsecond
	m, _ = keyAt(t, m, now, time.Second, runesKey("first paragraph."))
	m, _ = keyAt(t, m, now, 3*us, enterKey)
	m, _ = keyAt(t, m, now, 3*us, enterKey) // a blank line between paragraphs
	m, _ = keyAt(t, m, now, 3*us, runesKey("second paragraph."))
	m, _ = keyAt(t, m, now, 3*us, enterKey) // the paste ends in a newline

	if got := userTurns(m); len(got) != 0 {
		t.Fatalf("the paste's newlines sent %d question(s): %q", len(got), got)
	}
	if got, want := m.input.Value(), "first paragraph. second paragraph. "; got != want {
		t.Fatalf("the prompt holds %q, want %q", got, want)
	}

	// The Enter a person presses, after reading it over, sends all of it.
	m, _ = keyAt(t, m, now, 900*time.Millisecond, enterKey)
	got := userTurns(m)
	if len(got) != 1 || !strings.Contains(got[0], "first paragraph.") || !strings.Contains(got[0], "second paragraph.") {
		t.Fatalf("the pressed Enter sent %q, want one question holding both paragraphs", got)
	}
}

// A person's Enter is never taken for a paste: the fastest typist lifts a
// finger and presses Enter tens of milliseconds after the last letter.
func TestAPressedEnterStillSends(t *testing.T) {
	for _, gap := range []time.Duration{9 * time.Millisecond, 40 * time.Millisecond, 2 * time.Second} {
		m, now := typedPasteModel(t)
		for _, r := range "hello" {
			m, _ = keyAt(t, m, now, 120*time.Millisecond, runesKey(string(r)))
		}
		m, _ = keyAt(t, m, now, gap, enterKey)
		if got := userTurns(m); len(got) != 1 || got[0] != "hello" {
			t.Errorf("Enter %v after the last letter sent %q, want [hello]", gap, got)
		}
	}
}

// A slash command typed and run is not held up either.
func TestATypedCommandRunsOnItsEnter(t *testing.T) {
	m, now := typedPasteModel(t)
	for _, r := range "/help" {
		m, _ = keyAt(t, m, now, 100*time.Millisecond, runesKey(string(r)))
	}
	m, _ = keyAt(t, m, now, 100*time.Millisecond, enterKey)
	if m.input.Value() != "" {
		t.Fatalf("/help was not run; the prompt still holds %q", m.input.Value())
	}
}

// A pasted newline at the start, or after a space, adds nothing: one space
// stands for however many newlines are in a row.
func TestTypedPasteNewlinesCollapse(t *testing.T) {
	m, now := typedPasteModel(t)
	m, _ = keyAt(t, m, now, time.Second, runesKey("a"))
	m, _ = keyAt(t, m, now, time.Microsecond, enterKey)
	m, _ = keyAt(t, m, now, time.Microsecond, enterKey)
	m, _ = keyAt(t, m, now, time.Microsecond, enterKey)
	m, _ = keyAt(t, m, now, time.Microsecond, runesKey("b"))
	if got := m.input.Value(); got != "a b" {
		t.Fatalf("the prompt holds %q, want %q", got, "a b")
	}
}

// The box holds an article now: a 20,000-character paste is kept whole.
func TestTheBoxHoldsAnArticle(t *testing.T) {
	m := newTestModel()
	u, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune(strings.Repeat("word ", 4000))})
	m = u.(chatModel)
	if got := len([]rune(m.input.Value())); got != 20000 {
		t.Fatalf("a 20,000-character paste kept %d", got)
	}
	if m.pasteCut {
		t.Fatal("a paste that fits was reported as cut")
	}
}

// A WORD THAT SPELLS A KEY IS TEXT. From a terminal that sends a paste as
// typing, each word arrives as one message whose name is the word.
//
// Neuter check: return msg unchanged from runesAreText and "up" is lost to the
// prompt history, "enter" sends half the paste.
func TestAPastedWordThatNamesAKeyIsText(t *testing.T) {
	m := newTestModel()
	words := []string{"borrow", "up", "to", "enter", "the", "tab", "end", "home", "esc", "left", "ctrl+c", "down"}
	for i, w := range words {
		if i > 0 {
			u, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			m = u.(chatModel)
		}
		u, _ := m.Update(runesKey(w))
		m = u.(chatModel)
	}
	if got, want := m.input.Value(), strings.Join(words, " "); got != want {
		t.Fatalf("the prompt holds %q, want %q", got, want)
	}
	if got := userTurns(m); len(got) != 0 {
		t.Fatalf("a pasted word sent %q", got)
	}
}

// A key pressed is still that key.
func TestARealKeyStillActs(t *testing.T) {
	if got := runesAreText(tea.KeyMsg{Type: tea.KeyUp}); got.Paste || got.String() != "up" {
		t.Fatalf("the Up key became %+v", got)
	}
	if got := runesAreText(runesKey("hello")); got.Paste {
		t.Fatal("an ordinary word was marked as a paste")
	}
	if got := runesAreText(runesKey("y")); got.Paste {
		t.Fatal("one letter was marked as a paste; it may answer a question")
	}
}
