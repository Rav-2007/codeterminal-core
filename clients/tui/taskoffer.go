package tui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"mochiii/protocol"
)

// A LONG TASK CUT OFF, SAID AT LAUNCH (2026-12-10, docs/RESUME_OFFER.md;
// daemon/taskoffer.go decides, protocol/taskoffer.go carries it).
//
// The daemon reports the workspace's latest long task when a crash, a restart
// or a closed terminal cut it off, on the handshake of the one connection this
// client opens at launch (main.go declares protocol.CapTaskOffer there and
// nowhere else). It is said as one line with the three commands, never asked
// as a question: the prompt is the user's the moment the client opens.

// taskOfferGoalRunes bounds the goal quoted in the line.
const taskOfferGoalRunes = 80

// taskModeShape is a mode the line may print as a command: the daemon's own
// long-task modes are single lowercase words.
var taskModeShape = regexp.MustCompile(`^[a-z]{1,16}$`)

// noteTaskOffer adds the launch line for a task that was cut off, if any.
func (m *chatModel) noteTaskOffer(o *protocol.TaskOffer, now time.Time) {
	if note := taskOfferNote(o, now); note != "" {
		m.appendTurn(turn{role: roleSystem, text: note})
	}
}

// taskOfferNote is the line for a task that was cut off; "" for none.
func taskOfferNote(o *protocol.TaskOffer, now time.Time) string {
	if o == nil || o.ID == "" {
		return ""
	}
	command := "long"
	if taskModeShape.MatchString(o.Mode) {
		command = "/" + o.Mode
	}
	var s strings.Builder
	s.WriteString("↻ Your " + command + " task")
	// The goal is the user's own words, read back from a file: sanitised like
	// any other text that reaches the terminal, and kept to one line.
	if goal := oneLineGoal(o.Goal); goal != "" {
		s.WriteString(" \"" + goal + "\"")
	}
	when := chatWhen(protocol.HistoryEntry{Ended: o.Updated.Format(time.RFC3339)}, now)
	if o.Interrupted {
		s.WriteString(" was interrupted " + when + " when Mochiii stopped")
	} else {
		s.WriteString(" stopped " + when + " before it finished")
	}
	segments := fmt.Sprintf("%d segments", o.Segments)
	if o.Segments == 1 {
		segments = "1 segment"
	}
	s.WriteString(" · " + segments)
	if o.USD > 0 {
		fmt.Fprintf(&s, " · $%.2f", o.USD)
	}
	switch {
	case o.FilesChanged == 1:
		s.WriteString(" · 1 file changed")
	case o.FilesChanged > 1:
		fmt.Fprintf(&s, " · %d files changed", o.FilesChanged)
	}
	s.WriteString("\n  /task resume carries on · /task review shows its changes · /task discard drops it")
	return s.String()
}

// oneLineGoal is a goal sanitised, with its whitespace run together and its
// length bounded, so it fits the line it is quoted in.
func oneLineGoal(goal string) string {
	goal = strings.Join(strings.Fields(sanitizeText(goal)), " ")
	if r := []rune(goal); len(r) > taskOfferGoalRunes {
		goal = string(r[:taskOfferGoalRunes-1]) + "…"
	}
	return goal
}
