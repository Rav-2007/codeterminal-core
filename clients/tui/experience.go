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

// experienceUI is the long task whose status arrived during a turn, and which;
// and the tasks a skill has been offered from in this session (E3).
type experienceUI struct {
	task    string
	gen     int
	offered map[string]bool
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
// a daemon from before this request refuses it as an unknown action. What came
// back decides whether a skill is offered (E3, handleTaskReviewed).
func (m chatModel) reportTaskReview() tea.Cmd {
	req, ok := m.taskReviewReport()
	if !ok {
		return nil
	}
	finished := m.taskStatus != nil && m.taskStatus.ID == req.Task && m.taskStatus.State == protocol.TaskStateFinished
	clientName, send := m.clientName, taskReviewSender
	return func() tea.Msg {
		err := send(clientName, req)
		return taskReviewedMsg{id: req.Task, finished: finished, applied: req.TaskReview.Applied, err: err}
	}
}

// taskReviewedMsg is the daemon's answer to a review's report.
type taskReviewedMsg struct {
	id       string
	finished bool // the task ended accepted by the finish gate
	applied  int
	err      error
}

// SKILLS PROPOSED FROM FINISHED TASKS (E3). After the review of a task the
// finish gate accepted, with at least one change kept, one line asks whether to
// save how it was done as a skill. A yes is /task skill: one model call drafts
// it, and the draft is shown as /skills add shows a fetched skill, to be written
// to the user's own skills only on a second yes. Asked once per task.

// handleTaskReviewed offers a skill when the task earned one and the daemon
// kept the review (it refuses a draft otherwise).
func (m chatModel) handleTaskReviewed(msg taskReviewedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil || !msg.finished || msg.applied == 0 || m.exp.offered[msg.id] || m.instr.open() ||
		m.state != stateIdle {
		return m, nil
	}
	if m.exp.offered == nil {
		m.exp.offered = map[string]bool{}
	}
	m.exp.offered[msg.id] = true
	m.instr.offer = msg.id
	m.noteQuestionShown()
	return m.sayLocally("Task " + shortTaskID(msg.id) + " finished with a passing check, and you kept its changes. " +
		"Its way of working can be saved as a skill of yours: one model call drafts it, and you read it before " +
		"anything is written.")
}

// skillOfferQuestion is the line the offer asks on.
func skillOfferQuestion(id string) string {
	return "Save how task " + shortTaskID(id) + " was done as a skill?  y yes · n no"
}

// answerSkillOffer takes y or n to the offer.
func (m chatModel) answerSkillOffer(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	id := m.instr.offer
	switch {
	case msg.String() == "esc":
	case !m.mayAnswer(msg, true):
		return m, nil
	case msg.String() == "y" || msg.String() == "Y":
		m.instr.offer = ""
		return m.draftSkillFrom(id, "/task skill "+id)
	case msg.String() != "n" && msg.String() != "N":
		return m, nil
	}
	m.instr.offer = ""
	return m.sayLocally("No skill saved. /task skill " + id + " drafts one later.")
}

// draftSkillFrom is /task skill: the daemon drafts the skill in a turn of its
// own (protocol.TaskActionSkill), and the draft comes back on its Done.
func (m chatModel) draftSkillFrom(id, shown string) (tea.Model, tea.Cmd) {
	return m.beginTaskTurn(shown, "skill", "", taskFields{id: id, action: protocol.TaskActionSkill})
}

// skillDraftMsg is the drafted skill, delivered just before the turn's Done.
type skillDraftMsg struct{ draft protocol.SkillFetch }

// handleSkillDraft puts the draft in /skills add's review, for the user's own
// skills, and keeps reading the stream.
func (m chatModel) handleSkillDraft(msg skillDraftMsg) (tea.Model, tea.Cmd) {
	link := msg.draft.From
	m.instr.adding = &skillAdd{mine: true, link: link}
	draft := msg.draft
	next, cmd := m.skillFetched(instructionsResultMsg{
		req:  protocol.InstructionsRequest{Action: protocol.InstructionsActionSkillFetch, Text: link},
		resp: protocol.InstructionsResponse{Fetched: &draft},
	})
	if mm, ok := next.(chatModel); ok && mm.streamCh != nil {
		return mm, tea.Batch(cmd, waitForNext(mm.streamCh))
	}
	return next, cmd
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
