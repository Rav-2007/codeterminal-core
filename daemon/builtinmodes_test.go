package main

import (
	"slices"
	"strings"
	"testing"

	"mochiii/daemon/mcp"
)

// EVERY MODE'S BUILT-INS, for the guards that say "every built-in" (2026-12-09).
//
// Those guards built an ordinary turn's list and nothing else. A tool only a
// long task is offered -- record_finding, finish_task, git_history,
// checkpoint, rename_symbol, investigate, update_tasks, and recall since
// 2026-12-09 -- was therefore never walked by them, although the model calls
// each with arguments it chooses. everyBuiltin is the union over every mode a
// turn can be in, so a tool offered in one mode only is walked all the same.

// everyTurnMode is every mode a turn can be in: the ordinary turn ("") and each
// mode normalizeMode accepts, read from its own refusal, which names them all.
// A mode added there is walked by every guard below without anyone remembering
// to add it. What this cannot see: a mode added to normalizeMode's switch but
// not to its message.
func everyTurnMode(t *testing.T) []string {
	t.Helper()
	_, err := normalizeMode("\x00not a mode")
	if err == nil {
		t.Fatal("normalizeMode accepted a mode that is not one, so the modes cannot be read from its refusal")
	}
	msg := err.Error()
	_, list, ok := strings.Cut(msg, "want one of: ")
	if ok {
		list, _, ok = strings.Cut(list, ")")
	}
	if !ok {
		t.Fatalf("normalizeMode's refusal no longer lists the modes, so they cannot be read from it: %q", msg)
	}
	modes := []string{""}
	for _, m := range strings.Split(list, ",") {
		m = strings.TrimSpace(m)
		if got, err := normalizeMode(m); err != nil || got != m {
			t.Fatalf("normalizeMode's refusal names %q, which it does not accept as written", m)
		}
		modes = append(modes, m)
	}
	// Twelve named and the ordinary turn on 2026-12-09.
	if len(modes) < 10 {
		t.Fatalf("vacuity floor: read only %d modes from normalizeMode's refusal %q", len(modes), msg)
	}
	return modes
}

// everyBuiltin is every built-in some turn registers: each mode's list, merged,
// with a saved task in the workspace so recall is among them. One entry per
// tool name and handler, in the order the modes first register them.
func everyBuiltin(t *testing.T, s *Server) []mcp.Builtin {
	t.Helper()
	withASavedTask(t, s.workspace)
	seen := map[string]bool{}
	var tools []mcp.Builtin
	for _, mode := range everyTurnMode(t) {
		for _, b := range s.builtinTools(&proposalSink{}, mode) {
			key := b.Tool.Name + "\x00" + handlerFuncName(b.Handler)
			if !seen[key] {
				seen[key] = true
				tools = append(tools, b)
			}
		}
	}
	return tools
}

// builtinModeFor is the first mode whose turn registers name: "" for an
// ordinary turn's tools, a long task for recall and the long-task tools. It is
// "" too when no mode registers name, so a lookup then fails on the name.
// recall needs a saved task in s.workspace to be registered (recall.go).
func builtinModeFor(t *testing.T, s *Server, name string) string {
	t.Helper()
	for _, mode := range everyTurnMode(t) {
		for _, b := range s.builtinTools(&proposalSink{}, mode) {
			if b.Tool.Name == name {
				return mode
			}
		}
	}
	return ""
}

// THE UNION IS WHAT IT SAYS: it holds every mode's tools, and more than an
// ordinary turn's, or the guards that use it walk no more than they did.
func TestEveryBuiltinIsEveryModesBuiltins(t *testing.T) {
	s := builtinTestServer(t)
	var names []string
	for _, b := range everyBuiltin(t, s) {
		names = append(names, b.Tool.Name)
	}
	for _, mode := range everyTurnMode(t) {
		for _, b := range s.builtinTools(&proposalSink{}, mode) {
			if !slices.Contains(names, b.Tool.Name) {
				t.Errorf("mode %q registers %q, which everyBuiltin leaves out", mode, b.Tool.Name)
			}
		}
	}
	ordinary := s.builtinTools(&proposalSink{}, "")
	if len(names) <= len(ordinary) {
		t.Errorf("everyBuiltin holds %d tools and an ordinary turn %d: the long-task tools are missing, "+
			"so the guards that use it walk only an ordinary turn again", len(names), len(ordinary))
	}
	for _, long := range []string{builtinRecallName, "finish_task", "checkpoint"} {
		if !slices.Contains(names, long) {
			t.Errorf("everyBuiltin leaves out %q, a long task's tool", long)
		}
	}
}
