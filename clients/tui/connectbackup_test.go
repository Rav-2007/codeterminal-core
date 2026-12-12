package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// /connect backup's forms are allowed; a key after "backup" is refused like a
// key after /connect, so it never reaches the transcript or the recall.
func TestConnectBackupFormsAreAllowedAndAKeyIsNot(t *testing.T) {
	for raw, wantRefused := range map[string]bool{
		"/connect backup":                           false,
		"/connect backup show":                      false,
		"/connect backup forget":                    false,
		"/connect backup nvidia":                    false,
		"/connect backup http://localhost:11434/v1": false,
		"/connect backup " + tuiTestKey:             true,
		"/connect backupsk-or-v1-abc":               true,
		"/connect backup nvidia " + tuiTestKey:      true,
	} {
		if got := connectWithKey(raw); got != wantRefused {
			t.Errorf("connectWithKey(%q) = %v, want %v", raw, got, wantRefused)
		}
	}
}

// THE KEY TYPED IS THE BACKUP KEY, for the provider named, masked like any key;
// and the flag does not outlive the entry, or the next /connect would quietly
// set a backup instead of the key in use.
func TestConnectBackupAsksForAMaskedKeyForTheBackup(t *testing.T) {
	m := newTestChatModel(t)
	base, _ := connectBaseArg("nvidia")
	next, _ := m.connectArg("backup nvidia", "")
	m = next.(chatModel)
	if m.state != stateConnect || !m.connectBackup || m.connectBase != base {
		t.Fatalf("state = %v backup = %v base = %q; want masked entry of a backup key for %s", m.state, m.connectBackup, m.connectBase, base)
	}
	m = typeInto(m, tuiTestKey)
	done, cmd := m.handleConnectKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = done.(chatModel)
	if cmd == nil || m.connectBackup || m.connectBase != "" {
		t.Errorf("after enter: cmd = %v backup = %v base = %q", cmd != nil, m.connectBackup, m.connectBase)
	}
	for _, tr := range m.turns {
		if strings.Contains(tr.text, tuiTestKey) {
			t.Fatal("the backup key reached the transcript")
		}
	}

	// Esc clears it too.
	next, _ = m.connectArg("backup", "")
	m = next.(chatModel)
	cancelled, _ := m.handleConnectKey(tea.KeyMsg{Type: tea.KeyEsc})
	if cancelled.(chatModel).connectBackup {
		t.Error("esc left the next key entry marked as the backup")
	}
}

// AN ANSWER THE BACKUP GAVE SAYS SO, in the transcript, at once.
func TestAnAnswerFromTheBackupSaysSo(t *testing.T) {
	m := newTestChatModel(t)
	m.streamCh = make(chan tea.Msg, 1)
	detail := "answered by Groq (llama-3.3-70b): Gemini's daily request limit is used up; Mochiii asks Gemini again at 10:00"
	next, _ := m.handleDegraded(degradedMsg{items: []protocol.Degradation{{Component: protocol.DegradedProviderFallback, Detail: detail}}})
	m = next.(chatModel)
	if last := m.turns[len(m.turns)-1]; !strings.Contains(last.text, "answered by Groq") {
		t.Errorf("the transcript does not say who answered: %+v", last)
	}
}

// The daemon's answers about the backup never read as the key in use.
func TestBackupResultsNeverReadAsTheKeyInUse(t *testing.T) {
	for _, r := range []protocol.ConnectResponse{
		{Backup: true, Ok: true, Outcome: protocol.ConnectAccepted, MaskedKey: "sk-…1234", APIBase: "https://api.groq.com/openai/v1", Model: "llama", Detail: "the provider accepted the key"},
		{Backup: true, Ok: true, Outcome: protocol.ConnectShown, Detail: "no backup key is stored"},
		{Backup: true, Ok: true, Outcome: protocol.ConnectRemoved, Detail: "the backup key was removed"},
	} {
		got := formatConnectResult(connectResultMsg{resp: r}, "")
		if !strings.Contains(got, "Backup") || strings.Contains(got, "in use now") {
			t.Errorf("%s: %q", r.Outcome, got)
		}
	}
}
