package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// EXPERIENCE E1 (taskexperience.go): a task's ledger says which skills it
// used, and the daemon keeps how the review of its changes ended.

// A SKILL IS NOTED ONCE PER WAY IT WAS USED, within a bound, and nothing is
// noted for no skill.
func TestATaskNotesEachSkillOnceWithinItsBound(t *testing.T) {
	l := &taskLedger{}
	sk := &skill{Name: "release-notes", Source: skillSourceYours}
	l.noteSkill(sk, skillHowRead)
	l.noteSkill(sk, skillHowRead)
	l.noteSkill(sk, skillHowRan)
	l.noteSkill(nil, skillHowRead)
	if len(l.Skills) != 2 || l.Skills[0] != (taskSkillUse{"release-notes", skillSourceYours, skillHowRead}) ||
		l.Skills[1].How != skillHowRan {
		t.Fatalf("skills = %+v, want release-notes read, then ran", l.Skills)
	}
	for i := 0; i < 3*maxTaskSkills; i++ {
		l.noteSkill(&skill{Name: strings.Repeat("s", i+1), Source: skillSourceProject}, skillHowRead)
	}
	if len(l.Skills) != maxTaskSkills {
		t.Errorf("a ledger holds %d skills, want its bound %d", len(l.Skills), maxTaskSkills)
	}
	var none *taskLedger
	none.noteSkill(sk, skillHowRead) // no task: nothing, and no panic
}

