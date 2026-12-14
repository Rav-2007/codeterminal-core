package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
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

// promptWordAt is the screen cell where word starts in the prompt as drawn.
func promptWordAt(t *testing.T, m chatModel, word string) (x, y int) {
	t.Helper()
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	for i, l := range lines {
		if at := strings.Index(l, word); at >= 0 {
			return runewidth.StringWidth(l[:at]), m.height - len(lines) + i
		}
	}
	t.Fatalf("%q is not on screen", word)
	return 0, 0
}

func mouse(m chatModel, a tea.MouseAction, b tea.MouseButton, x, y int) chatModel {
	next, _ := m.Update(tea.MouseMsg{X: x, Y: y, Action: a, Button: b})
	return next.(chatModel)
}

// A DRAG SELECTS IN A LONG PROMPT (owner, 2026-12-14: "the mouse selection
// isn't working"): press on a word, drag to its end, let go, backspace -- the
// word is gone and nothing else. On the welcome screen too, where the prompt
// sits in the middle of the window, not at its bottom.
//
// Neuter check: drop the promptMouseSelect call in handleMouse -- the drag
// selects nothing and backspace takes one character.
func TestADragSelectsInALongPrompt(t *testing.T) {
	for _, welcome := range []bool{false, true} {
		m := inlineWithLongPrompt(t)
		if welcome {
			m.inline.welcome, m.inline.welcomeTurns = true, len(m.turns)
			if !m.welcoming() {
				t.Fatalf("could not reach the welcome screen")
			}
		}
		rows, _ := m.inputLayout()
		m = pressN(m, tea.KeyUp, len(rows)) // FIRSTWORD on screen
		x, y := promptWordAt(t, m, "FIRSTWORD")
		m = mouse(m, tea.MouseActionPress, tea.MouseButtonLeft, x, y)
		m = mouse(m, tea.MouseActionMotion, tea.MouseButtonLeft, x+len("FIRSTWORD"), y)
		m = mouse(m, tea.MouseActionRelease, tea.MouseButtonNone, x+len("FIRSTWORD"), y)
		if s, e, ok := m.selRange(); !ok || s != 0 || e != len("FIRSTWORD") {
			t.Fatalf("welcome=%t: the drag selected [%d,%d) ok=%t", welcome, s, e, ok)
		}
		m = pressN(m, tea.KeyBackspace, 1)
		if want := strings.TrimPrefix(longPrompt(), "FIRSTWORD"); m.input.Value() != want {
			t.Fatalf("welcome=%t: backspace after the drag left %q…", welcome, m.input.Value()[:30])
		}
	}
}

// A click puts the cursor where it is and selects nothing; a drag past the
// top of the rows shown scrolls the prompt up under it, a row at a time.
func TestAClickPlacesTheCursorAndADragScrolls(t *testing.T) {
	m := inlineWithLongPrompt(t)
	x, y := promptWordAt(t, m, "LASTWORD")
	m = mouse(m, tea.MouseActionPress, tea.MouseButtonLeft, x, y)
	m = mouse(m, tea.MouseActionRelease, tea.MouseButtonNone, x, y)
	if _, _, ok := m.selRange(); ok {
		t.Fatalf("a click selected something")
	}
	if want := len([]rune(longPrompt())) - len("LASTWORD"); m.input.Position() != want {
		t.Fatalf("the click put the cursor at %d, want %d", m.input.Position(), want)
	}

	above, _ := m.inputHiddenRows()
	m = mouse(m, tea.MouseActionPress, tea.MouseButtonLeft, x, y)
	for range above + 8 {
		m = mouse(m, tea.MouseActionMotion, tea.MouseButtonLeft, x, 0) // the top of the window
	}
	m = mouse(m, tea.MouseActionRelease, tea.MouseButtonNone, x, 0)
	if s, _, ok := m.selRange(); !ok || s != 0 {
		t.Fatalf("dragging above the prompt did not select up to its start (start %d, ok=%t)", s, ok)
	}
	if got := strings.Join(promptBetweenRules(t, m), "\n"); !strings.Contains(got, "FIRSTWORD") {
		t.Fatalf("the prompt did not scroll up under the drag:\n%s", got)
	}
}

// A press outside the prompt is not the prompt's, and lets go of a selection.
func TestAPressOutsideThePromptIsNotItsOwn(t *testing.T) {
	m := inlineWithLongPrompt(t)
	m = pressN(m, tea.KeyShiftLeft, 3)
	m = mouse(m, tea.MouseActionPress, tea.MouseButtonLeft, 0, 0)
	if m.promptDrag {
		t.Fatalf("a press at the top of the window started a drag in the prompt")
	}
	if _, _, ok := m.selRange(); ok {
		t.Errorf("a press outside the prompt kept its selection")
	}
}
