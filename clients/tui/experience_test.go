package tui

import (
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

const expTaskID = "20261208-120000-abcd"

// taskTurn puts m in a turn about a long task, as a run or /task review does:
// a fresh turn, and the task's status arriving in it.
func taskTurn(t *testing.T, m chatModel, st protocol.TaskStatus) chatModel {
	t.Helper()
	m.streamCh = make(chan tea.Msg, 4)
	m.state = stateStreaming
	_ = m.startThinking()
	return statusStep(m, st)
}

// ONLY THE REVIEW OF A TASK'S CHANGES IS REPORTED, and only in the turn the
// task's status came in: m.taskStatus outlives its turn, so an ordinary
// question's review afterwards must not be filed against the old task.
func TestOnlyTheReviewOfATaskIsReported(t *testing.T) {
	m := newTestModel()
	if _, ok := m.taskReviewReport(); ok {
		t.Fatal("a review with no task in sight was reported")
	}
	m = taskTurn(t, m, protocol.TaskStatus{ID: expTaskID, Mode: modeFix, State: protocol.TaskStateFinished})
	if got := m.reviewedTask(); got != expTaskID {
		t.Fatalf("the task's own turn: reviewed task = %q, want %q", got, expTaskID)
	}
	if m.reportTaskReview() == nil {
		t.Error("the review that ends the task's turn is not reported")
	}

	_ = m.startThinking() // an ordinary question, with no task status
	if got := m.reviewedTask(); got != "" {
		t.Errorf("an ordinary turn's review is filed against task %q", got)
	}
	if m.reportTaskReview() != nil {
		t.Error("an ordinary turn's review is reported")
	}
}

// THE REPORT SAYS WHAT THE REVIEW DID: every change offered (applied, skipped
// or refused), how many were written, whether auto-approve wrote them, and
// the task by its ID.
func TestTheReportSaysWhatTheReviewDid(t *testing.T) {
	m := taskTurn(t, newTestModel(), protocol.TaskStatus{ID: expTaskID, Mode: modeFix, State: protocol.TaskStateFinished})
	m.reviewApplied, m.reviewSkipped, m.reviewRefused = 2, 1, 1
	m.autoApprove = true
	req, ok := m.taskReviewReport()
	if !ok {
		t.Fatal("no report")
	}
	if req.Task != expTaskID || req.TaskAction != protocol.TaskActionReviewed {
		t.Errorf("the report names task %q with action %q", req.Task, req.TaskAction)
	}
	if r := req.TaskReview; r == nil || r.Offered != 4 || r.Applied != 2 || !r.Auto {
		t.Errorf("the report's review = %+v, want 4 offered, 2 applied, auto", r)
	}
	if req.Workspace != m.workspace {
		t.Errorf("the report's workspace = %q, want %q", req.Workspace, m.workspace)
	}
}

// FINISHING THE REVIEW SENDS IT: the line in finishReview that does is the
// whole of the hook, so it is driven here, not assumed.
func TestFinishingATasksReviewSendsTheReport(t *testing.T) {
	var (
		mu   sync.Mutex
		sent []protocol.PromptRequest
	)
	old := taskReviewSender
	taskReviewSender = func(_ string, req protocol.PromptRequest) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, req)
		return nil
	}
	t.Cleanup(func() { taskReviewSender = old })

	m := taskTurn(t, newTestModel(), protocol.TaskStatus{ID: expTaskID, Mode: modeFix, State: protocol.TaskStateFinished})
	m.reviewApplied, m.reviewSkipped = 1, 1
	_, cmd := m.finishReview()
	runCmds(cmd)
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0].TaskReview == nil || sent[0].TaskReview.Applied != 1 || sent[0].TaskReview.Offered != 2 {
		t.Fatalf("finishing the review sent %+v, want one report of 1 of 2", sent)
	}
}

// runCmds runs a command and, when it is a batch, each command in it.
func runCmds(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmds(c)
		}
	}
}