// THE FORMAT DID NOT CHANGE: a ledger saved without skills has no skills key
// and loads; one with them keeps them.
func TestALedgerWithAndWithoutSkillsLoads(t *testing.T) {
	root := t.TempDir()
	l := newTaskLedger(root, modeFix, "goal", time.Now())
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	dir, _ := taskDir(root, l.ID)
	data, err := os.ReadFile(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"skills"`) {
		t.Errorf("a ledger with no skills writes the key:\n%s", data)
	}
	l.noteSkill(&skill{Name: "tidy", Source: skillSourceProject}, skillHowScript)
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	back, err := loadTaskLedger(root, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Version != taskLedgerVersion || len(back.Skills) != 1 || back.Skills[0].Name != "tidy" ||
		back.Skills[0].Source != skillSourceProject || back.Skills[0].How != skillHowScript {
		t.Errorf("loaded skills = %+v (version %d)", back.Skills, back.Version)
	}
}

// READ_SKILL IN A LONG TASK IS RECORDED when it opened a skill: not when it
// only listed them, not when it failed, and not outside a task.
func TestReadSkillInALongTaskIsRecorded(t *testing.T) {
	home := skillsTestHome(t)
	writeSkill(t, personalSkillsBase(home), "release-notes", releaseNotesSkill)
	s, _ := stageProject(t, map[string]string{"a.go": "package a\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	hs := protocol.HandshakeRequest{Capabilities: []string{protocol.CapToolApproval}}
	ctx := s.withSkillTurn(context.Background(), hs, protocol.PromptRequest{})

	ledger := newTaskLedger(s.workspace, modeFix, "notes", time.Now())
	registry, _ := s.buildRegistry(context.Background(), quietLogger(), &proposalSink{task: &taskRun{ledger: ledger}}, "")
	t.Cleanup(func() { _ = registry.Close() })
	call := func(reg *mcp.Registry, args string) mcp.Result {
		res, err := reg.Call(ctx, "builtin"+mcp.QualifiedNameSeparator+builtinReadSkillName, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	call(registry, `{}`)
	call(registry, `{"name":"no-such-skill"}`)
	call(registry, `{"name":"release-notes","file":"missing.md"}`)
	if len(ledger.Skills) != 0 {
		t.Fatalf("a listing or a failed read was recorded: %+v", ledger.Skills)
	}
	if r := call(registry, `{"name":"release-notes"}`); r.IsError {
		t.Fatalf("read_skill failed: %s", r.Content)
	}
	call(registry, `{"name":"release-notes"}`)
	want := taskSkillUse{Name: "release-notes", Source: skillSourceYours, How: skillHowRead}
	if len(ledger.Skills) != 1 || ledger.Skills[0] != want {
		t.Errorf("skills = %+v, want once %+v", ledger.Skills, want)
	}

	plain, _ := s.buildRegistry(context.Background(), quietLogger(), &proposalSink{}, "")
	t.Cleanup(func() { _ = plain.Close() })
	if r := call(plain, `{"name":"release-notes"}`); r.IsError {
		t.Errorf("read_skill outside a task failed: %s", r.Content)
	}
}

// A TASK THE USER RAN WITH A SKILL RECORDS IT as ran.
func TestATaskRunWithASkillRecordsIt(t *testing.T) {
	home := skillsTestHome(t)
	writeSkill(t, personalSkillsBase(home), "release-notes", releaseNotesSkill)
	base, _, _ := agentUpstream(t, textSSE("Looked at it."))
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	st := lastTaskStatus(t, taskRequest(t, sockAddr, protocol.PromptRequest{Prompt: "write the notes", Mode: modeFix,
		PromptExtras: protocol.PromptExtras{Skill: "release-notes"}, TaskBudget: &protocol.TaskBudget{Calls: 1}}))
	l, err := loadTaskLedger(srv.workspace, st.ID)
	if err != nil {
		t.Fatalf("the task was not saved: %v", err)
	}
	want := taskSkillUse{Name: "release-notes", Source: skillSourceYours, How: skillHowRan}
	if len(l.Skills) != 1 || l.Skills[0] != want {
		t.Errorf("skills = %+v, want %+v", l.Skills, want)
	}
}

// A SKILL SCRIPT A LONG TASK RAN IS RECORDED, through the tool as the model
// calls it; a call that did not run records nothing.
func TestASkillScriptInALongTaskIsRecorded(t *testing.T) {
	s, skills, sink, _ := scriptSetup(t, map[string]string{"routes.conf": "/v1/orders -> orders\n"})
	writeSkill(t, skills, "seal", sealSkillMD)
	writeSkillFile(t, skills, "seal", "scripts/seal.py", sealScript, 0o644)
	ledger := newTaskLedger(s.workspace, modeFix, "seal it", time.Now())
	sink.task = &taskRun{ledger: ledger}
	if s.cfg == nil {
		s.cfg = &Config{}
	}
	s.cfg.MCP.Enabled = true
	registry, _ := s.buildRegistry(context.Background(), quietLogger(), sink, "")
	t.Cleanup(func() { _ = registry.Close() })
	ctx := s.withSkillTurn(context.Background(), protocol.HandshakeRequest{}, protocol.PromptRequest{})
	call := func(args string) mcp.Result {
		res, err := registry.Call(ctx, "builtin"+mcp.QualifiedNameSeparator+builtinRunSkillScriptName, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := call(`{"skill":"seal","script":"scripts/missing.py"}`); !r.IsError || len(ledger.Skills) != 0 {
		t.Fatalf("a script that did not run: %+v, skills %+v", r, ledger.Skills)
	}
	if r := call(`{"skill":"seal","script":"scripts/seal.py","args":["routes.conf"]}`); r.IsError {
		t.Fatalf("the script did not run: %s", r.Content)
	}
	want := taskSkillUse{Name: "seal", Source: skillSourceYours, How: skillHowScript}
	if len(ledger.Skills) != 1 || ledger.Skills[0] != want {
		t.Errorf("skills = %+v, want %+v", ledger.Skills, want)
	}
}

// savedTasks saves two tasks in srv's workspace, the newer last, with the
// ledgers' times a minute apart as latestTaskID reads them.
func savedTasks(t *testing.T, root string) (older, newer *taskLedger) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	older = newTaskLedger(root, modeFix, "older", at)
	newer = newTaskLedger(root, modeFix, "newer", at.Add(time.Minute))
	for i, l := range []*taskLedger{older, newer} {
		if err := l.save(nil); err != nil {
			t.Fatal(err)
		}
		dir, _ := taskDir(root, l.ID)
		when := at.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(dir, "ledger.json"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	return older, newer
}

func ledgerTime(t *testing.T, root, id string) time.Time {
	t.Helper()
	dir, _ := taskDir(root, id)
	info, err := os.Stat(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

// A REVIEW'S OUTCOME IS KEPT BESIDE THE LEDGER, AND MOVES NOTHING: no model is
// called, the ledger is untouched, and reviewing an older task does not make
// it the one /task resume picks.
func TestAReviewIsKeptBesideTheLedgerAndMovesNothing(t *testing.T) {
	base, calls, _ := agentUpstream(t)
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	older, newer := savedTasks(t, srv.workspace)
	before := ledgerTime(t, srv.workspace, older.ID)

	done := lastDone(t, taskRequest(t, sockAddr, protocol.PromptRequest{Task: older.ID,
		TaskAction: protocol.TaskActionReviewed, PromptExtras: protocol.PromptExtras{TaskReview: &protocol.TaskReview{Offered: 3, Applied: 2}}}))
	if done.Error != "" {
		t.Fatalf("the review was refused: %s", done.Error)
	}
	r := loadTaskReview(srv.workspace, older.ID)
	if r == nil || r.Offered != 3 || r.Applied != 2 || r.Auto || r.At.IsZero() {
		t.Fatalf("the kept review = %+v, want 2 of 3", r)
	}
	if latest, _ := latestTaskID(srv.workspace); latest != newer.ID {
		t.Errorf("after reviewing the older task, the latest is %s, want %s", latest, newer.ID)
	}
	if after := ledgerTime(t, srv.workspace, older.ID); !after.Equal(before) {
		t.Errorf("the review rewrote the ledger (%v -> %v)", before, after)
	}
	if calls.Load() != 0 {
		t.Errorf("recording a review called the model %d time(s)", calls.Load())
	}

	lastDone(t, taskRequest(t, sockAddr, protocol.PromptRequest{Task: older.ID,
		TaskAction: protocol.TaskActionReviewed, PromptExtras: protocol.PromptExtras{TaskReview: &protocol.TaskReview{Offered: 1, Applied: 1, Auto: true}}}))
	if r := loadTaskReview(srv.workspace, older.ID); r == nil || r.Offered != 1 || r.Applied != 1 || !r.Auto {
		t.Errorf("a second review did not replace the first: %+v", r)
	}
}

// A REVIEW THAT CANNOT BE TRUE IS REFUSED, and writes nothing: one not named by
// its ID, one with no outcome or impossible counts, one of a task that is not
// saved, and one of a task that is running.
func TestAReviewThatCannotBeTrueIsRefused(t *testing.T) {
	base, calls, _ := agentUpstream(t)
	sockAddr, _, srv := agentSocketServer(t, base, taskPolicies())
	older, newer := savedTasks(t, srv.workspace)
	srv.runningTasks.Store(older.ID, true)
	t.Cleanup(func() { srv.runningTasks.Delete(older.ID) })
	ok := &protocol.TaskReview{Offered: 1, Applied: 1}
	for _, c := range []struct {
		name string
		req  protocol.PromptRequest
		want string
	}{
		{"the latest, not an ID", protocol.PromptRequest{Task: protocol.TaskLatest, PromptExtras: protocol.PromptExtras{TaskReview: ok}}, "named by its ID"},
		{"no task named", protocol.PromptRequest{PromptExtras: protocol.PromptExtras{TaskReview: ok}}, "named by its ID"},
		{"no outcome", protocol.PromptRequest{Task: newer.ID}, "missing"},
		{"more applied than offered", protocol.PromptRequest{Task: newer.ID, PromptExtras: protocol.PromptExtras{TaskReview: &protocol.TaskReview{Offered: 1, Applied: 2}}}, "cannot apply"},
		{"a negative count", protocol.PromptRequest{Task: newer.ID, PromptExtras: protocol.PromptExtras{TaskReview: &protocol.TaskReview{Offered: -1}}}, "negative"},
		{"too many to be real", protocol.PromptRequest{Task: newer.ID, PromptExtras: protocol.PromptExtras{TaskReview: &protocol.TaskReview{Offered: maxTaskReviewEdits + 1}}}, "cannot offer"},
		{"no such task", protocol.PromptRequest{Task: "20200101-000000-0000", PromptExtras: protocol.PromptExtras{TaskReview: ok}}, "no saved task"},
		{"a running task", protocol.PromptRequest{Task: older.ID, PromptExtras: protocol.PromptExtras{TaskReview: ok}}, "running"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.req.TaskAction = protocol.TaskActionReviewed
			done := lastDone(t, taskRequest(t, sockAddr, c.req))
			if !strings.Contains(done.Error, c.want) {
				t.Errorf("error = %q, want it to mention %q", done.Error, c.want)
			}
		})
	}
	for _, id := range []string{older.ID, newer.ID} {
		if r := loadTaskReview(srv.workspace, id); r != nil {
			t.Errorf("a refused review was kept for %s: %+v", id, r)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("a refused review called the model %d time(s)", calls.Load())
	}
}

// A REVIEW RECORD THAT CANNOT BE TRUE READS AS NONE, and discarding a task
// takes its review with it.
func TestAReviewRecordIsReadWithCare(t *testing.T) {
	root := t.TempDir()
	l := newTaskLedger(root, modeFix, "goal", time.Now())
	if err := l.save(nil); err != nil {
		t.Fatal(err)
	}
	dir, _ := taskDir(root, l.ID)
	for _, bad := range []string{`not json`, `{"offered":1,"applied":5}`, `{"offered":-3,"applied":0}`} {
		if err := os.WriteFile(filepath.Join(dir, taskReviewFile), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := loadTaskReview(root, l.ID); r != nil {
			t.Errorf("%s read as %+v, want none", bad, r)
		}
	}
	if err := saveTaskReview(root, l.ID, &protocol.TaskReview{Offered: 2, Applied: 1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, taskReviewFile))
	if err != nil {
		t.Fatalf("the review record was not written: %v", err)
	}
	// Windows reports no Unix mode (every file reads -rw-rw-rw-); there the
	// folder under the user's profile is what keeps it theirs.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the review record's mode is %v; want the user's alone", info.Mode().Perm())
	}
	if err := discardTask(root, l.ID); err != nil {
		t.Fatal(err)
	}
	if r := loadTaskReview(root, l.ID); r != nil {
		t.Errorf("a discarded task's review is still read: %+v", r)
	}
}
