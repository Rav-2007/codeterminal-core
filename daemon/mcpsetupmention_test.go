package main

import (
	"context"
	"strings"
	"testing"

	"mochiii/protocol"
)

// The how-to of adding a server is sent in the terminal app only when the
// conversation is about adding one (mcpplaces.go); the one-line pointer to
// /mcp is sent always.
func TestTheServerHowToGoesOnlyWhenTheConversationAsksAboutOne(t *testing.T) {
	for _, q := range []string{
		`{"mcpServers": {"figma": {"url": "https://mcp.figma.com/mcp"}}}`,
		`{"servers": {"github": {"type": "http", "url": "https://api.githubcopilot.com/mcp/"}}}`,
		`"command": "npx", "args": ["-y", "@supabase/mcp-server-supabase"]`,
		"which MCP servers do you have?",
		"can you add the figma server for me",
		"how do I connect a server to mochiii",
		"set up the linear server",
		"is there a connector for notion",
	} {
		if !mentionsMCPSetup([]chatMessage{{Role: "user", Content: q}}) {
			t.Errorf("%q was not taken as asking about a server", q)
		}
	}
	for _, q := range []string{
		"fix the failing test in mathx",
		"start the dev server and check the port",
		"why does the HTTP server return 502?",
		"rename LoadUser to FetchUser across the repo",
		"summarize this paragraph",
	} {
		if mentionsMCPSetup([]chatMessage{{Role: "user", Content: q}}) {
			t.Errorf("%q was taken as asking about a server", q)
		}
	}
	// Only what the user wrote counts: the system message talks about MCP
	// on every turn.
	if mentionsMCPSetup([]chatMessage{{Role: "system", Content: "MCP servers: none added."}, {Role: "assistant", Content: "mcp"}}) {
		t.Error("a system or assistant message was taken as the user asking")
	}

	s, _ := supabaseServer(t, "http://unused", 0, &fakeSupabase{}, nil)
	registry := s.builtinRegistry(s.cfg, s.logger, &proposalSink{}, "")
	defer func() { _ = registry.Close() }()
	terminal := withClientName(context.Background(), protocol.HandshakeRequest{ClientName: terminalClientName})
	system := func(history ...string) string {
		t.Helper()
		msgs := []chatMessage{{Role: "system", Content: "base"}}
		for _, h := range history {
			msgs = append(msgs, chatMessage{Role: "user", Content: h})
		}
		return s.withAgentSetup(terminal, registry, "", "m", msgs)[0].Content
	}
	howTo := "You cannot add, change or remove an MCP server"
	pointer := "MCP servers the user added (/mcp, a panel in the terminal app)"

	plain := system("fix the failing test in mathx")
	if strings.Contains(plain, howTo) {
		t.Errorf("a coding question was sent the server how-to:\n%s", plain)
	}
	if !strings.Contains(plain, pointer) {
		t.Errorf("the pointer to /mcp was left out too:\n%s", plain)
	}
	// The turn after the paste keeps it: the paste is still in the history.
	for _, got := range []string{
		system(`{"mcpServers": {"figma": {"url": "https://mcp.figma.com/mcp"}}}`),
		system(`{"mcpServers": {"figma": {"url": "https://mcp.figma.com/mcp"}}}`, "ok, and now?"),
	} {
		if !strings.Contains(got, howTo) {
			t.Errorf("a pasted server entry was not sent the how-to:\n%s", got)
		}
	}
	if saved := len(system("ok, and now?")) - len(plain); saved != 0 {
		t.Errorf("two coding questions differ by %d characters", saved)
	}
}
