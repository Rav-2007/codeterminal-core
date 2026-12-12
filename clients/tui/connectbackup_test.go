package tui

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// daemonTakingConnects is a fake daemon whose handshake names features, and
// which hands every connect request it receives, as sent, to requests.
func daemonTakingConnects(t *testing.T, features []string, requests chan<- map[string]any) {
	t.Helper()
	addr := testAddress(t)
	lockPath := filepath.Join(t.TempDir(), "daemon.lock")
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	data, _ := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err := os.WriteFile(lockPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setLockPathForTest(t, lockPath))
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
				var hs protocol.HandshakeRequest
				if dec.Decode(&hs) != nil {
					return
				}
				_ = enc.Encode(protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true, Features: features})
				var req map[string]any
				if dec.Decode(&req) != nil {
					return
				}
				requests <- req
				_ = enc.Encode(protocol.ConnectResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true, Outcome: protocol.ConnectAccepted})
			}(conn)
		}
	}()
}

// A BACKUP KEY GOES ONLY TO A DAEMON THAT KEEPS ONE: an older daemon ignores
// Backup and would take the key as the key in use, replacing it.
//
// Neuter check: drop the FeatureBackupKey check in sendConnect.
func TestABackupKeyIsNeverSentToADaemonWithoutBackups(t *testing.T) {
	requests := make(chan map[string]any, 4)
	daemonTakingConnects(t, nil, requests)
	_, err := sendConnect("test", protocol.ConnectRequest{ProtocolVersion: protocol.ProtocolVersion, Connect: true,
		Backup: true, APIKey: "sk-standin-not-a-real-key-000000"})
	if !errors.Is(err, errDaemonPredatesBackup) {
		t.Fatalf("err = %v, want errDaemonPredatesBackup", err)
	}
	select {
	case req := <-requests:
		t.Fatalf("an older daemon was sent the backup request %v", req)
	case <-time.After(300 * time.Millisecond):
	}
	// Not a backup: sent as it always was.
	if _, err := sendConnect("test", protocol.ConnectRequest{ProtocolVersion: protocol.ProtocolVersion, Connect: true, Show: true}); err != nil {
		t.Fatalf("a plain show: %v", err)
	}
	if req := <-requests; req["show"] != true {
		t.Errorf("the show arrived as %v", req)
	}
}

func TestABackupKeyGoesToADaemonThatKeepsOne(t *testing.T) {
	requests := make(chan map[string]any, 4)
	daemonTakingConnects(t, []string{protocol.FeatureBackupKey}, requests)
	if _, err := sendConnect("test", protocol.ConnectRequest{ProtocolVersion: protocol.ProtocolVersion, Connect: true,
		Backup: true, Show: true}); err != nil {
		t.Fatalf("sendConnect: %v", err)
	}
	if req := <-requests; req["backup"] != true || req["show"] != true {
		t.Errorf("the daemon got %v", req)
	}
}
