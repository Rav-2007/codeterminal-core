package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// A SKILL IS OFFERED ONLY FROM A TASK THAT EARNED ONE -- finished, its changes
// kept, and the review's report kept by the daemon -- and once per task.
func TestASkillIsOfferedOnlyFromATaskThatEarnedOne(t *testing.T) {
	earned := taskReviewedMsg{id: expTaskID, finished: true, applied: 1}
	update := func(m chatModel, msg tea.Msg) chatModel {
		next, _ := m.Update(msg)
		return next.(chatModel)
	}
	for _, c := range []struct {
		name    string
		msg     taskReviewedMsg
		offered bool
	}{
		{"earned", earned, true},
		{"not finished", taskReviewedMsg{id: expTaskID, applied: 1}, false},
		{"nothing kept", taskReviewedMsg{id: expTaskID, finished: true}, false},
		{"the report was refused", taskReviewedMsg{id: expTaskID, finished: true, applied: 1, err: errors.New("unknown task action")}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := update(newTestModel(), c.msg)
			if got := m.instr.offer != ""; got != c.offered {
				t.Fatalf("offered = %v, want %v", got, c.offered)
			}
			if c.offered && !strings.Contains(m.View(), "Save how task abcd was done as a skill?") {
				t.Errorf("the offer's question is not on screen:\n%s", m.View())
			}
		})
	}
	m := update(newTestModel(), earned)
	m.instr.offer = ""
	if m = update(m, earned); m.instr.offer != "" {
		t.Error("the same task was offered a second time")
	}
}

// n SAVES NOTHING AND SAYS HOW TO DO IT LATER; y ASKS THE DAEMON TO DRAFT IT.
func TestTheSkillOfferIsAnswered(t *testing.T) {
	m := newTestModel()
	m.instr.offer = expTaskID
	next, _ := settled(m).Update(runeKey("n"))
	m = next.(chatModel)
	if m.instr.offer != "" || !strings.Contains(transcriptText(m), "No skill saved. /task skill "+expTaskID) {
		t.Errorf("n: offer %q, transcript:\n%s", m.instr.offer, transcriptText(m))
	}

	requests := make(chan protocol.PromptRequest, 1)
	lockPath, cleanup := fakeDaemonCapturingRequests(t, requests)
	t.Cleanup(cleanup)
	t.Cleanup(setLockPathForTest(t, lockPath))
	m = newTestModel()
	m.instr.offer = expTaskID
	next, cmd := settled(m).Update(runeKey("y"))
	if cmd == nil || next.(chatModel).instr.offer != "" {
		t.Fatal("y started nothing, or left the offer standing")
	}
	go runCmdTree(cmd)
	select {
	case req := <-requests:
		if req.Task != expTaskID || req.TaskAction != protocol.TaskActionSkill {
			t.Errorf("y sent task %q action %q, want %q %q", req.Task, req.TaskAction, expTaskID, protocol.TaskActionSkill)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("y never reached the daemon")
	}
}

// A DRAFT IS SHOWN WHOLE AS /skills add SHOWS A SKILL, AND WRITTEN TO YOUR OWN
// SKILLS ONLY ON y.
func TestADraftedSkillIsReviewedThenWrittenToYours(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	body := "---\nname: fix-nil-config\ndescription: Fix a crash on an empty config file.\n---\n\n1. Reproduce it with go test.\n"
	draft := protocol.SkillFetch{From: "task " + expTaskID + ", drafted by the model",
		Info:  protocol.SkillInfo{Name: "fix-nil-config", Description: "Fix a crash on an empty config file."},
		Files: []protocol.SkillFile{{Path: "SKILL.md", Data: []byte(body)}}}
	next, _ := newTestModel().Update(skillDraftMsg{draft})
	m := next.(chatModel)
	if !m.instr.adding.asking() || !m.instr.adding.mine {
		t.Fatalf("the draft is not asked about as one of yours: %+v", m.instr.adding)
	}
	text := transcriptText(m)
	for _, want := range []string{"drafted by the model", "Reproduce it with go test.", "used in every project"} {
		if !strings.Contains(text, want) {
			t.Errorf("the review lacks %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".mochiii", "skills", "fix-nil-config")); err == nil {
		t.Fatal("the draft was written before the yes")
	}
	settled(m).Update(runeKey("y"))
	if got := readFileString(t, filepath.Join(home, ".mochiii", "skills", "fix-nil-config", "SKILL.md")); got != body {
		t.Errorf("written %q, want the draft as shown", got)
	}
}

// A KEY TYPED JUST BEFORE THE OFFER APPEARED DOES NOT ANSWER IT: the question
// waits for a deliberate press, as every question here does (promptguard.go).
func TestATypedAheadKeyDoesNotAnswerTheOffer(t *testing.T) {
	m := newTestModel()
	m.instr.offer = expTaskID
	m.noteQuestionShown()
	next, cmd := m.Update(runeKey("y"))
	if next.(chatModel).instr.offer != expTaskID || cmd != nil {
		t.Error("a key pressed as the offer appeared answered it")
	}
}

// THE DRAFT ARRIVES ON THE STREAM: a Done that carries one is delivered as a
// skillDraftMsg before the turn ends.
func TestADraftOnTheDoneIsDelivered(t *testing.T) {
	draft := protocol.SkillFetch{From: "task " + expTaskID, Info: protocol.SkillInfo{Name: "fix-it"}}
	fakeDaemonForBudget(t, nil, protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Done: true,
		TokenExtras: protocol.TokenExtras{SkillDraft: &draft}})
	ch := make(chan tea.Msg, 16)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go streamPromptWith(ctx, "test", "/workspace", "skill", "", "", "", "", nil, nil, nil, "",
		taskFields{id: expTaskID, action: protocol.TaskActionSkill}, ch)
	for {
		select {
		case msg := <-ch:
			switch msg := msg.(type) {
			case skillDraftMsg:
				if msg.draft.Info.Name != "fix-it" {
					t.Errorf("delivered %+v", msg.draft)
				}
				return
			case streamDoneMsg, streamErrMsg:
				t.Fatalf("the turn ended (%T) without delivering the draft", msg)
			}
		case <-ctx.Done():
			t.Fatal("no draft and no end within 10 s")
		}
	}
}
