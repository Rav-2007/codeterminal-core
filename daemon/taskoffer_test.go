package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// A LONG TASK CUT OFF IS OFFERED AT THE NEXT LAUNCH (taskoffer.go). These
// tests hold each rule of the offer: which task, when, how often, to whom.

// offerServer is a daemon with a workspace and no model behind it, and the
// workspace's real root, which is what a task's ledger records.
func offerServer(t *testing.T) (protocol.Address, *Server, string) {
	t.Helper()
	base, calls, _ := agentUpstream(t)
	t.Cleanup(func() {
		if n := calls.Load(); n != 0 {
			t.Errorf("the offer called the model %d time(s); it calls none", n)
		}
	})
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	root, err := srv.realWorkspaceRoot()
	if err != nil {
		t.Fatal(err)
	}
	return sockAddr, srv, root
}

// cutTask saves a task in state, last saved at updated, with some work done.
func cutTask(t *testing.T, root, state string, updated time.Time) *taskLedger {
	t.Helper()
	l := newTaskLedger(root, modeFix, "make the login test pass", updated.Add(-time.Hour))
	l.State, l.Updated, l.Segments = state, updated, 4
	l.Spent = taskSpend{Calls: 30, USD: 0.12}
	l.FilesChanged = []string{"auth/login.go", "auth/login_test.go", "go.mod"}
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	return l
}

// asking is the handshake of a client that asks to be offered a task.
var asking = protocol.HandshakeRequest{Capabilities: []string{protocol.CapTaskOffer}}

func offeredMarker(t *testing.T, root, id string) bool {
	t.Helper()
	dir, _ := taskDir(root, id)
	_, err := os.Stat(filepath.Join(dir, taskOfferedFile))
	return err == nil
}

// AN INTERRUPTED TASK IS OFFERED, ONCE PER INTERRUPTION: its ledger says
// running and nothing runs it, so the daemon that ran it stopped mid-run. A
// second launch says nothing; a later run of it cut off again is offered again.
func TestAnInterruptedTaskIsOfferedOncePerInterruption(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	l := cutTask(t, root, protocol.TaskStateRunning, now.Add(-2*time.Hour))

	o := srv.taskOffer(asking, now)
	if o == nil {
		t.Fatal("an interrupted task was not offered")
	}
	want := protocol.TaskOffer{ID: l.ID, Mode: modeFix, Goal: "make the login test pass", Interrupted: true,
		Segments: 4, USD: 0.12, FilesChanged: 3}
	got := *o
	got.Updated = time.Time{}
	if got != want || !o.Updated.Equal(l.Updated) {
		t.Errorf("offer = %+v, want %+v at %v", *o, want, l.Updated)
	}
	if again := srv.taskOffer(asking, now); again != nil {
		t.Errorf("the same interruption was offered twice: %+v", again)
	}

	// Resumed, saved again, and cut off again: a new interruption.
	l.Updated = now.Add(-time.Minute)
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	if o := srv.taskOffer(asking, now); o == nil || !o.Interrupted {
		t.Errorf("a task cut off again was not offered again: %+v", o)
	}
}

// A STOPPED TASK IS OFFERED TOO -- its terminal went away -- and says it was
// stopped, not interrupted.
func TestAStoppedTaskIsOffered(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	cutTask(t, root, protocol.TaskStateStopped, now.Add(-20*time.Minute))
	o := srv.taskOffer(asking, now)
	if o == nil || o.Interrupted {
		t.Fatalf("a stopped task: offer = %+v, want one that was not interrupted", o)
	}
}

