package tui

import (
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

// BACKSPACE REMOVES WHAT THE MOUSE SELECTED IN THE PROMPT (owner, 2026-12-14:
// "still i can't remove the selected using the backspace which is usually done
// in the system with the selected text").
//
// The mouse stays the terminal's, so a drag still selects and the terminal's
// copy key still copies -- the owner's rule, "all prompt and anything inside
// must be copiable" (promptselect.go). The terminal does not tell the program
// what was selected, but it offers it as the PRIMARY selection, which
// xprimary.go reads. On backspace or delete:
//
//   - the selection must be NEW SINCE THE LAST KEY. A snapshot of it is taken
//     after every other key, so a word selected in the chat to copy, then typed
//     past, is never taken for a selection to delete. A second backspace after
//     a cut is an ordinary one.
//   - it must be IN THE PROMPT'S ROWS ON SCREEN: what the mouse can select. It
//     is matched word by word, the spaces and line breaks between words being
//     whatever the screen made of them (a row's wrap, the indent of the next).
//     Of several matches, the one nearest the cursor.
//
// Anything else -- no display, no selection, a selection elsewhere -- is the
// ordinary backspace.

// primarySnapshotMsg is the PRIMARY selection as it was after a key.
type primarySnapshotMsg struct{ text string }

// primarySnapshotBusy is true while a snapshot is being read: the keys of a
// fast paste then share one, rather than each queueing its own.
var primarySnapshotBusy atomic.Bool

// snapshotPrimary reads the selection as it is now, off the UI goroutine.
func (m chatModel) snapshotPrimary() tea.Cmd {
	read := m.primary
	if read == nil || primarySnapshotBusy.Load() {
		return nil
	}
	return func() tea.Msg {
		if !primarySnapshotBusy.CompareAndSwap(false, true) {
			return nil
		}
		defer primarySnapshotBusy.Store(false)
		text, _ := read()
		return primarySnapshotMsg{text: text}
	}
}

// primaryAfterKey is the snapshot to take after msg: after every key but the
// ones that may cut the selection, which must still find it new.
func (m chatModel) primaryAfterKey(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok || m.primary == nil || !m.promptEditable() {
		return nil
	}
	switch k.String() {
	case "backspace", "delete", "ctrl+h":
		return nil
	}
	return m.snapshotPrimary()
}

// mouseSelectionInPrompt is the runes [start, end) of the prompt the mouse
// selected since the last key, if there are any. Either way the selection is
// seen from then on.
func (m *chatModel) mouseSelectionInPrompt() (start, end int, ok bool) {
	if m.primary == nil || m.input.Value() == "" {
		return 0, 0, false
	}
	sel, has := m.primary()
	if !has || sel == m.primarySeen {
		return 0, 0, false
	}
	m.primarySeen = sel
	lo, hi := m.promptRunesShown()
	return findSelection([]rune(m.input.Value()), sel, lo, hi, m.input.Position())
}

// promptRunesShown is the runes of the prompt on screen, [lo, hi).
func (m chatModel) promptRunesShown() (lo, hi int) {
	n := len([]rune(m.input.Value()))
	rows, cur := m.inputLayout()
	if len(rows) <= 1 || rows[len(rows)-1][1] != n {
		return 0, n // one row, or the input's own scrolling row
	}
	first, show := m.inputWindow(rows, cur)
	return rows[first][0], rows[first+show-1][1]
}

// findSelection finds sel in the runes [lo, hi) of rs, word by word, nearest
// pos when it is there more than once.
func findSelection(rs []rune, sel string, lo, hi, pos int) (start, end int, ok bool) {
	words := strings.Fields(sel)
	if len(words) > 0 {
		words[0] = strings.TrimPrefix(words[0], promptMark) // a drag that began on the ➤
		if words[0] == "" {
			words = words[1:]
		}
	}
	if len(words) == 0 || len(sel) > 4*len(string(rs))+64 {
		return 0, 0, false
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	text := string(rs[lo:hi])
	// Words apart, then words that a row's wrap may have cut in two.
	for _, gap := range []string{`\s+`, `\s*`} {
		re, err := regexp.Compile(strings.Join(quoted, gap))
		if err != nil {
			return 0, 0, false
		}
		best := -1
		for _, at := range re.FindAllStringIndex(text, -1) {
			s := lo + utf8.RuneCountInString(text[:at[0]])
			e := s + utf8.RuneCountInString(text[at[0]:at[1]])
			if best < 0 || distance(s, e, pos) < distance(start, end, pos) {
				start, end, best = s, e, s
			}
		}
		if best >= 0 {
			return start, end, true
		}
	}
	return 0, 0, false
}

// distance is how far pos is from the runes [s, e).
func distance(s, e, pos int) int {
	switch {
	case pos < s:
		return s - pos
	case pos > e:
		return pos - e
	}
	return 0
}
