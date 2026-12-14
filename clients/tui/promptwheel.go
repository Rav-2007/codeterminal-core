package tui

import (
	tea "github.com/charmbracelet/bubbletea"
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
// scroll the chat's scrollback and a plain drag does not select (shift+drag
// still does, in the terminals checked). Outside a long prompt nothing changed.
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
