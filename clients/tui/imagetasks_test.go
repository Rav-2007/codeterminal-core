package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"mochiii/protocol"
)

// PICTURES WITH /team AND THE LONG TASKS (images.go, imageCommandHead; task.go,
// taskArgsAreAGoal). The labels go after the command word, so the question
// carries them as typed; any other command keeps the chips.

// A PICTURE GOES WITH /fix, /team AND A /task GOAL: labelled after the command
// word, its path beside the request, the chips taken.
//
// Neuter checks: make imageCommandHead return false; drop the head strip in
// takeImages.
func TestTeamAndLongTasksTakeThePicture(t *testing.T) {
	requests := make(chan protocol.PromptRequest, 1)
	daemonTakingPrompts(t, []string{protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles, protocol.FeatureAttachedImages}, requests)
	shot := picture(t, t.TempDir(), "error.png")
	for _, c := range []struct {
		typed, prompt, mode string
		team                bool
	}{
		{"/fix the crash on save", "[image 1: error.png] the crash on save", modeFix, false},
		{"/debug why it hangs", "[image 1: error.png] why it hangs", modeDebug, false},
		{"/task find the leak", "[image 1: error.png] find the leak", modeTask, false},
		{"/team why does it crash", "[image 1: error.png] why does it crash", "", true},
		{"/team:coder,tester make it pass", "[image 1: error.png] make it pass", "", true},
		{"/task resume look again", "[image 1: error.png] look again", "", false},
		{"/task resume", "[image 1: error.png]", "", false},
	} {
		m, _ := imgPress(newTestModel(), imgPaste(shot))
		m, req := ask(t, m, requests, c.typed)
		if req.Prompt != c.prompt || req.Mode != c.mode || (len(req.Pipeline) > 0) != c.team {
			t.Errorf("%s went as prompt %q, mode %q, pipeline %v", c.typed, req.Prompt, req.Mode, req.Pipeline)
		}
		if len(req.Attached) != 1 || req.Attached[0] != (protocol.AttachedOutput{Kind: protocol.AttachedKindImage, Path: shot}) {
			t.Errorf("%s carried %+v, want the picture", c.typed, req.Attached)
		}
		if len(m.images.chips) != 0 {
			t.Errorf("%s left the chips: %+v", c.typed, m.images.chips)
		}
	}
}

// ANY OTHER COMMAND KEEPS THE CHIPS: a steered command that is not a task, a
// /task sub-command, a bare command.
//
// Neuter check: make imageCommandHead accept every command.
func TestOtherCommandsKeepTheChips(t *testing.T) {
	for _, typed := range []string{"/explain the retry", "/task review", "/task resume 20261211-232205-ecc7", "/task budget 2h", "/task", "/fix", "/help"} {
		m, _ := imgPress(newTestModel(), imgPaste(picture(t, t.TempDir(), "a.png")))
		m = typeText(m, typed)
		if got := m.labelImages(tea.KeyMsg{Type: tea.KeyEnter}); got.input.Value() != typed {
			t.Errorf("%s was labelled: %q", typed, got.input.Value())
		}
		m.appendTurn(turn{role: roleUser, text: typed})
		if atts := m.takeImages(); atts != nil || len(m.images.chips) != 1 {
			t.Errorf("%s took the chips: %+v", typed, atts)
		}
	}
}

// taskArgsAreAGoal FOLLOWS handleTaskCommand: what it calls a goal is what the
// command starts as a new task, and nothing else.
//
// Neuter check: drop a case from taskArgsAreAGoal.
func TestTaskArgsAreAGoalFollowsTheCommand(t *testing.T) {
	for _, args := range []string{
		"", "show", "status", "status of the build", "resume", "resume t-20261211-abc", "resume look again",
		"review", "review the auth module", "discard", "discard everything old", "skill", "skill for retries",
		"budget", "budget 2h", "budget 1 hour", "budget the cache", "find the leak", "[image 1: a.png] review",
	} {
		next, _ := newTestModel().handleTaskCommand(args)
		started := next.(chatModel).turnMode == modeTask
		if got := taskArgsAreAGoal(args); got != started {
			t.Errorf("/task %q: taskArgsAreAGoal = %v, but the command started a task: %v", args, got, started)
		}
	}
}

// A RESUMED TASK THAT HAS LOST ITS PICTURES SAYS SO AT ONCE, in the transcript,
// not only in /context: the answer is about pictures the model can no longer see.
//
// Neuter check: take DegradedImages out of handleDegraded's condition.
func TestLostPicturesAreSaidAtOnce(t *testing.T) {
	const detail = "the pictures this task started with are not kept with it"
	fakeDaemonReplying(t,
		protocol.TokenResponse{Degraded: []protocol.Degradation{{Component: protocol.DegradedImages, Detail: detail}}},
		protocol.TokenResponse{Token: "the answer"},
		protocol.TokenResponse{Done: true},
	)
	m := typeText(newTestModel(), "/task resume go on")
	m, cmd := pressEnter(m)
	m = driveTurn(t, m, cmd)
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, detail) {
		t.Errorf("the screen never said the pictures are gone:\n%s", screen)
	}
}
