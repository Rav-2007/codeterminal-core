package main

import (
	"fmt"
	"testing"

	"mochiii/protocol"
)

// 2026-12-02: the history budget scales with the model's context window, so a
// large-window model keeps far more of the conversation before the oldest is
// folded -- the "ideal size as Claude Code" the owner asked for, where a fixed
// twelve-message cap folded a million-token model after six exchanges. Small,
// mid and unknown windows are unchanged.
func TestHistoryBudgetScalesWithTheWindow(t *testing.T) {
	cases := []struct {
		name       string
		window     int
		wantBytes  int
		wantTurns  int
		scalesPast bool // true when the window lifts the budget above the floor
	}{
		{"unknown window keeps the fixed cap", 0, maxHistoryBytes, maxHistoryTurns, false},
		{"tiny window stays at the floor", 8_000, maxHistoryBytes, maxHistoryTurns, false},
		{"a window at the floor boundary", maxHistoryBytes / localCharsPerToken, maxHistoryBytes, maxHistoryTurns, false},
		{"large window keeps a share of itself", 1_024_000, int(float64(1_024_000) * localCharsPerToken * foldKeepFraction), maxHistoryTurnsCeiling, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := historyBytesBudget(tc.window); got != tc.wantBytes {
				t.Errorf("historyBytesBudget(%d) = %d, want %d", tc.window, got, tc.wantBytes)
			}
			if got := historyTurnsBudget(tc.window); got != tc.wantTurns {
				t.Errorf("historyTurnsBudget(%d) = %d, want %d", tc.window, got, tc.wantTurns)
			}
			// Never below today's behaviour.
			if historyBytesBudget(tc.window) < maxHistoryBytes {
				t.Errorf("budget fell below the %d floor", maxHistoryBytes)
			}
			if tc.scalesPast && historyBytesBudget(tc.window) <= maxHistoryBytes {
				t.Error("a large window did not lift the budget above the floor")
			}
		})
	}
}

// A chat that the fixed twelve-turn cap would fold is kept whole for a large
// window: prepareHistoryWithin against the window budget does not cut it.
func TestLargeWindowKeepsAChatTheFixedCapWouldFold(t *testing.T) {
	const total = maxHistoryTurns + 20 // 32 turns: well past the fixed cap
	turns := make([]protocol.Turn, total)
	for i := range turns {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		turns[i] = protocol.Turn{Role: role, Content: fmt.Sprintf("turn-%d", i)}
	}

	// The fixed cap folds it.
	if o := prepareHistory(turns, false); !o.Truncated {
		t.Fatal("the fixed cap did not truncate a 32-turn chat")
	}

	// A large window keeps all of it.
	window := 1_024_000
	o := prepareHistoryWithin(turns, false, historyTurnsBudget(window), historyBytesBudget(window))
	if o.Truncated {
		t.Fatalf("a large-window budget still folded a 32-turn chat (kept %d of %d)", o.KeptTurns, total)
	}
	if o.KeptTurns != total {
		t.Fatalf("KeptTurns = %d, want all %d", o.KeptTurns, total)
	}
}

// The turn ceiling still bounds a very long chat, so the request cannot grow
// without limit even on a huge window.
func TestLargeWindowStillFoldsPastTheCeiling(t *testing.T) {
	total := maxHistoryTurnsCeiling + 12
	turns := make([]protocol.Turn, total)
	for i := range turns {
		turns[i] = protocol.Turn{Role: "user", Content: fmt.Sprintf("t%d", i)}
	}
	window := 1_024_000
	o := prepareHistoryWithin(turns, false, historyTurnsBudget(window), historyBytesBudget(window))
	if !o.Truncated {
		t.Fatal("a chat past the turn ceiling was not folded even on a huge window")
	}
	if o.KeptTurns > maxHistoryTurnsCeiling {
		t.Errorf("KeptTurns = %d, want <= the %d ceiling", o.KeptTurns, maxHistoryTurnsCeiling)
	}
}
