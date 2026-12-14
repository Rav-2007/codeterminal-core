package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func pressN(m chatModel, k tea.KeyType, times int) chatModel {
	for range times {
		next, _ := m.Update(tea.KeyMsg{Type: k})
		m = next.(chatModel)
	}
	return m
}

// longPrompt is about fifteen rows at 80 columns: more than the six drawn.
func longPrompt() string {
	return "FIRSTWORD " + strings.Repeat("the classes are not linearly separable so a hidden layer helps ", 18) + "LASTWORD"
}

// A LONG PROMPT CAN BE WALKED THROUGH (owner, 2026-12-14: "i can't scroll up or
// scroll down to see the prompt"). With the cursor at the end, the start is out
// of sight and the top rule says so; ↑ walks up to it row by row, ↓ walks back,
// and the bottom rule counts what is below.
//
// Neuter checks: drop the "up"/"down" arm of handlePromptEditKey -- FIRSTWORD
// never comes on screen; return box from promptBoxInput -- no count on a rule.
func TestALongPromptIsWalkedByRows(t *testing.T) {
	for _, inline := range []bool{false, true} {
		m := newTestModel()
		m.inline.on = inline
		next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
		m = next.(chatModel)
		m = typeText(m, longPrompt())

		screen := ansi.Strip(m.View())
		rows := strings.Join(promptBetweenRules(t, m), "\n")
		if strings.Contains(rows, "FIRSTWORD") || !strings.Contains(rows, "LASTWORD") {
			t.Fatalf("inline=%t: at the end the last rows should be drawn:\n%s", inline, rows)
		}
		if !strings.Contains(screen, "↑ ") || !strings.Contains(screen, " more rows ") {
			t.Errorf("inline=%t: the top rule does not count the rows above:\n%s", inline, screen)
		}

		total, _ := m.inputLayout()
		m = pressN(m, tea.KeyUp, len(total))
		rows = strings.Join(promptBetweenRules(t, m), "\n")
		if !strings.Contains(rows, "FIRSTWORD") || strings.Contains(rows, "LASTWORD") {
			t.Errorf("inline=%t: ↑ did not walk up to the first row:\n%s", inline, rows)
		}
		if !strings.Contains(ansi.Strip(m.View()), "↓ ") {
			t.Errorf("inline=%t: the bottom rule does not count the rows below", inline)
		}
		if m.input.Value() != longPrompt() {
			t.Fatalf("inline=%t: walking changed the prompt", inline)
		}

		m = pressN(m, tea.KeyDown, len(total))
		rows = strings.Join(promptBetweenRules(t, m), "\n")
		if !strings.Contains(rows, "LASTWORD") {
			t.Errorf("inline=%t: ↓ did not walk back down:\n%s", inline, rows)
		}
		if n := len(strings.Split(m.View(), "\n")); n > m.height {
			t.Errorf("inline=%t: %d lines in a %d-row window", inline, n, m.height)
		}
	}
}

// ↑ on a prompt of one row still scrolls the chat, as before: only a prompt
// with rows to go to takes the key.
func TestUpOnAOneRowPromptStillScrollsTheChat(t *testing.T) {
	m := newTestModel()
	m = typeText(m, "short")
	before := m.input.Position()
	m2, edited := m.handlePromptEditKey(tea.KeyMsg{Type: tea.KeyUp})
	if edited || m2.input.Position() != before {
		t.Fatalf("↑ on one row was taken by the prompt (edited=%t)", edited)
	}
}

// A PIECE OF THE PROMPT CAN BE SELECTED AND REMOVED (owner, 2026-12-14: "i
// can't remove the prompt using backspace that select prompt"). A drag is the
// terminal's selection, which the program never sees; this one is made with
// shift and the arrows, and backspace removes exactly it.
//
// Neuter check: drop the backspace arm in handlePromptEditKey -- one character
// goes instead of the word.
func TestShiftSelectionIsRemovedByBackspace(t *testing.T) {
	m := newTestModel()
	m = typeText(m, "keep this CUT and this")
	m.input.SetCursor(len("keep this CUT"))
	m = pressN(m, tea.KeyCtrlShiftLeft, 1)
	if s, e, ok := m.selRange(); !ok || s != len("keep this ") || e != len("keep this CUT") {
		t.Fatalf("ctrl+shift+left selected [%d,%d) ok=%t", s, e, ok)
	}
	if !strings.Contains(ansi.Strip(m.View()), "keep this CUT and this") {
		t.Errorf("the prompt is not drawn whole while part of it is selected")
	}
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "keep this  and this" {
		t.Fatalf("after backspace the prompt is %q", got)
	}
	if _, _, ok := m.selRange(); ok {
		t.Errorf("the selection outlived its removal")
	}

	// shift+right four times then delete: the same, from the other side.
	m.input.SetCursor(len("keep this "))
	m = pressN(m, tea.KeyShiftRight, 4)
	m = pressN(m, tea.KeyDelete, 1)
	if got := m.input.Value(); got != "keep this  this" {
		t.Fatalf("after shift+right and delete the prompt is %q", got)
	}
}

// Typing over a selection replaces it; esc lets go of it; an arrow without
// shift ends it and leaves the text alone.
func TestTypingReplacesTheSelectionAndEscLetsGo(t *testing.T) {
	m := newTestModel()
	m = typeText(m, "old question")
	m = pressN(m, tea.KeyShiftHome, 1)
	m = typeText(m, "new")
	if got := m.input.Value(); got != "new" {
		t.Fatalf("typing over the whole selection left %q", got)
	}

	m = pressN(m, tea.KeyShiftLeft, 2)
	m = pressN(m, tea.KeyEsc, 1)
	if _, _, ok := m.selRange(); ok {
		t.Fatalf("esc did not let go of the selection")
	}
	m = pressN(m, tea.KeyShiftLeft, 1)
	m = pressN(m, tea.KeyRight, 1)
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "ew" { // the cursor was after the n
		t.Fatalf("backspace after the selection ended removed more than one character: %q", got)
	}
}

// A selection across rows of a long prompt: shift+up from the end selects back
// a row, and backspace takes out that much, no more.
func TestShiftUpSelectsARowOfALongPrompt(t *testing.T) {
	m := newTestModel()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = next.(chatModel)
	m = typeText(m, longPrompt())
	n := len([]rune(longPrompt()))
	m = pressN(m, tea.KeyShiftUp, 1)
	s, e, ok := m.selRange()
	if !ok || e != n || n-s < 40 || n-s > 80 {
		t.Fatalf("shift+up selected [%d,%d) of %d (ok=%t): not about a row", s, e, n, ok)
	}
	m = pressN(m, tea.KeyBackspace, 1)
	if got := len([]rune(m.input.Value())); got != s {
		t.Fatalf("backspace left %d runes, want %d", got, s)
	}
	if !strings.HasPrefix(m.input.Value(), "FIRSTWORD ") {
		t.Fatalf("the start of the prompt went too")
	}
}
