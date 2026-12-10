package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// A PASTE THAT ARRIVES AS TYPING IS STILL ONE QUESTION (2026-12-10).
//
// THE DEFECT, from a user's screenshot: an article pasted into the prompt was
// sent as its first paragraph alone, and the rest never reached the model. A
// terminal with bracketed paste hands the whole paste over at once and its
// newlines are text (paste_pty_test.go). A terminal without it -- the Windows
// console, some SSH and multiplexer set-ups -- sends a paste as if it were
// typed, so the first newline is an Enter, the first paragraph is sent, and
// what follows lands in a prompt that is busy answering.
//
// THE RULE. An Enter that arrives within typedPasteGap of the key before it was
// not pressed by a person: no one lifts a finger off one key and presses Enter
// in a few milliseconds, and a terminal writing a paste delivers its next key
// in microseconds. That Enter becomes a space in the prompt, as a bracketed
// paste's newline does (the input keeps one line), and the prompt waits for an
// Enter that is pressed.
//
// WHAT IS NOT CAUGHT: a paste that ends in a newline from such a terminal
// leaves its last Enter as text too, so the user presses Enter to send it.
// That is the safe side: a question is never sent before the user has seen it.

// promptCharLimit is the most the prompt box holds. It was 4,000 until
// 2026-12-10, which a news article or a log of a few paragraphs passes: the
// rest was cut (with a notice) before the user had decided to cut anything.
// 32,000 characters is about 8,000 tokens; the daemon takes 16 MiB a request.
const promptCharLimit = 32000

// typedPasteGap is how soon after the key before it an Enter is part of a
// paste. Tests of this package that type and press Enter in the same
// microsecond set it to zero (TestMain).
var typedPasteGap = 8 * time.Millisecond

// typedPasteState is when the last two keys arrived, whatever they were.
type typedPasteState struct {
	keyAt, prevKeyAt time.Time
}

// noteAnyKey records a key's arrival. Runs for every key, before any handler.
func (m *chatModel) noteAnyKey() {
	m.typedKeys.prevKeyAt = m.typedKeys.keyAt
	m.typedKeys.keyAt = m.now()
}

// enterIsTypedPaste reports whether the Enter being handled came too close
// behind the key before it to have been pressed.
func (m chatModel) enterIsTypedPaste() bool {
	prev := m.typedKeys.prevKeyAt
	return typedPasteGap > 0 && !prev.IsZero() && m.typedKeys.keyAt.Sub(prev) < typedPasteGap
}

// typedPasteNewline puts a pasted newline into the prompt as a space at the
// cursor -- one space however many newlines are in a row -- and sends nothing.
func (m chatModel) typedPasteNewline() (tea.Model, tea.Cmd) {
	rs := []rune(m.input.Value())
	pos := min(max(m.input.Position(), 0), len(rs))
	if pos == 0 || rs[pos-1] == ' ' || (m.input.CharLimit > 0 && len(rs) >= m.input.CharLimit) {
		return m, nil
	}
	m.input.SetValue(string(rs[:pos]) + " " + string(rs[pos:]))
	m.input.SetCursor(pos + 1)
	return m, nil
}

// A WORD IS NEVER A KEY (2026-12-10, found by the real-terminal check of the
// fix above). Bubble Tea hands typed-in text over a word at a time, and a word
// is a KeyMsg whose String() is the word -- the same string a key of that name
// gives. Pasted as typing, "borrow up to ten books" lost its "up" to the
// prompt history's Up; the word "enter" would send the prompt half-pasted,
// "tab" would complete a command and "ctrl+c" would stop the turn. A person
// types one character at a time, so only a paste meets this.
//
// Such a word is marked as pasted text, which Bubble Tea itself writes as
// "[word]" so that no key binding matches it (key.go), and goes into the
// prompt like any other text.
func runesAreText(msg tea.KeyMsg) tea.KeyMsg {
	if msg.Type == tea.KeyRunes && !msg.Paste && len(msg.Runes) > 1 && keyNames[msg.String()] {
		msg.Paste = true
	}
	return msg
}

// keyNames is every name Bubble Tea gives a key that is not text.
var keyNames = func() map[string]bool {
	names := map[string]bool{}
	for t := tea.KeyType(-512); t < 128; t++ {
		if n := t.String(); n != "" && t != tea.KeyRunes {
			names[n], names["alt+"+n] = true, true
		}
	}
	return names
}()
