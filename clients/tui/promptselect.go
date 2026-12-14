package tui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// A LONG PROMPT CAN BE WALKED THROUGH AND CUT INTO (owner, 2026-12-14: "when i
// paste the long prompt, i can't scroll up or scroll down to see the prompt ...
// i can use the mouse to select but i can't remove the prompt using backspace").
//
// Two gaps, one cause each:
//
//   - Only the rows around the cursor are drawn (promptinput.go), and nothing
//     moved the cursor between rows: ↑/↓ scrolled the chat, and the wheel of an
//     inline chat scrolls the terminal's scrollback, where the prompt is not.
//     Now ↑/↓ move the cursor a row up or down while the prompt has rows to go
//     to, and the rules say how many rows are out of sight.
//
//   - A drag selects in the TERMINAL, not here: with mouse capture off
//     (ADR-001, the owner's choice) the program is never told a selection
//     exists, so backspace could only delete the one character before the
//     cursor. Reading the selection back would need a clipboard helper, and the
//     owner wants none installed. So the prompt has a selection of its own,
//     made with the keyboard: shift+arrows (ctrl+shift for words, shift+home/end
//     to an end), drawn highlighted; backspace or delete removes it, and typing
//     or pasting replaces it.
//
// NOT WITH THE MOUSE, BY THE OWNER'S CHOICE (2026-12-14). A wheel and a drag
// that select in the prompt were built: they need the program to hold the
// mouse, and while it does a plain drag no longer selects for the terminal. In
// the owner's terminal that selection is the ONLY way to the clipboard (VTE
// ignores OSC 52, and no clipboard program is installed), so text selected by
// the program could never be copied. Asked to choose, the owner said a drag
// always copies -- "all prompt and anything inside must be copiable". So the
// mouse stays the terminal's (ADR-001), and the prompt is walked and cut from
// the keyboard -- and backspace also removes a drag's selection, read back
// from the terminal without taking the mouse (primarycut.go).
//
// The text input still owns the text and the cursor; this file only moves the
// cursor and cuts ranges out of the value.

// promptSelection is the keyboard selection: from anchor to the cursor.
type promptSelection struct {
	on     bool
	anchor int // a rune index into the input's value
}

var promptSelectStyle = lipgloss.NewStyle().Reverse(true)

// promptEditable reports whether keys are going to the ordinary prompt with
// visible text in it: not a hidden key being pasted, not a question in its place.
func (m chatModel) promptEditable() bool {
	return m.promptLive() && m.input.Focused() && m.input.EchoMode == textinput.EchoNormal && m.inputShown()
}

// selRange is the selected runes [start, end), if anything is selected.
func (m chatModel) selRange() (start, end int, ok bool) {
	if !m.promptSel.on {
		return 0, 0, false
	}
	n := len([]rune(m.input.Value()))
	a := min(max(m.promptSel.anchor, 0), n)
	p := min(max(m.input.Position(), 0), n)
	if a == p {
		return 0, 0, false
	}
	return min(a, p), max(a, p), true
}

// handlePromptEditKey takes the keys that walk or cut a prompt. done means the
// key was used up; otherwise it goes on to the ordinary key handling, after a
// selection it replaces has been cut.
func (m chatModel) handlePromptEditKey(msg tea.KeyMsg) (chatModel, bool) {
	if !m.promptEditable() {
		m.promptSel.on = false
		return m, false
	}
	k := msg.String()
	switch k {
	case "shift+left", "shift+right", "shift+up", "shift+down",
		"shift+home", "shift+end", "ctrl+shift+home", "ctrl+shift+end",
		"ctrl+shift+left", "ctrl+shift+right":
		if !m.promptSel.on {
			m.promptSel = promptSelection{on: true, anchor: m.input.Position()}
		}
		m.input.SetCursor(m.cursorAfter(k))
		return m, true
	}

	if start, end, ok := m.selRange(); ok {
		switch {
		case k == "backspace" || k == "delete" || k == "ctrl+h" || k == "ctrl+d":
			m.cutPrompt(start, end)
			return m, true
		case k == "esc":
			m.promptSel.on = false
			return m, true
		case msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace || k == "ctrl+v":
			m.cutPrompt(start, end) // what is typed or pasted goes in its place
			return m, false
		}
	}
	m.promptSel.on = false

	if k == "backspace" || k == "delete" || k == "ctrl+h" {
		// What the mouse selected in the prompt since the last key (primarycut.go).
		if start, end, ok := m.mouseSelectionInPrompt(); ok {
			m.cutPrompt(start, end)
			return m, true
		}
	}

	if k == "up" || k == "down" {
		rows, cur := m.inputLayout()
		if len(rows) > 1 && len(m.slashMatches()) == 0 {
			if k == "up" && cur > 0 {
				m.input.SetCursor(m.cursorOnRow(rows, cur, cur-1))
				return m, true
			}
			if k == "down" && cur < len(rows)-1 {
				m.input.SetCursor(m.cursorOnRow(rows, cur, cur+1))
				return m, true
			}
		}
		// At the first or last row the key scrolls the chat, as before.
	}
	return m, false
}

