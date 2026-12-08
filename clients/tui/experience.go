package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// EXPERIENCE, PART E1 (2026-12-08, docs/EXPERIENCE_DESIGN.md): telling the
// daemon how the review of a long task's changes ended.
//
// The terminal applies a review itself, so the daemon never learned whether
// the person kept a task's work. After the review of a task's changes, the
// counts go to the daemon (protocol.TaskActionReviewed), which keeps them
// beside the task's ledger.
//
// WHICH REVIEW IS A TASK'S. A task's status arrives just before its Done, for
// a run and for /task review alike (stream.go); an ordinary turn sends none.
// m.taskStatus outlives the turn it came in, so it cannot say whether THIS
// review is a task's. experienceUI stamps the task with the turn it arrived
// in (thinkingGen, which every streamed turn advances), and only a review that
// ends in that same turn is reported.

// experienceUI is the long task whose status arrived during a turn, and which.
type experienceUI struct {
	task string
	gen  int
}

// noteTaskTurn records that this turn is about the task id.
func (m *chatModel) noteTaskTurn(id string) {
	m.exp.task, m.exp.gen = id, m.thinkingGen
}

// reviewedTask is the task whose changes the review now ending offered, or "".
func (m chatModel) reviewedTask() string {
	if m.exp.gen != m.thinkingGen {
		return ""
	}
	return m.exp.task
}

// reportTaskReview tells the daemon how the review of a task's changes ended,
// off the UI thread, or is nil when the review was not a task's. Its answer is
// not shown: the review's own line already told the user what was applied, and
// a daemon from before this request refuses it as an unknown action.
func (m chatModel) reportTaskReview() tea.Cmd {
	req, ok := m.taskReviewReport()
	if !ok {
		return nil
	}
	clientName, send := m.clientName, taskReviewSender
	return func() tea.Msg {
		_ = send(clientName, req)
		return nil
	}
}

// taskReviewSender makes the round trip; a variable so a test can watch it.
var taskReviewSender = sendTaskReviewed

// taskReviewReport is the report of the review now ending, when it offered a
// task's changes: every change it offered, and how many were written.
func (m chatModel) taskReviewReport() (protocol.PromptRequest, bool) {
	id := m.reviewedTask()
	if id == "" {
		return protocol.PromptRequest{}, false
	}
	return taskReviewedRequest(m.workspace, id, protocol.TaskReview{
		Offered: m.reviewApplied + m.reviewSkipped + m.reviewRefused,
		Applied: m.reviewApplied,
		Auto:    m.autoApprove,
	}), true
}

// taskReviewedRequest is the request reportTaskReview sends.
func taskReviewedRequest(workspace, id string, review protocol.TaskReview) protocol.PromptRequest {
	return protocol.PromptRequest{
		ProtocolVersion: protocol.ProtocolVersion,
		Workspace:       workspace,
		Task:            id,
		TaskAction:      protocol.TaskActionReviewed,
		PromptExtras:    protocol.PromptExtras{TaskReview: &review},
	}
}

// sendTaskReviewed makes the round trip, returning the daemon's refusal if any.
func sendTaskReviewed(clientName string, req protocol.PromptRequest) error {
	sess, err := connectToDaemon(clientName)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	if err := sess.enc.Encode(req); err != nil {
		return fmt.Errorf("sending the review: %w", err)
	}
	for {
		var tok protocol.TokenResponse
		if err := sess.dec.Decode(&tok); err != nil {
			return fmt.Errorf("reading the answer: %w", err)
		}
		if tok.Done {
			if tok.Error != "" {
				return fmt.Errorf("%s", tok.Error)
			}
			return nil
		}
	}
}
