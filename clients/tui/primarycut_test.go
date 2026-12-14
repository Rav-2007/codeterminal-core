package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeSelection stands in for the terminal's PRIMARY selection.
type fakeSelection struct{ text string }

func (f *fakeSelection) read() (string, bool) { return f.text, f.text != "" }

// withSelection is a model whose mouse selection is f, the snapshot of it
// taken as the real program does at its start.
func withSelection(m chatModel, f *fakeSelection) chatModel {
	m.primary = f.read
	next, _ := m.Update(m.snapshotPrimary()())
	return next.(chatModel)
}

// typeKeys types s, each key followed by the snapshot the real program takes.
func typeKeys(m chatModel, s string) chatModel {
	for _, r := range s {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(chatModel)
		if snap := m.snapshotPrimary(); snap != nil {
			next, _ = m.Update(snap())
			m = next.(chatModel)
		}
	}
	return m
}

// BACKSPACE REMOVES THE MOUSE'S SELECTION (owner, 2026-12-14: "still i can't
// remove the selected using the backspace which is usually done in the system
// with the selected text"). The terminal selected; the program reads what it
// selected and takes exactly that out of the prompt.
//
// Neuter check: drop the mouseSelectionInPrompt call in handlePromptEditKey --
// one character goes instead.
func TestBackspaceRemovesTheMouseSelection(t *testing.T) {
	sel := &fakeSelection{text: "an old selection from somewhere else"}
	m := withSelection(newTestModel(), sel)
	m = typeKeys(m, "keep this REMOVE THIS and keep this")

	sel.text = "REMOVE THIS" // a drag in the terminal
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "keep this  and keep this" {
		t.Fatalf("after backspace the prompt is %q", got)
	}
	m = pressN(m, tea.KeyBackspace, 1) // the selection is spent: one character, before the cursor where the cut was
	if got := m.input.Value(); got != "keep this and keep this" {
		t.Fatalf("the second backspace was not an ordinary one: %q", got)
	}
}

// A word selected (say, to copy it) and then typed past is not the selection
// backspace means: the key after it saw it.
func TestASelectionTypedPastIsNotCut(t *testing.T) {
	sel := &fakeSelection{}
	m := withSelection(newTestModel(), sel)
	m = typeKeys(m, "the cat and the dog")
	sel.text = "cat"
	m = typeKeys(m, "s")
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "the cat and the dog" {
		t.Fatalf("a selection made before a typed key was cut: %q", got)
	}
}

// A selection made before the program started is not new.
func TestASelectionFromBeforeTheStartIsNotCut(t *testing.T) {
	sel := &fakeSelection{text: "dog"}
	m := withSelection(newTestModel(), sel)
	m = typeText(m, "the dog") // no snapshots: only the one from the start
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "the do" {
		t.Fatalf("the selection from before the start was cut: %q", got)
	}
}

// A selection across the rows of a long prompt comes back from the terminal
// with a line break and the next row's indent where the wrap was; it is still
// the prompt's words, and they go.
func TestASelectionAcrossRowsIsFound(t *testing.T) {
	sel := &fakeSelection{}
	m := withSelection(newTestModel(), sel)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = typeKeys(next.(chatModel), "alpha "+strings.Repeat("word ", 30)+"omega")
	rows, _ := m.inputLayout()
	if len(rows) < 2 {
		t.Fatalf("the prompt is one row")
	}
	rs := []rune(m.input.Value())
	end := rows[0][1]
	// The end of the first row and the start of the second, as a terminal copies them.
	sel.text = strings.TrimRight(string(rs[end-10:end]), " ") + "\n  " + string(rs[end:end+9])
	m = pressN(m, tea.KeyBackspace, 1)
	if got := len([]rune(m.input.Value())); got != len(rs)-19 {
		t.Fatalf("the selection across rows removed %d runes, want 19", len(rs)-got)
	}
}

// A selection that is not in the prompt -- the chat, another program -- leaves
// backspace as it was; so does a prompt with no selection reader at all.
func TestASelectionElsewhereLeavesBackspaceAlone(t *testing.T) {
	sel := &fakeSelection{}
	m := withSelection(newTestModel(), sel)
	m = typeKeys(m, "hello")
	sel.text = "something in the chat"
	m = pressN(m, tea.KeyBackspace, 1)
	if got := m.input.Value(); got != "hell" {
		t.Fatalf("a selection elsewhere changed backspace: %q", got)
	}

	plain := typeText(newTestModel(), "hello")
	plain = pressN(plain, tea.KeyBackspace, 1)
	if got := plain.input.Value(); got != "hell" {
		t.Fatalf("with no reader backspace did not delete one character: %q", got)
	}
}

func TestFindSelectionPrefersTheMatchNearestTheCursor(t *testing.T) {
	rs := []rune("the cat sat on the mat by the cat")
	s, e, ok := findSelection(rs, "cat", 0, len(rs), len(rs))
	if !ok || s != len(rs)-3 || e != len(rs) {
		t.Fatalf("nearest the cursor at the end: [%d,%d) ok=%t", s, e, ok)
	}
	s, _, _ = findSelection(rs, "cat", 0, len(rs), 0)
	if s != 4 {
		t.Fatalf("nearest the cursor at the start: %d", s)
	}
	if _, _, ok := findSelection(rs, "cat", 9, 20, 0); ok {
		t.Fatalf("a match outside the rows shown was taken")
	}
	if s, e, ok := findSelection(rs, "➤ the cat", 0, len(rs), 0); !ok || s != 0 || e != 7 {
		t.Fatalf("a drag from the ➤: [%d,%d) ok=%t", s, e, ok)
	}
}
