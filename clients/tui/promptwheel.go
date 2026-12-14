package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// THE WHEEL WALKS A LONG PROMPT TOO (owner, 2026-12-14: "do the mouse wheel
// too"). In an inline chat the wheel belongs to the terminal: it scrolls the
// scrollback, and the program hears nothing (main.go, ADR-001). ↑/↓ walk a long
// prompt (promptselect.go), but the hand on the mouse reached for the wheel.
//
// So while a long prompt has rows out of sight, and only then, the program
// asks the terminal for mouse reports, and a wheel turn moves the prompt's
// cursor a row. The moment the prompt fits again -- sent, cut down, or a
// question in its place -- the mouse goes back to the terminal.
//
// THE TRADE, KEPT AS SMALL AS IT CAN BE: while it lasts, the wheel does not
// scroll the chat's scrollback, and a plain drag selects in the prompt only
// (below); shift+drag is still the terminal's selection, in the terminals checked. Outside a long prompt nothing changed.
// The full-screen chat needs none of this: there the terminal sends the wheel
// as ↑/↓ already, which walk the prompt. /mouse, the user's own capture, is
// left alone.

// wantsPromptMouse reports whether the wheel should come to the prompt now.
func (m chatModel) wantsPromptMouse() bool {
	if !m.inline.on || m.mouseCaptured || !m.promptEditable() {
		return false
	}
	above, below := m.inputHiddenRows()
	return above+below > 0
}

// syncPromptMouse turns the prompt's capture on or off to match, after every
// message (afterUpdate), and reports whether it changed anything.
func (m *chatModel) syncPromptMouse(cmd *tea.Cmd) bool {
	want := m.wantsPromptMouse()
	if want == m.promptMouse {
		return false
	}
	m.promptMouse = want
	turn := tea.DisableMouse
	if want {
		turn = tea.EnableMouseCellMotion
	}
	// After what update asked for, in order: /mouse may have just sent its own.
	if *cmd == nil {
		*cmd = turn
	} else {
		*cmd = tea.Sequence(*cmd, turn)
	}
	return true
}

// wheelWalksPrompt moves a long prompt's cursor a row for a wheel turn, and
// reports whether it did; a prompt with no row that way leaves the turn to the
// chat.
func (m *chatModel) wheelWalksPrompt(msg tea.MouseMsg) bool {
	if msg.Action != tea.MouseActionPress {
		return false
	}
	var key tea.KeyType
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		key = tea.KeyUp
	case tea.MouseButtonWheelDown:
		key = tea.KeyDown
	default:
		return false
	}
	next, walked := m.handlePromptEditKey(tea.KeyMsg{Type: key})
	if walked {
		*m = next
	}
	return walked
}

// A DRAG SELECTS IN A LONG PROMPT TOO (owner, 2026-12-14, trying the wheel:
// "the mouse selection isn't working"). While the program holds the mouse the
// terminal cannot select, so a drag did nothing at all. Now a press in the
// prompt puts the cursor there, a drag selects to where the pointer is --
// scrolling the prompt a row at a time when it goes past the rows shown -- and
// backspace removes what is selected, as with shift and the arrows.
//
// The prompt's place on the screen is read from the screen as drawn: its two
// rules are the last two on it, and the program's lines end on the window's
// last row (composeScreen keeps the prompt at the bottom; the welcome screen
// and the full-screen chat are the window's height).

// promptMouseSelect takes a press, drag and release in the prompt, and
// reports whether it took msg.
func (m *chatModel) promptMouseSelect(msg tea.MouseMsg) bool {
	if !m.promptEditable() {
		m.promptDrag = false
		return false
	}
	switch {
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		at, inside := m.promptAt(msg.X, msg.Y, false)
		if !inside {
			m.promptSel.on = false
			return false
		}
		m.input.SetCursor(at)
		m.promptSel = promptSelection{on: true, anchor: at}
		m.promptDrag = true
		return true
	case msg.Action == tea.MouseActionMotion && m.promptDrag:
		if at, ok := m.promptAt(msg.X, msg.Y, true); ok {
			m.input.SetCursor(at)
		}
		return true
	case msg.Action == tea.MouseActionRelease && m.promptDrag:
		m.promptDrag = false
		if _, _, ok := m.selRange(); !ok {
			m.promptSel.on = false // a click: the cursor moved, nothing is selected
		}
		return true
	}
	return false
}

// promptAt is the position in the prompt's value under the screen cell (x, y),
// and whether the cell is on the prompt's text. dragging lets the cell be
// outside it: the nearest position is given, a row past the rows shown when
// the pointer is above or below them, so the prompt scrolls under the drag.
func (m chatModel) promptAt(x, y int, dragging bool) (int, bool) {
	rows, cur := m.inputLayout()
	rs := []rune(m.input.Value())
	if len(rs) == 0 || rows[len(rows)-1][1] != len(rs) { // empty, or not drawn in rows (promptinput.go)
		return 0, false
	}
	first, show := m.inputWindow(rows, cur)
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	var at []int
	col := 0
	for i := len(lines) - 1; i >= 0 && len(at) < 2; i-- {
		if c, ok := ruleStart(lines[i], m.promptWidth()); ok {
			at, col = append(at, i), c
		}
	}
	if len(at) < 2 || at[0]-at[1]-1 != show {
		return 0, false // not the prompt as this model draws it
	}
	topRow := m.height - len(lines) + at[1] + 1 // the screen row of the first row shown
	ri := first + (y - topRow)
	inside := y >= topRow && y < topRow+show && x >= col && x < col+m.promptWidth()
	if !inside && !dragging {
		return 0, false
	}
	ri = min(max(ri, first-1), first+show) // a row at a time past the rows shown
	ri = min(max(ri, 0), len(rows)-1)
	r := rows[ri]
	c := x - col - runewidth.StringWidth(m.input.Prompt)
	if y < topRow {
		c = 0
	} else if y >= topRow+show {
		c = m.promptWidth()
	}
	i, w := r[0], 0
	for i < r[1] {
		cw := runewidth.RuneWidth(rs[i])
		if w+cw > c {
			break
		}
		w += cw
		i++
	}
	// The end of a row that is not the last is the next row's start: a click
	// there stays on this row; a drag may take the row's last space too.
	if i == r[1] && ri < len(rows)-1 && !dragging && i > r[0] {
		i--
	}
	return i, true
}

// ruleStart reports whether a screen line (without escapes) is one of the
// prompt's rules, width columns of rule with perhaps a count of hidden rows
// near its end (promptselect.go), and the column it starts at.
func ruleStart(line string, width int) (int, bool) {
	at := strings.Index(line, strings.Repeat(promptRule, 4))
	if at < 0 {
		return 0, false
	}
	rest := strings.TrimRight(line[at:], " ")
	if runewidth.StringWidth(rest) != width || !strings.HasSuffix(rest, promptRule) {
		return 0, false
	}
	if strings.Trim(rest, promptRule) != "" && !strings.Contains(rest, " more row") {
		return 0, false
	}
	return runewidth.StringWidth(line[:at]), true
}
