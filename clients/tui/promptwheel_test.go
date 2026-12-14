package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func wheel(m chatModel, b tea.MouseButton, times int) chatModel {
	for range times {
		next, _ := m.Update(tea.MouseMsg{Button: b, Action: tea.MouseActionPress})
		m = next.(chatModel)
	}
	return m
}

func inlineWithLongPrompt(t *testing.T) chatModel {
	t.Helper()
	m := newTestModel()
	m.inline.on = true
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	return typeText(next.(chatModel), longPrompt())
}

// THE WHEEL WALKS A LONG PROMPT IN AN INLINE CHAT (owner, 2026-12-14: "do the
// mouse wheel too"). Once the prompt has rows out of sight the program holds
// the mouse; the wheel walks up to the first row and back down to the last;
// and when the prompt fits again the mouse goes back to the terminal.
//
// Neuter checks: return false from wantsPromptMouse -- the capture never comes
// on; drop the wheelWalksPrompt call in handleMouse -- FIRSTWORD never shows.
func TestTheWheelWalksALongInlinePrompt(t *testing.T) {
	m := inlineWithLongPrompt(t)
	if !m.promptMouse {
		t.Fatalf("a long inline prompt with rows out of sight did not take the mouse")
	}
	rows, _ := m.inputLayout()
	m = wheel(m, tea.MouseButtonWheelUp, len(rows))
	if got := strings.Join(promptBetweenRules(t, m), "\n"); !strings.Contains(got, "FIRSTWORD") {
		t.Fatalf("the wheel did not walk up to the first row:\n%s", got)
	}
	m = wheel(m, tea.MouseButtonWheelDown, len(rows))
	if got := strings.Join(promptBetweenRules(t, m), "\n"); !strings.Contains(got, "LASTWORD") {
		t.Fatalf("the wheel did not walk back down:\n%s", got)
	}
	if m.input.Value() != longPrompt() {
		t.Fatalf("the wheel changed the prompt")
	}

	// Cut it all: it fits, and the mouse is the terminal's again.
	m = pressN(m, tea.KeyShiftHome, 1)
	m = pressN(m, tea.KeyBackspace, 1)
	if m.input.Value() != "" || m.promptMouse {
		t.Fatalf("an empty prompt still holds the mouse (value %q)", m.input.Value())
	}
}

// The commands sent are the terminal's switches, on and then off.
func TestThePromptsCaptureSendsTheSwitches(t *testing.T) {
	m := inlineWithLongPrompt(t)
	m.promptMouse = false
	var cmd tea.Cmd
	if !m.syncPromptMouse(&cmd) || cmd == nil || cmd() != tea.EnableMouseCellMotion() {
		t.Fatalf("turning the capture on did not send the terminal's enable")
	}
	m.input.SetValue("short")
	cmd = nil
	if !m.syncPromptMouse(&cmd) || cmd == nil || cmd() != tea.DisableMouse() {
		t.Fatalf("turning the capture off did not send the terminal's disable")
	}
	cmd = nil
	if m.syncPromptMouse(&cmd) || cmd != nil {
		t.Fatalf("nothing changed, yet a switch was sent")
	}
}

// Only where the terminal keeps the wheel: the full-screen chat gets it as ↑/↓
// already, and /mouse is the user's own capture, left alone.
func TestThePromptsCaptureIsOnlyForInlineWithoutMouse(t *testing.T) {
	m := newTestModel()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = typeText(next.(chatModel), longPrompt())
	if m.promptMouse {
		t.Errorf("the full-screen chat took the mouse for a long prompt")
	}

	m = inlineWithLongPrompt(t)
	next2, _ := m.handleMouseToggle() // /mouse on
	m = next2.(chatModel)
	var cmd tea.Cmd
	m.syncPromptMouse(&cmd)
	if !m.mouseCaptured || m.promptMouse {
		t.Fatalf("/mouse on: captured=%t promptMouse=%t", m.mouseCaptured, m.promptMouse)
	}
	if cmd != nil {
		t.Errorf("/mouse on: the prompt sent a switch over the user's capture")
	}
	next2, _ = m.handleMouseToggle() // /mouse off, the long prompt still there
	m = next2.(chatModel)
	cmd = nil
	if !m.syncPromptMouse(&cmd) || !m.promptMouse || cmd == nil {
		t.Fatalf("/mouse off with a long prompt: the wheel did not come back to the prompt")
	}
}