// cutPrompt removes runes [start, end) and leaves the cursor where they were.
func (m *chatModel) cutPrompt(start, end int) {
	rs := []rune(m.input.Value())
	m.input.SetValue(string(rs[:start]) + string(rs[end:]))
	m.input.SetCursor(start)
	m.promptSel.on = false
}

// cursorAfter is where a selecting key moves the cursor.
func (m chatModel) cursorAfter(k string) int {
	rs := []rune(m.input.Value())
	p := min(max(m.input.Position(), 0), len(rs))
	switch k {
	case "shift+left":
		return max(p-1, 0)
	case "shift+right":
		return min(p+1, len(rs))
	case "shift+home", "ctrl+shift+home":
		return 0
	case "shift+end", "ctrl+shift+end":
		return len(rs)
	case "ctrl+shift+left":
		for p > 0 && unicode.IsSpace(rs[p-1]) {
			p--
		}
		for p > 0 && !unicode.IsSpace(rs[p-1]) {
			p--
		}
		return p
	case "ctrl+shift+right":
		for p < len(rs) && unicode.IsSpace(rs[p]) {
			p++
		}
		for p < len(rs) && !unicode.IsSpace(rs[p]) {
			p++
		}
		return p
	}
	rows, cur := m.inputLayout() // shift+up, shift+down
	switch {
	case k == "shift+up" && cur > 0:
		return m.cursorOnRow(rows, cur, cur-1)
	case k == "shift+up":
		return 0
	case k == "shift+down" && cur < len(rows)-1:
		return m.cursorOnRow(rows, cur, cur+1)
	default:
		return len(rs)
	}
}

// cursorOnRow is the position on row `to` in the column the cursor has on row
// `from`, or the row's end when it is shorter.
func (m chatModel) cursorOnRow(rows [][2]int, from, to int) int {
	rs := []rune(m.input.Value())
	p := min(max(m.input.Position(), 0), len(rs))
	col := runewidth.StringWidth(string(rs[min(rows[from][0], p):p]))
	r := rows[to]
	w := 0
	for i := r[0]; i < r[1]; i++ {
		cw := runewidth.RuneWidth(rs[i])
		if w+cw > col {
			return i
		}
		w += cw
	}
	// The end of a row that is not the last is the next row's start, so the
	// cursor stops on the row's last character instead.
	if to < len(rows)-1 && r[1] > r[0] {
		return r[1] - 1
	}
	return r[1]
}

// inputWindow is which of the prompt's rows are drawn: from first, show many.
func (m chatModel) inputWindow(rows [][2]int, cur int) (first, show int) {
	show = min(m.inputRowsMax(), len(rows))
	if len(rows) > show {
		first = min(max(cur-show+1, 0), len(rows)-show)
	}
	return first, show
}

// inputHiddenRows is how many of the prompt's rows are out of sight, above
// and below the ones drawn.
func (m chatModel) inputHiddenRows() (above, below int) {
	rows, cur := m.inputLayout()
	if len(rows) <= 1 {
		return 0, 0
	}
	first, show := m.inputWindow(rows, cur)
	return first, len(rows) - first - show
}

// promptBoxInput is the prompt between its rules, and on a rule the count of
// rows out of sight on that side, so a long prompt says there is more of it.
func (m chatModel) promptBoxInput() string {
	box := m.promptBox(m.inputView())
	above, below := m.inputHiddenRows()
	if !m.promptBoxed() || above+below == 0 {
		return box
	}
	lines := strings.Split(box, "\n")
	w := m.promptWidth()
	if above > 0 {
		lines[0] = m.labeledRule(w, fmt.Sprintf("↑ %d more row%s", above, plural(above)))
	}
	if below > 0 {
		lines[len(lines)-1] = m.labeledRule(w, fmt.Sprintf("↓ %d more row%s", below, plural(below)))
	}
	return strings.Join(lines, "\n")
}

// labeledRule is a rule w columns wide with label near its right end, or the
// plain rule when the label does not fit.
func (m chatModel) labeledRule(w int, label string) string {
	rule := m.promptRuleFor()
	label = " " + label + " "
	lw := runewidth.StringWidth(label)
	if lw+4 > w {
		return rule.Render(strings.Repeat(promptRule, w))
	}
	return rule.Render(strings.Repeat(promptRule, w-lw-2)) + helpStyle.Render(label) + rule.Render(strings.Repeat(promptRule, 2))
}
