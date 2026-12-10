//go:build trace && linux

package main

import (
	"encoding/json"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"mochiii/protocol"
)

// THE CHAT STARTS ITS DAEMON AGAIN (clients/tui/daemonrestart.go), seen from
// the trace: TestAStoppedDaemonIsADialFailureWithTheRightClass stops the daemon
// under an open chat and asks a question, and these hold what follows.

// startPairForARestart is startPair for a test in which the chat starts a
// daemon of its own. The chat's process is given the scripted provider and the
// dummy key, because that daemon takes its environment from the chat's process,
// and without them it would ask the default provider over the network, keyless.
// The daemon the chat starts is stopped when the test ends.
func startPairForARestart(t *testing.T, model *e2eModel) (*e2eDaemon, *tuiProc) {
	t.Helper()
	d, p := startPair(t, model, "MOCHIII_API_BASE="+model.srv.URL+"/api/v1", "MOCHIII_API_KEY="+dummyKey)
	t.Cleanup(func() { stopTheChatsDaemon(t, d) })
	return d, p
}

// checkTheChatStartedIt waits for the answer, then holds the client's lines to
// the failed dial, a second dial whose time includes the start, and the answer;
// the prompt to one id in both files; and the lockfile to a new daemon.
func checkTheChatStartedIt(t *testing.T, d *e2eDaemon, p *tuiProc, class string) {
	t.Helper()
	daemon, tui := waitForTrace(t, "the answer from the daemon the chat started", 60*time.Second, func(_, tui []string) bool { return has(tui, `"stage":"result_rendered"`) })
	want := []string{"dial:start:prompt", "dial:fail:prompt:" + class, "dial:start:prompt", "dial:ok:prompt",
		"request_sent:start:prompt", "request_sent:ok:prompt", "result_rendered:ok"}
	if got := stagesOf(tui); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the client's lines were %q, want %q\nscreen:\n%s", got, want, p.sc.tail(3000))
	}
	if dt, tt := promptTurns(daemon), turnIDs(tui); len(dt) != 1 || len(tt) != 1 || dt[firstKey(tt)] == 0 {
		t.Errorf("the ids do not join across the start: the daemon's prompt %v, the tui's %v", dt, tt)
	}
	if lock := readLockFileAt(t, lockPathIn(t, d.runtimeDir, d.workspace)); lock.PID == d.pid {
		t.Errorf("the lockfile still names the daemon the test stopped (pid %d)", d.pid)
	}
	checkAll(t)
}

// stopTheChatsDaemon stops the daemon the chat started, which is not the test's
// child: it runs in a session of its own and would outlive the test.
func stopTheChatsDaemon(t *testing.T, d *e2eDaemon) {
	t.Helper()
	raw, err := os.ReadFile(lockPathIn(t, d.runtimeDir, d.workspace))
	if err != nil {
		return // none was started, or it has already stopped
	}
	var lock protocol.LockFile
	if json.Unmarshal(raw, &lock) != nil || lock.PID <= 0 || lock.PID == d.pid {
		return
	}
	_ = syscall.Kill(lock.PID, syscall.SIGTERM)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(lock.PID, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(lock.PID, syscall.SIGKILL)
	t.Errorf("the daemon the chat started (pid %d) did not stop on SIGTERM", lock.PID)
}
