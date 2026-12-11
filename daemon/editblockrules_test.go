package main

import (
	"strings"
	"testing"
	"time"
)

// menuOf is a menu of the named (qualified) tools.
func menuOf(names ...string) []toolSpec {
	menu := make([]toolSpec, 0, len(names))
	for _, n := range names {
		menu = append(menu, toolSpec{Type: "function", Function: toolSpecFunction{Name: n}})
	}
	return menu
}

// An agent turn that can call propose_edit is not taught the SEARCH/REPLACE
// blocks of a plain answer (promptrules.go); one that cannot keeps them. Every
// one of the four paragraphs is found in the built-in prompt, so a reworded
// opening cannot quietly keep a paragraph in.
func TestTheEditBlockFormatGoesOnlyWhenTheEditToolIsNotOffered(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	builtin := &Server{systemPrompt: defaultSystemPrompt}
	turn := func() []chatMessage {
		return []chatMessage{{Role: "system", Content: defaultSystemPrompt}, {Role: "user", Content: "fix the build"}}
	}
	paragraphs, _ := promptParagraphs(defaultSystemPrompt)
	for _, opening := range editBlockRuleOpenings {
		found := 0
		for _, p := range paragraphs {
			if strings.HasPrefix(p, opening) {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("%d paragraphs of the built-in prompt open with %q, want 1", found, opening)
		}
	}

	edit := menuOf(mcpBuiltinQualified("read_file"), mcpBuiltinQualified(builtinProposeEditName))
	with, _ := builtin.turnContext(turn(), edit, now)
	readOnly, _ := builtin.turnContext(turn(), menuOf(mcpBuiltinQualified("read_file")), now)
	for _, opening := range editBlockRuleOpenings {
		if strings.Contains(with[0].Content, opening) {
			t.Errorf("with propose_edit offered, the edit-block paragraph %q was sent", opening)
		}
		// Positive control: without the tool the same paragraphs are sent.
		if !strings.Contains(readOnly[0].Content, opening) {
			t.Errorf("with no edit tool, the edit-block paragraph %q was left out", opening)
		}
	}
	// The built-in prompt is an embedded file, so on a Windows checkout
	// (core.autocrlf) it arrives with CRLF: compare its words, not its line ends.
	if !strings.HasPrefix(strings.ReplaceAll(with[0].Content, "\r\n", "\n"), "You are Mochiii, an AI coding assistant.\n\nIf the user asks a question") {
		t.Errorf("what is left does not join up:\n%.200s", with[0].Content)
	}
	if saved := len(readOnly[0].Content) - len(with[0].Content); saved < 1100 {
		t.Errorf("leaving the format out saved %d characters, want about 1,200", saved)
	}

	// CRLF checkouts too (promptParagraphs reads the separator from the text).
	// Built from the LF form, so a prompt that is already CRLF does not become
	// "\r\r\n" here; and the LF form is checked as well, whichever one this
	// checkout embedded.
	lf := strings.ReplaceAll(defaultSystemPrompt, "\r\n", "\n")
	for name, prompt := range map[string]string{"LF": lf, "CRLF": strings.ReplaceAll(lf, "\n", "\r\n")} {
		if got := withoutEditBlockFormat(prompt); strings.Contains(got, "<<<<<<< SEARCH") {
			t.Errorf("on a %s checkout the edit-block format was still sent", name)
		}
	}

	// An operator's own prompt is sent as written, and the caller's slice is
	// never changed.
	custom := &Server{systemPrompt: "Be brief.\n\n" + editBlockRuleOpenings[0] + ".\n"}
	own, _ := custom.turnContext([]chatMessage{{Role: "system", Content: custom.systemPrompt}}, edit, now)
	if !strings.HasPrefix(own[0].Content, custom.systemPrompt) {
		t.Error("an operator's own system prompt was shortened")
	}
	in := turn()
	_, _ = builtin.turnContext(in, edit, now)
	if in[0].Content != defaultSystemPrompt {
		t.Error("turnContext changed the caller's system message")
	}
}