// A SHUTDOWN IS NOT THE USER: a run cut because Mochiii was shutting down
// (SIGTERM, mochiii --stop, a logout -- every connection's context is derived
// from the shutdown signal, server.go) is saved as interrupted, and offered as
// such. A run cut by its client going away still says the user stopped it.
// FOUND 2026-12-10 by the restart drill: a SIGTERM mid-segment was saved as
// "you stopped the task".
func TestAShutdownMidTaskIsSavedAsInterrupted(t *testing.T) {
	base, _, _ := agentUpstream(t)
	s := loopServer(t, base, taskPolicies())
	shutdown, beginShutdown := context.WithCancel(context.Background())
	s.shutdownCtx = shutdown
	run, _, runIt := directTaskRun(t, s, modeFix)
	ctx, cancel := context.WithCancel(shutdown)
	defer cancel()
	beginShutdown()
	if _, err := runIt(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
	if run.ledger.State != protocol.TaskStateStopped || run.ledger.Detail != taskInterruptedStop {
		t.Errorf("a run cut by shutdown was saved %s (%q), want stopped as interrupted", run.ledger.State, run.ledger.Detail)
	}
	s.runningTasks.Delete(run.ledger.ID)
	if o := s.taskOffer(asking, time.Now()); o == nil || !o.Interrupted {
		t.Errorf("a run cut by shutdown is offered as %+v, want interrupted", o)
	}

	other := loopServer(t, base, taskPolicies())
	run, _, runIt = directTaskRun(t, other, modeFix)
	gone, leave := context.WithCancel(context.Background())
	leave()
	_, _ = runIt(gone)
	if run.ledger.Detail == taskInterruptedStop || !strings.Contains(run.ledger.Detail, "you stopped") {
		t.Errorf("a run whose client went away was saved %q, want the user's stop", run.ledger.Detail)
	}
}

// A TASK THAT ENDED ON ITS OWN VERDICT IS NOT OFFERED, and nothing is recorded.
func TestATaskThatEndedOnItsOwnIsNotOffered(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	for i, state := range []string{protocol.TaskStateFinished, protocol.TaskStateBlocked,
		protocol.TaskStateBudget, protocol.TaskStateStuck, protocol.TaskStateFailed} {
		l := cutTask(t, root, state, now.Add(-time.Duration(10-i)*time.Minute))
		if o := srv.taskOffer(asking, now); o != nil {
			t.Errorf("a %s task was offered: %+v", state, o)
		}
		if offeredMarker(t, root, l.ID) {
			t.Errorf("a %s task was recorded as offered", state)
		}
	}
}

// A TASK THIS DAEMON IS RUNNING IS NOT CUT OFF: its ledger says running
// because it is.
func TestATaskRunningNowIsNotOffered(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	l := cutTask(t, root, protocol.TaskStateRunning, now.Add(-time.Minute))
	srv.runningTasks.Store(l.ID, true)
	if o := srv.taskOffer(asking, now); o != nil {
		t.Errorf("a running task was offered: %+v", o)
	}
	if srv.taskInterrupted(l) {
		t.Error("a running task was taken for an interrupted one")
	}
	srv.runningTasks.Delete(l.ID)
	if !srv.taskInterrupted(l) {
		t.Error("once nothing runs it, the task was not taken for interrupted")
	}
}

// A TASK CUT OFF MORE THAN A WEEK AGO IS TAKEN AS ABANDONED.
func TestATaskCutOffLongAgoIsNotOffered(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	l := cutTask(t, root, protocol.TaskStateStopped, now.Add(-taskOfferMaxAge-time.Hour))
	if o := srv.taskOffer(asking, now); o != nil {
		t.Errorf("a task cut off 7 days and an hour ago was offered: %+v", o)
	}
	l.Updated = now.Add(-taskOfferMaxAge + time.Hour)
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	if o := srv.taskOffer(asking, now); o == nil {
		t.Error("a task cut off just under 7 days ago was not offered")
	}
}

// ONLY A CLIENT THAT ASKS IS OFFERED, and one that did not ask uses nothing up:
// the client that asks next is still told. Over the socket, as a terminal
// launching meets it.
func TestOnlyAClientThatAsksIsOffered(t *testing.T) {
	sockAddr, srv, root := offerServer(t)
	l := cutTask(t, root, protocol.TaskStateRunning, time.Now().Add(-time.Hour))

	if hs := handshakeWith(t, sockAddr); hs.TaskOffer != nil {
		t.Errorf("a client that did not ask was offered %+v", hs.TaskOffer)
	}
	if offeredMarker(t, root, l.ID) {
		t.Error("a client that did not ask used the offer up")
	}
	hs := handshakeWith(t, sockAddr, protocol.CapTaskOffer)
	if hs.TaskOffer == nil || hs.TaskOffer.ID != l.ID || !hs.TaskOffer.Interrupted {
		t.Fatalf("the launch handshake carried %+v, want task %s interrupted", hs.TaskOffer, l.ID)
	}
	if hs := handshakeWith(t, sockAddr, protocol.CapTaskOffer); hs.TaskOffer != nil {
		t.Errorf("a second launch was offered it again: %+v", hs.TaskOffer)
	}
	_ = srv
}

// ONLY THE LATEST TASK: one cut off and then passed by a newer task the user
// started is not offered.
func TestOnlyTheLatestTaskIsOffered(t *testing.T) {
	_, srv, root := offerServer(t)
	now := time.Now()
	older := cutTask(t, root, protocol.TaskStateStopped, now.Add(-2*time.Hour))
	newer := cutTask(t, root, protocol.TaskStateFinished, now.Add(-time.Hour))
	for i, l := range []*taskLedger{older, newer} {
		dir, _ := taskDir(root, l.ID)
		when := now.Add(time.Duration(i-2) * time.Hour)
		if err := os.Chtimes(filepath.Join(dir, "ledger.json"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	if o := srv.taskOffer(asking, now); o != nil {
		t.Errorf("an older task was offered past a newer one: %+v", o)
	}
}

// A LEDGER THAT CANNOT BE READ IS SKIPPED, and the handshake still succeeds.
func TestAnUnreadableLedgerIsSkipped(t *testing.T) {
	sockAddr, srv, root := offerServer(t)
	l := cutTask(t, root, protocol.TaskStateStopped, time.Now().Add(-time.Hour))
	dir, _ := taskDir(root, l.ID)
	if err := os.WriteFile(filepath.Join(dir, "ledger.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := srv.taskOffer(asking, time.Now()); o != nil {
		t.Errorf("a damaged ledger was offered: %+v", o)
	}
	if hs := handshakeWith(t, sockAddr, protocol.CapTaskOffer); !hs.Ok || hs.TaskOffer != nil {
		t.Errorf("handshake over a damaged ledger = ok %v, offer %+v", hs.Ok, hs.TaskOffer)
	}
}

// RESUMING AN INTERRUPTED TASK KEEPS HOW IT ENDED: before, a ledger left
// running recorded nothing, so the run after it could not know.
func TestResumingAnInterruptedTaskKeepsHowItEnded(t *testing.T) {
	_, srv, root := offerServer(t)
	l := cutTask(t, root, protocol.TaskStateRunning, time.Now().Add(-time.Hour))
	run, err := srv.openTaskRun(protocol.PromptRequest{Task: l.ID}, "continue", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.releaseTask(run)
	if run.ledger.PriorStop != taskInterruptedStop {
		t.Errorf("PriorStop = %q, want %q", run.ledger.PriorStop, taskInterruptedStop)
	}
}

// A REVIEW OF AN INTERRUPTED TASK SAYS SO, and does not report it running: a
// terminal shown "running" would draw a task in progress that is not.
func TestAReviewOfAnInterruptedTaskSaysSo(t *testing.T) {
	sockAddr, _, root := offerServer(t)
	l := cutTask(t, root, protocol.TaskStateRunning, time.Now().Add(-time.Hour))
	msgs := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "review", Task: l.ID,
		TaskAction: protocol.TaskActionReview})
	text := strings.Join(tokensOf(msgs), "")
	if !strings.Contains(text, "was interrupted") || strings.Contains(text, "is running") {
		t.Errorf("the review said %q, want it interrupted", text)
	}
	if st := lastTaskStatus(t, msgs); st.State != protocol.TaskStateStopped || st.Detail != taskInterruptedStop {
		t.Errorf("the review's status = %s (%q), want stopped as interrupted", st.State, st.Detail)
	}
}

// handshakeWith opens a connection declaring caps and returns the handshake.
func handshakeWith(t *testing.T, addr protocol.Address, caps ...string) protocol.HandshakeResponse {
	t.Helper()
	c, err := protocol.Dial(addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := json.NewEncoder(c).Encode(protocol.HandshakeRequest{
		ProtocolVersion: protocol.ProtocolVersion, ClientName: "mochiii-tui", Capabilities: caps,
	}); err != nil {
		t.Fatalf("send handshake: %v", err)
	}
	var hs protocol.HandshakeResponse
	if err := json.NewDecoder(c).Decode(&hs); err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	return hs
}
