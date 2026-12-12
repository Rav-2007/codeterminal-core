package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/protocol"
)

// PICTURES IN /team AND LONG TASKS (images.go: questionImages, takePictures,
// withQuestionImages). Each test names the guard it pins; the removal check
// takes the guard out and expects that test to fail.

// imageCalls counts the image parts in one provider request.
func imageCalls(body []byte) int { return strings.Count(string(body), `"type":"image_url"`) }

// withPicture puts a small PNG named shot.png in the project.
func withPicture(t *testing.T, srv *Server) protocol.AttachedOutput {
	t.Helper()
	if err := os.WriteFile(filepath.Join(srv.workspace, "shot.png"), testPNG(t, 30, 20, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	return imageEntry("shot.png")
}

// EVERY SEGMENT OF A LONG TASK SEES THE PICTURE: segment 2 starts from a fresh
// context built from the ledger, so a picture only on the first request would
// be gone from it. The opening segment is told to note what it shows; the
// ledger keeps the count and never the picture.
//
// Neuter checks: drop Images from segmentMessages; make takePictures leave
// r.images nil; drop the Pictures count.
func TestAPictureGoesWithEverySegmentOfALongTask(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "builtin__update_tasks", `{"tasks":[{"id":"1","title":"Look at the picture","status":"active"}]}`),
		toolCallSSE("c2", "builtin__record_finding", `{"claim":"the file says HELLO","evidence":"inside.txt:1"}`),
		textSSE("HANDOFF-ONE: the picture shows a red error; next, finish."),
		toolCallSSE("c3", "builtin__finish_task", `{"status":"done","summary":"It is the red error."}`),
	)
	cfg := taskPolicies()
	cfg.Budget.Task = &MCPTaskBudgetConfig{SegmentCalls: 2}
	sockAddr, _, srv := agentSocketServerWith(t, base, cfg, discardLogger(), "BASE SYSTEM")
	pic := withPicture(t, srv)

	msgs := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "[image 1: shot.png] what is this error?",
		Mode: modeTask, Attached: []protocol.AttachedOutput{pic}})
	if done := lastDone(t, msgs); done.Error != "" {
		t.Fatalf("the task failed: %s", done.Error)
	}
	for _, m := range msgs {
		for _, a := range m.Attached {
			if a.Refused != "" {
				t.Fatalf("the picture was refused: %+v", a)
			}
		}
	}
	if len(*bodies) != 4 {
		t.Fatalf("model calls = %d, want 4 (two segments)", len(*bodies))
	}
	for _, i := range []int{0, 3} { // each segment's opening request
		if n := imageCalls((*bodies)[i]); n != 1 {
			t.Errorf("request %d (a segment's first) carries %d pictures, want 1", i, n)
		}
	}
	if !strings.Contains(string((*bodies)[0]), taskPicturesNote) { // in the content array beside the picture
		t.Error("the first segment was not told the pictures are not kept with the task")
	}

	st := lastTaskStatus(t, msgs)
	l, err := loadTaskLedger(srv.workspace, st.ID)
	if err != nil {
		t.Fatalf("the ledger was not saved: %v", err)
	}
	if l.Pictures != 1 {
		t.Errorf("the ledger counts %d pictures, want 1", l.Pictures)
	}
	assertNoPictureSaved(t, srv)
}

// assertNoPictureSaved reads every file the daemon keeps for the project's
// tasks and fails on a picture's bytes in any of them.
func assertNoPictureSaved(t *testing.T, srv *Server) {
	t.Helper()
	dir, err := taskRootDir(srv.workspace)
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		read++
		if s := string(b); strings.Contains(s, "base64") || strings.Contains(s, "image_url") || strings.Contains(s, "\x89PNG") {
			t.Errorf("%s holds a picture", p)
		}
		return nil
	})
	if read == 0 {
		t.Error("no task file was read, so this checks nothing")
	}
}

// A RESUMED TASK HAS LOST ITS PICTURES, and says so: to the model, in its
// opening note, and to the user, as a degradation. A picture given again
// with the resume goes with it.
//
// Neuter checks: make takePictures return "" for a resumed run; drop the
// onDegraded call.
func TestAResumedTaskSaysItsPicturesAreGone(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "builtin__read_file", `{"path":"inside.txt"}`),
		textSSE("The picture shows a red error; next, look again."),
		toolCallSSE("c2", "builtin__read_file", `{"path":"inside.txt"}`),
		textSSE("Still the red error."),
		toolCallSSE("c3", "builtin__read_file", `{"path":"inside.txt"}`),
		textSSE("Seen it again."),
	)
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	pic := withPicture(t, srv)

	first := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "[image 1: shot.png] fix this", Mode: modeFix,
		Attached: []protocol.AttachedOutput{pic}, TaskBudget: &protocol.TaskBudget{Calls: 1}})
	st := lastTaskStatus(t, first)
	if st.ID == "" || imageCalls((*bodies)[0]) != 1 {
		t.Fatalf("run 1: status %+v, %d pictures in its first request", st, imageCalls((*bodies)[0]))
	}

	before := len(*bodies)
	second := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "continue", Task: st.ID,
		TaskBudget: &protocol.TaskBudget{Calls: 1}})
	for _, body := range (*bodies)[before:] {
		if imageCalls(body) != 0 {
			t.Error("a resumed run sent a picture nobody gave it")
		}
	}
	opening := sentMessages(t, (*bodies)[before])
	if !strings.Contains(opening[len(opening)-1].Content, taskPicturesGoneNote) {
		t.Error("the resumed run was not told its pictures are gone")
	}
	told := false
	for _, m := range second {
		for _, d := range m.Degraded {
			told = told || d.Component == protocol.DegradedImages
		}
	}
	if !told {
		t.Error("the user was not told the resumed task has lost its pictures")
	}

	before = len(*bodies)
	third := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "[image 1: shot.png] here it is again", Task: st.ID,
		Attached: []protocol.AttachedOutput{pic}, TaskBudget: &protocol.TaskBudget{Calls: 1}})
	if n := imageCalls((*bodies)[before]); n != 1 {
		t.Errorf("a picture given again with the resume: %d sent, want 1", n)
	}
	for _, m := range third {
		for _, d := range m.Degraded {
			if d.Component == protocol.DegradedImages {
				t.Error("a resume that was given the picture again still says it is gone")
			}
		}
	}
	assertNoPictureSaved(t, srv)
}

// EVERY /team PHASE SEES THE PICTURE: each phase's message carries the
// request, and the picture is part of the request.
//
// Neuter check: drop withQuestionImages from runOrchestrated.
func TestEveryTeamPhaseSeesThePicture(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		textSSE("PLAN: the picture shows a red error in the retry."),
		textSSE("Fixed by reading the error."),
	)
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	pic := withPicture(t, srv)

	msgs := taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "[image 1: shot.png] fix this",
		Pipeline: []string{roleNamePlanner, roleNameCoder}, Attached: []protocol.AttachedOutput{pic}})
	if done := lastDone(t, msgs); done.Error != "" {
		t.Fatalf("the /team run failed: %s", done.Error)
	}
	if len(*bodies) != 2 {
		t.Fatalf("model calls = %d, want one per phase", len(*bodies))
	}
	for i, body := range *bodies {
		if n := imageCalls(body); n != 1 {
			t.Errorf("phase %d's request carries %d pictures, want 1", i+1, n)
		}
	}
}
