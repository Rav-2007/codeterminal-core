package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// E3 (skillpropose.go): a skill drafted from a finished, kept task -- one model
// call, read back as only a name, a description and the procedure.

// earnedTask saves a task the finish gate accepted, with one change kept.
func earnedTask(t *testing.T, root string) *taskLedger {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	l := savedTask(t, root, at, func(l *taskLedger) {
		l.Goal = "the parser crashes on an empty config file"
		l.State, l.Summary = protocol.TaskStateFinished, "Guarded the nil map in parseConfig."
		l.LastCheck = &taskCheck{Command: "go test ./config/...", Passed: true, AfterLastEdit: true}
		l.Plan = []protocol.TaskItem{{ID: "1", Title: "reproduce with a failing test", Status: "done"}}
	})
	if err := saveTaskReview(root, l.ID, &protocol.TaskReview{Offered: 2, Applied: 1}, at); err != nil {
		t.Fatal(err)
	}
	return l
}

// taskRequestAs is taskRequest on a connection that declares caps.
func taskRequestAs(t *testing.T, sockAddr protocol.Address, caps []string, req protocol.PromptRequest) []protocol.TokenResponse {
	t.Helper()
	conn, err := protocol.Dial(sockAddr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	if err := enc.Encode(protocol.HandshakeRequest{ProtocolVersion: protocol.ProtocolVersion,
		ClientName: "task-test", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	var hs protocol.HandshakeResponse
	if err := dec.Decode(&hs); err != nil || !hs.Ok {
		t.Fatalf("handshake: %v %s", err, hs.Error)
	}
	req.ProtocolVersion = protocol.ProtocolVersion
	if err := enc.Encode(req); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	var got []protocol.TokenResponse
	for {
		var tok protocol.TokenResponse
		if err := dec.Decode(&tok); err != nil {
			t.Fatalf("reading: %v (after %d)", err, len(got))
		}
		if got = append(got, tok); tok.Done {
			return got
		}
	}
}

func skillRequest(id string) protocol.PromptRequest {
	return protocol.PromptRequest{Prompt: "skill", Task: id, TaskAction: protocol.TaskActionSkill}
}

// A FINISHED, KEPT TASK IS DRAFTED FROM IN ONE MODEL CALL; the draft keeps only
// its name, when it applies and the procedure, with any key in it scrubbed, and
// the task reached the model fenced.
func TestASkillIsDraftedFromAFinishedKeptTask(t *testing.T) {
	key := "AKIA" + strings.Repeat("Z", 16)
	reply := "```markdown\n---\nname: fix-nil-config\ndescription: Fix a crash on an empty config file.\n" +
		"allowed-tools: sandbox_exec\nauthor: someone\n---\n\n1. Reproduce it with a failing test.\n" +
		"2. Guard the nil map; the old key " + key + " is not needed.\n3. Run go test ./config/... until it passes.\n```"
	base, calls, bodies := agentUpstream(t, textSSE(reply))
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	l := earnedTask(t, srv.workspace)

	msgs := taskRequest(t, sockAddr, skillRequest(l.ID))
	done := lastDone(t, msgs)
	if done.Error != "" {
		t.Fatalf("the draft was refused: %s", done.Error)
	}
	d := done.SkillDraft
	if d == nil || len(d.Files) != 1 || d.Files[0].Path != "SKILL.md" {
		t.Fatalf("draft = %+v, want one SKILL.md", d)
	}
	text := string(d.Files[0].Data)
	for _, want := range []string{"name: fix-nil-config", "description: Fix a crash on an empty config file.",
		"Guard the nil map", "go test ./config/..."} {
		if !strings.Contains(text, want) {
			t.Errorf("the draft lacks %q:\n%s", want, text)
		}
	}
	for _, never := range []string{"allowed-tools", "author:", "```", key} {
		if strings.Contains(text, never) {
			t.Errorf("the draft kept %q:\n%s", never, text)
		}
	}
	if d.Info.Name != "fix-nil-config" || d.Info.Problem != "" || !strings.Contains(d.From, l.ID) ||
		len(d.Info.AllowedTools) != 0 {
		t.Errorf("draft info = %+v, from %q", d.Info, d.From)
	}
	if calls.Load() != 1 {
		t.Errorf("drafting made %d model call(s), want 1", calls.Load())
	}
	sent := sentMessages(t, (*bodies)[0])
	if user := sent[len(sent)-1].Content; !strings.Contains(user, `<recalled_task id="`+l.ID+`">`) ||
		!strings.Contains(user, "reproduce with a failing test") || strings.Count(user, recalledTaskCloseTag) != 1 {
		t.Errorf("the task did not reach the model fenced, with its plan:\n%s", user)
	}
	var said string
	for _, m := range msgs {
		said += m.Token
	}
	if !strings.Contains(said, "nothing is written unless you say yes") {
		t.Errorf("the reply does not say nothing is written yet: %q", said)
	}
}

// A TASK THAT DID NOT EARN A SKILL IS REFUSED BEFORE ANY MODEL CALL: one that
// did not finish, whose changes were never reviewed or none kept, one that is
// running, and any request from an unattended run.
func TestASkillIsDraftedOnlyFromATaskThatEarnedOne(t *testing.T) {
	base, calls, _ := agentUpstream(t)
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	at := time.Now().Add(-2 * time.Hour)
	stuck := savedTask(t, srv.workspace, at, func(l *taskLedger) { l.State = protocol.TaskStateStuck })
	if err := saveTaskReview(srv.workspace, stuck.ID, &protocol.TaskReview{Offered: 1, Applied: 1}, at); err != nil {
		t.Fatal(err)
	}
	unreviewed := savedTask(t, srv.workspace, at.Add(time.Minute), func(l *taskLedger) { l.State = protocol.TaskStateFinished })
	nothingKept := savedTask(t, srv.workspace, at.Add(2*time.Minute), func(l *taskLedger) { l.State = protocol.TaskStateFinished })
	if err := saveTaskReview(srv.workspace, nothingKept.ID, &protocol.TaskReview{Offered: 3}, at); err != nil {
		t.Fatal(err)
	}
	running := earnedTask(t, srv.workspace)
	srv.runningTasks.Store(running.ID, true)
	earned := earnedTask(t, srv.workspace)

	interactive := []string{protocol.CapToolApproval}
	for _, c := range []struct {
		name string
		caps []string
		id   string
		want string
	}{
		{"did not finish", interactive, stuck.ID, "did not finish"},
		{"never reviewed", interactive, unreviewed.ID, "never reviewed"},
		{"nothing kept", interactive, nothingKept.ID, "none of"},
		{"running", interactive, running.ID, "running"},
		{"unattended", []string{protocol.CapToolApproval, protocol.CapUnattended}, earned.ID, "unattended"},
	} {
		t.Run(c.name, func(t *testing.T) {
			done := lastDone(t, taskRequestAs(t, sockAddr, c.caps, skillRequest(c.id)))
			if !strings.Contains(done.Error, c.want) || done.SkillDraft != nil {
				t.Errorf("error = %q (draft %v), want it to mention %q", done.Error, done.SkillDraft != nil, c.want)
			}
		})
	}
	if calls.Load() != 0 {
		t.Errorf("a refused draft called the model %d time(s)", calls.Load())
	}
}

// A REPLY THAT IS NOT A SKILL IS SHOWN WITH WHY, and cannot be added.
func TestADraftThatIsNotASkillSaysWhy(t *testing.T) {
	s, _ := stageProject(t, nil)
	for _, c := range []struct{ reply, want string }{
		{"Here is a skill: just fix it.", "names no usable skill"},
		{"---\nname: Fix It\ndescription: x\n---\nsteps", "names no usable skill"},
		{"---\nname: fix-it\n---\n1. Do it.", "no description"},
		{"---\nname: fix-it\ndescription: Fix it.\n---\n", "nothing after the front matter"},
	} {
		d := s.skillDraftFrom(c.reply, "20261208-120000-abcd")
		if !strings.Contains(d.Info.Problem, c.want) || len(d.Files) != 1 {
			t.Errorf("%q: problem %q (files %d), want it to say %q", c.reply, d.Info.Problem, len(d.Files), c.want)
		}
	}
}

func TestUnfenceDraft(t *testing.T) {
	for in, want := range map[string]string{
		"---\nname: a\n---\nx":                   "---\nname: a\n---\nx",
		"```markdown\n---\nname: a\n---\nx\n```": "---\nname: a\n---\nx",
		"```\n---\nname: a\n---\nx\n```\n":       "---\nname: a\n---\nx",
		"```md\n---\nx":                          "---\nx",
	} {
		if got := unfenceDraft(in); got != want {
			t.Errorf("unfenceDraft(%q) = %q, want %q", in, got, want)
		}
	}
}
