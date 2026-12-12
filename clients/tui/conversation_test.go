package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// THE CHAT'S ID (conversation.go): every question carries it, and it changes
// whenever the chat on screen stops being the one a kept server saw.

// Neuter check: drop Conversation from streamPrompt's request.
func TestEveryQuestionCarriesTheChatsID(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 2)
	lockPath, cleanup := fakeDaemonCapturingRequests(t, requests)
	defer cleanup()
	defer setLockPathForTest(t, lockPath)()

	ch := make(chan tea.Msg, 8)
	go streamPrompt(context.Background(), "test-client", "", "hello there", "", "", "", nil, nil, ch)
	req := <-requests
	if req.Conversation == "" || req.Conversation != conversationID() {
		t.Errorf("the question went out with conversation %q, want this chat's %q", req.Conversation, conversationID())
	}
	if req.Conversation == req.Session {
		t.Error("the chat's id is the session's: a new chat would not be told apart")
	}
}

// Neuter checks: drop renewConversation from startReset ("a new chat"), from
// resumeChat ("resume"), from handleRewindDone ("rewind").
func TestTheChatsIDChangesWithTheChat(t *testing.T) {
	t.Run("a new chat", func(t *testing.T) {
		before := conversationID()
		_ = startReset(context.Background(), "test-client", make(chan tea.Msg, 1)) // what ctrl+n and /clear send
		if conversationID() == before {
			t.Error("a new chat kept the old chat's id")
		}
	})
	t.Run("resume", func(t *testing.T) {
		serveNamedChats(t, namedChats())
		before := conversationID()
		cm, _ := pressEnter(typeText(newTestModel(), "/resume nvidia setup"))
		if len(cm.turns) == 0 || !strings.Contains(cm.turns[0].text, "NVIDIA setup") {
			t.Fatalf("the resume did not happen: %+v", cm.turns)
		}
		if conversationID() == before {
			t.Error("a resumed chat kept the old chat's id")
		}
	})
	t.Run("rewind", func(t *testing.T) {
		m := chatOfThree()
		m.rewind = rewindUI{open: true, sending: true}
		before := conversationID()
		step(t, m, rewindDoneMsg{anchor: 3, req: protocol.RewindRequest{Drop: 2, Question: "second", Chat: true},
			resp: protocol.HistoryResponse{ChatRevision: "rev-2", HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Removed: 4}}}})
		if conversationID() == before {
			t.Error("a rewound chat kept its id")
		}
	})
	t.Run("a turn changes nothing", func(t *testing.T) {
		before := conversationID()
		requests := make(chan protocol.PromptRequest, 2)
		lockPath, cleanup := fakeDaemonCapturingRequests(t, requests)
		defer cleanup()
		defer setLockPathForTest(t, lockPath)()
		go streamPrompt(context.Background(), "test-client", "", "again", "", "", "", nil, nil, make(chan tea.Msg, 8))
		if req := <-requests; req.Conversation != before || conversationID() != before {
			t.Error("asking a question changed the chat's id")
		}
	})
}

// /mcp-server keep <name> [off] sends the keep actions, and nothing else does.
//
// Neuter check: drop the keep case from handleMCPServerCommand.
func TestTheKeepSubcommand(t *testing.T) {
	for line, want := range map[string]protocol.MCPRequest{
		"keep browser":     {Action: protocol.MCPActionKeep, Name: "browser"},
		"keep browser off": {Action: protocol.MCPActionKeepOff, Name: "browser"},
	} {
		got := mcpRequestFor(t, line)
		if got == nil || got.Action != want.Action || got.Name != want.Name {
			t.Errorf("/mcp-server %s sent %+v, want %+v", line, got, want)
		}
	}
	for _, bad := range []string{"keep", "keep browser on", "keep a b c"} {
		if got := mcpRequestFor(t, bad); got != nil {
			t.Errorf("/mcp-server %s sent %+v", bad, got)
		}
	}
	if !strings.Contains(mcpServerUsage, "/mcp-server keep <name> [off]") {
		t.Error("the usage does not mention keep")
	}
}

// mcpRequestFor runs /mcp-server <line> against a recording daemon and returns
// the one request it sent, or nil when it sent none.
func mcpRequestFor(t *testing.T, line string) *protocol.MCPRequest {
	t.Helper()
	daemon := mcpDaemon(t)
	runSlash(t, newTestModel(), "/mcp-server "+line)
	reqs := mcpRequests(t, daemon)
	switch len(reqs) {
	case 0:
		return nil
	case 1:
		return &reqs[0]
	}
	t.Fatalf("/mcp-server %s sent %d requests", line, len(reqs))
	return nil
}
