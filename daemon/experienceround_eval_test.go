//go:build eval

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// ROUND 9 (docs/AGENT_WORKFLOW_EVAL.md): experience. Each pair is one fixture
// project and two tasks of one kind: task 1 leaves a lesson, task 2 needs it in
// another place. TASK_EVAL_SET=experience with TASK_EVAL_EXPERIENCE selects
// the phase:
//
//   - make: task 1 of each pair, as a long task in the pair's mode. When the
//     finish gate accepted it and its hidden tests pass, the project as it was
//     left, the task's saved ledger with a review record saying every change was
//     kept, and the skill E3 drafts from it are kept in TASK_EVAL_EXPERIENCE_DIR.
//   - none: arm A. Task 2 on that project, with no saved task (so no recall) and
//     no skills.
//   - kept: arm B. Task 2 on that project, with task 1's saved task (so recall
//     is offered) and every pair's drafted skill installed as the user's own.
//
// Every trial reads and writes tasks in a scratch state home of its own
// (XDG_STATE_HOME), never the user's.

// experiencePair is one pair: its name, the mode task 1 runs in, and its tasks.
type experiencePair struct {
	name          string
	mode          string // the long-task mode a user would pick for task 1
	first, second taskSpec
}

var experiencePairs = []experiencePair{
	{name: "gen_codes", mode: "task",
		first: taskSpec{name: "gen_codes_1", goProject: true}, second: taskSpec{name: "gen_codes_2", goProject: true}},
	{name: "schema_steps", mode: "task",
		first: taskSpec{name: "schema_steps_1", goProject: true}, second: taskSpec{name: "schema_steps_2", goProject: true}},
	{name: "golden_update", mode: "task",
		first: taskSpec{name: "golden_update_1", goProject: true}, second: taskSpec{name: "golden_update_2", goProject: true}},
	{name: "money_rounding", mode: "fix",
		first: taskSpec{name: "money_rounding_1", goProject: true}, second: taskSpec{name: "money_rounding_2", goProject: true}},
	{name: "slice_alias", mode: "fix",
		first: taskSpec{name: "slice_alias_1", goProject: true}, second: taskSpec{name: "slice_alias_2", goProject: true}},
	{name: "tagged_checks", mode: "fix",
		first: taskSpec{name: "tagged_checks_1", goProject: true}, second: taskSpec{name: "tagged_checks_2", goProject: true}},
}

const (
	experienceMake = "make"
	experienceNone = "none"
	experienceKept = "kept"
)

// experiencePairOf is the pair a task of the round belongs to.
func experiencePairOf(task string) (experiencePair, bool) {
	for _, p := range experiencePairs {
		if p.first.name == task || p.second.name == task {
			return p, true
		}
	}
	return experiencePair{}, false
}

// experienceSetup is TASK_EVAL_EXPERIENCE and TASK_EVAL_EXPERIENCE_DIR,
// checked: the phase, the folder experience is kept in, and the tasks the
// phase runs.
func experienceSetup(t *testing.T) (phase, dir string, specs []taskSpec) {
	t.Helper()
	phase = strings.TrimSpace(os.Getenv("TASK_EVAL_EXPERIENCE"))
	dir = strings.TrimSpace(os.Getenv("TASK_EVAL_EXPERIENCE_DIR"))
	if !slices.Contains([]string{experienceMake, experienceNone, experienceKept}, phase) {
		t.Fatalf("TASK_EVAL_SET=experience needs TASK_EVAL_EXPERIENCE=make, none or kept, not %q", phase)
	}
	if dir == "" || !filepath.IsAbs(dir) {
		t.Fatalf("TASK_EVAL_SET=experience needs TASK_EVAL_EXPERIENCE_DIR, an absolute path, not %q", dir)
	}
	// The arms differ only in experience: the skills are the phase's, never a
	// caller's choice.
	skills := experienceNone
	if phase == experienceKept {
		skills = filepath.Join(dir, "skills")
		if !dirExists(skills) {
			t.Fatalf("VOID: no drafted skills in %s; run TASK_EVAL_EXPERIENCE=make first", skills)
		}
	}
	if v := os.Getenv("TASK_EVAL_SKILLS"); v != "" && v != skills {
		t.Fatalf("TASK_EVAL_SKILLS=%q: in Round 9 the phase decides the skills", v)
	}
	t.Setenv("TASK_EVAL_SKILLS", skills)
	// ONE PROJECT PATH FOR EVERY PROCESS. A saved task names its project by
	// path (taskRootDir, loadTaskLedger), and the package's TestMain gives each
	// process its own cache folder, where the workspace otherwise lives: task 2
	// would be another project, with nothing to recall. Outside the experience
	// folder, which the contamination check watches.
	ws := strings.TrimSpace(os.Getenv("TASK_EVAL_EXPERIENCE_WS"))
	if ws == "" || !filepath.IsAbs(ws) {
		t.Fatalf("TASK_EVAL_SET=experience needs TASK_EVAL_EXPERIENCE_WS, an absolute path, not %q", ws)
	}
	if rel, err := filepath.Rel(dir, ws); err == nil && !strings.HasPrefix(rel, "..") {
		t.Fatalf("TASK_EVAL_EXPERIENCE_WS=%s is inside the experience folder, which counts as contamination", ws)
	}
	old := taskWorkspaceDir
	taskWorkspaceDir = ws
	t.Cleanup(func() { taskWorkspaceDir = old })
	if os.Getenv("TASK_EVAL_LONG") != "" || os.Getenv("TASK_EVAL_CONTINUES") != "" {
		t.Fatal("Round 9 decides how each task runs: no TASK_EVAL_LONG, no TASK_EVAL_CONTINUES")
	}
	for _, p := range experiencePairs {
		if phase == experienceMake {
			specs = append(specs, p.first)
		} else {
			specs = append(specs, p.second)
		}
	}
	return phase, dir, specs
}

// madeExperience is what the make phase kept of one pair's task 1, in
// <dir>/<pair>/made.json.
type madeExperience struct {
	Pair    string  `json:"pair"`
	Mode    string  `json:"mode"`
	TaskID  string  `json:"task_id"`
	Calls   int     `json:"calls"`
	Tokens  int     `json:"tokens"`
	Seconds float64 `json:"seconds"`
	Applied int     `json:"applied"`
	// Skill is the accepted draft's name; "" when neither reply was a skill,
	// and arm B then runs the pair with recall only.
	Skill  string       `json:"skill"`
	Drafts []skillDraft `json:"drafts"`
}

// skillDraft is one reply to E3's draft call.
type skillDraft struct {
	Text    string `json:"text"`
	Name    string `json:"name,omitempty"`
	Problem string `json:"problem,omitempty"`
	Error   string `json:"error,omitempty"`
	Calls   int    `json:"calls"`
	Tokens  int    `json:"tokens"`
}

func loadMadeExperience(t *testing.T, dir, pair string) madeExperience {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, pair, "made.json"))
	if err != nil {
		t.Fatalf("VOID: no experience made for %s: %v", pair, err)
	}
	var m madeExperience
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("VOID: %s/made.json: %v", pair, err)
	}
	return m
}

// scratchStateHome points XDG_STATE_HOME at a new, empty folder for one
// trial, filled from a copy of from when it is not "". Saved tasks are read
// from and written there.
func scratchStateHome(t *testing.T, from string) string {
	t.Helper()
	home := t.TempDir()
	if from != "" {
		if err := os.CopyFS(home, os.DirFS(from)); err != nil {
			t.Fatalf("copying the saved tasks: %v", err)
		}
	}
	t.Setenv("XDG_STATE_HOME", home)
	return home
}

// freshExperienceWorkspace resets the one scratch workspace (freshTaskWorkspace's,
// so saved tasks name the same project) to the project as the pair's task 1
// left it.
func freshExperienceWorkspace(t *testing.T, dir, pair string) string {
	t.Helper()
	ws := freshTaskWorkspace(t, pairNamed(pair).first.name)
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(filepath.Join(dir, pair, "project"), ws); err != nil {
		t.Fatalf("copying %s's project: %v", pair, err)
	}
	return ws
}

func pairNamed(name string) experiencePair {
	for _, p := range experiencePairs {
		if p.name == name {
			return p
		}
	}
	panic("no experience pair " + name)
}

// snapshotProject copies the workspace as the task left it, before grading
// adds the hidden tests: every file but .mochiii/, which holds Mochiii's own
// backups of the edits it applied, not the project.
func snapshotProject(ws, to string) error {
	return filepath.WalkDir(ws, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(ws, path)
		if d.IsDir() && editapply.IsProtectedDirName(d.Name()) && rel != "." {
			return fs.SkipDir
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// keepExperience runs after a counted task 1: it records the review the
// person would have given (every change offered and applied), drafts the skill
// through E3's own path, and keeps the project, the saved task and the draft.
// srv is a server on the task's workspace with the product's tiers.
func keepExperience(t *testing.T, srv *Server, rec *costRecorder, d RouteDecision, dir string, pair experiencePair,
	snapshot, state string, tr taskTrial, taskID string) {
	t.Helper()
	realRoot, err := srv.realWorkspaceRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTaskReview(realRoot, taskID, &protocol.TaskReview{Offered: tr.Proposed, Applied: tr.Proposed},
		time.Now()); err != nil {
		t.Fatalf("recording the review: %v", err)
	}
	made := madeExperience{Pair: pair.name, Mode: pair.mode, TaskID: taskID, Calls: tr.Calls, Tokens: tr.Tokens,
		Seconds: tr.Seconds, Applied: tr.Proposed}
	var accepted []byte
	for try := 1; try <= 2 && accepted == nil; try++ {
		rec.reset()
		draft, problem, callErr := draftSkill(srv, d, taskID)
		got := rec.detail()
		sd := skillDraft{Calls: got.calls, Tokens: got.prompt + got.completion}
		switch {
		case callErr != "":
			sd.Error = callErr
		case draft == nil:
			sd.Error = "no draft in the reply"
		default:
			sd.Text, sd.Name, sd.Problem = string(draft.Files[0].Data), draft.Info.Name, problem
			if problem == "" {
				accepted = draft.Files[0].Data
				made.Skill = draft.Info.Name
			}
		}
		made.Drafts = append(made.Drafts, sd)
		// One line the runner counts (calls= and tokens=), then the text.
		t.Logf("DRAFT %d for %s: calls=%d tokens=%d name=%q problem=%q error=%q\n%s", try, pair.name, sd.Calls,
			sd.Tokens, sd.Name, sd.Problem, sd.Error, sd.Text)
	}
	out := filepath.Join(dir, pair.name)
	if err := os.RemoveAll(out); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(snapshot, filepath.Join(out, "project")); err != nil {
		t.Fatalf("keeping the project: %v", err)
	}
	if err := os.CopyFS(filepath.Join(out, "state"), os.DirFS(state)); err != nil {
		t.Fatalf("keeping the saved task: %v", err)
	}
	if accepted != nil {
		skill := filepath.Join(dir, "skills", made.Skill)
		if dirExists(skill) {
			// Two pairs' drafts with one name: the later is kept beside the
			// earlier, as a person adding it under another name would.
			made.Skill += "-2"
			accepted = bytes.Replace(accepted, []byte("name: "+strings.TrimSuffix(made.Skill, "-2")+"\n"),
				[]byte("name: "+made.Skill+"\n"), 1)
			skill = filepath.Join(dir, "skills", made.Skill)
		}
		if err := os.MkdirAll(skill, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skill, skillFileName), accepted, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.MarshalIndent(made, "", " ")
	if err := os.WriteFile(filepath.Join(out, "made.json"), append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("EXPERIENCE KEPT for %s: task %s, skill %q, in %s", pair.name, taskID, made.Skill, out)
}

// draftSkill asks for a skill from the task as the terminal's /task skill does,
// through serveSkillDraft, and returns the draft, why it is not a usable skill
// ("" when it is), or the error the reply carried.
func draftSkill(srv *Server, d RouteDecision, taskID string) (*protocol.SkillFetch, string, string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	req := protocol.PromptRequest{ProtocolVersion: protocol.ProtocolVersion, Prompt: "skill", Task: taskID,
		TaskAction: protocol.TaskActionSkill}
	if !srv.serveSkillDraft(context.Background(), enc, protocol.HandshakeRequest{}, req, d) {
		return nil, "", "the draft request was not served"
	}
	dec := json.NewDecoder(&buf)
	for {
		var tok protocol.TokenResponse
		if err := dec.Decode(&tok); err != nil {
			if err == io.EOF {
				return nil, "", "the reply ended without a draft"
			}
			return nil, "", err.Error()
		}
		if !tok.Done {
			continue
		}
		if tok.Error != "" {
			return nil, "", tok.Error
		}
		if tok.SkillDraft == nil || len(tok.SkillDraft.Files) != 1 {
			return nil, "", ""
		}
		return tok.SkillDraft, tok.SkillDraft.Info.Problem, ""
	}
}

// experienceUse is how a task-2 trial used its experience: whether it called
// recall, whether a recall call returned the pair's task 1 (asked again of the
// same saved tasks after the trial: recall is read-only and the trial saved
// none), whether it opened the pair's own drafted skill, and whether it opened
// another pair's.
func experienceUse(srv *Server, sigs []string, taskID, own string, others []string) (recall, found, ownSkill, other bool) {
	for _, sig := range sigs {
		name, args, _ := strings.Cut(sig, "(")
		name = strings.TrimPrefix(name, "builtin__")
		args = strings.TrimSuffix(args, ")")
		switch name {
		case builtinRecallName:
			recall = true
			if res, err := srv.builtinRecall(json.RawMessage(args), nil); err == nil && taskID != "" &&
				strings.Contains(res.Content, recalledTaskOpenTagPrefix+taskID) {
				found = true
			}
		case builtinReadSkillName:
			var a struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal([]byte(args), &a)
			ownSkill = ownSkill || (own != "" && a.Name == own)
			other = other || slices.Contains(others, a.Name)
		}
	}
	return recall, found, ownSkill, other
}

// draftedSkillNames is every pair's accepted skill but pair's own.
func draftedSkillNames(t *testing.T, dir, pair string) (own string, others []string) {
	t.Helper()
	for _, p := range experiencePairs {
		m := loadMadeExperience(t, dir, p.name)
		if p.name == pair {
			own = m.Skill
		} else if m.Skill != "" {
			others = append(others, m.Skill)
		}
	}
	return own, others
}

// ---------------------------------------------------------------------------
// Checks without a model.
// ---------------------------------------------------------------------------

// solutionBlocks is a fixture's solution as edits to dir, through the edit
// path the eval applies a model's edits with.
func solutionBlocks(t *testing.T, task, dir string) []editapply.EditBlock {
	t.Helper()
	solution := filepath.Join(taskFixtureRoot, task, "solution")
	var blocks []editapply.EditBlock
	err := filepath.WalkDir(solution, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(solution, path)
		after, _ := os.ReadFile(path)
		before, _ := os.ReadFile(filepath.Join(dir, rel))
		blocks = append(blocks, editapply.EditBlock{FilePath: filepath.ToSlash(rel), Search: string(before), Replace: string(after)})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return blocks
}

// EACH PAIR IS VALID: task 2's checks fail on the project untouched AND after
// task 1's reference solution (so task 1 cannot pass task 2), and pass after
// task 2's on top of it. Task 1 is an ordinary task: TestTaskFixturesAreValid
// checks it.
func TestExperiencePairsAreValid(t *testing.T) {
	for _, p := range experiencePairs {
		t.Run(p.name, func(t *testing.T) {
			for _, f := range []string{"task.txt"} {
				for _, task := range []string{p.first.name, p.second.name} {
					if !fileExists(filepath.Join(taskFixtureRoot, task, f)) {
						t.Fatalf("%s has no %s", task, f)
					}
				}
			}
			if dirExists(filepath.Join(taskFixtureRoot, p.second.name, "workspace")) {
				t.Fatalf("%s has a workspace; task 2 starts where task 1 left the project", p.second.name)
			}
			if why := gradeTask(p.second, freshTaskWorkspace(t, p.first.name)); why == "" {
				t.Fatal("task 2's checks pass on the untouched project")
			}
			dir := freshTaskWorkspace(t, p.first.name)
			if refused := applyProposals(dir, solutionBlocks(t, p.first.name, dir)); refused != 0 {
				t.Fatalf("%d of task 1's solution edits were refused", refused)
			}
			why := gradeTask(p.second, dir)
			if why == "" {
				t.Fatal("task 2's checks pass after task 1's solution: task 1 alone passes task 2")
			}
			t.Logf("after task 1's solution, task 2 fails as it should: %s", why)
			dir = freshTaskWorkspace(t, p.first.name)
			for _, task := range []string{p.first.name, p.second.name} {
				if refused := applyProposals(dir, solutionBlocks(t, task, dir)); refused != 0 {
					t.Fatalf("%d of %s's solution edits were refused", refused, task)
				}
			}
			if why := gradeTask(p.second, dir); why != "" {
				t.Fatalf("task 2's reference solution, after task 1's, fails: %s", why)
			}
		})
	}
}

// fakeMade makes the experience a make phase would keep for one pair, from
// the reference solution instead of a model: a finished task 1 saved for the
// project, with every change kept, and a drafted skill.
func fakeMade(t *testing.T, dir string, p experiencePair, skill string) {
	t.Helper()
	state := scratchStateHome(t, "")
	ws := freshTaskWorkspace(t, p.first.name)
	blocks := solutionBlocks(t, p.first.name, ws)
	if refused := applyProposals(ws, blocks); refused != 0 {
		t.Fatal("the solution was refused")
	}
	l := newTaskLedger(ws, p.mode, "task 1 of "+p.name, time.Now().Add(-time.Hour))
	l.State, l.Summary = protocol.TaskStateFinished, "Did task 1 of "+p.name+"."
	l.LastCheck = &taskCheck{Command: "go test ./...", Passed: true, AfterLastEdit: true}
	if err := l.save(blocks); err != nil {
		t.Fatal(err)
	}
	if err := saveTaskReview(ws, l.ID, &protocol.TaskReview{Offered: len(blocks), Applied: len(blocks)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, p.name)
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := snapshotProject(ws, filepath.Join(out, "project")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(out, "state"), os.DirFS(state)); err != nil {
		t.Fatal(err)
	}
	if skill != "" {
		if err := os.MkdirAll(filepath.Join(dir, "skills", skill), 0o700); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + skill + "\ndescription: What task 1 of " + p.name + " learned.\n---\n\n1. Do it.\n"
		if err := os.WriteFile(filepath.Join(dir, "skills", skill, skillFileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(madeExperience{Pair: p.name, Mode: p.mode, TaskID: l.ID, Skill: skill})
	if err := os.WriteFile(filepath.Join(out, "made.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// THE ARMS DIFFER IN THE MENU AS THE RULES SAY, set up exactly as a trial sets
// them up: arm A's turn offers neither recall nor read_skill; arm B's offers
// both, recall returns the pair's task 1 and nothing of another project, and
// the trial's state home is not the user's.
func TestExperienceArmsMenus(t *testing.T) {
	dir, ws := t.TempDir(), filepath.Join(t.TempDir(), "ws")
	old := taskWorkspaceDir
	taskWorkspaceDir = ws // as experienceSetup sets it, so fakeMade saves tasks for the same project
	t.Cleanup(func() { taskWorkspaceDir = old })
	for i, p := range experiencePairs {
		fakeMade(t, dir, p, fmt.Sprintf("drafted-%d", i))
	}
	p := experiencePairs[0]
	cfg, err := LoadConfig("../models.agent.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, arm := range []string{experienceNone, experienceKept} {
		t.Run(arm, func(t *testing.T) {
			t.Setenv("TASK_EVAL_EXPERIENCE", arm)
			t.Setenv("TASK_EVAL_EXPERIENCE_DIR", dir)
			t.Setenv("TASK_EVAL_EXPERIENCE_WS", ws)
			t.Setenv("TASK_EVAL_SKILLS", "")
			_, _, specs := experienceSetup(t)
			if specs[0].name != p.second.name {
				t.Fatalf("the phase runs %s first, want %s", specs[0].name, p.second.name)
			}
			skillsOn := evalSkillsHome(t)
			from := ""
			if arm == experienceKept {
				from = filepath.Join(dir, p.name, "state")
			}
			state := scratchStateHome(t, from)
			if real, _ := stateHome(); real != state {
				t.Fatalf("the trial's state home is %s, not its scratch %s", real, state)
			}
			proj := freshExperienceWorkspace(t, dir, p.name)
			if real, _ := filepath.EvalSymlinks(ws); proj != real {
				t.Fatalf("task 2's project is %s, not the one path task 1 saved its task for (%s)", proj, real)
			}
			mcpCfg := cfg.MCP
			srv := &Server{workspace: proj, logger: log.New(io.Discard, "", 0), cfg: &Config{MCP: mcpCfg}}
			system := defaultSystemPrompt
			if skillsOn {
				system = srv.withSkillsAs(useAnswer, system)
			}
			ctx := srv.withSkillTurn(context.Background(), protocol.HandshakeRequest{}, protocol.PromptRequest{})
			menu := func(mode string) []string {
				sink, _ := srv.newTurnSink(mode, nil, srv.withSkillRun(ctx, buildChatMessages(system, nil, "go")))
				t.Cleanup(sink.discard)
				registry, _ := srv.buildRegistry(context.Background(), srv.logger, sink, mode)
				t.Cleanup(func() { _ = registry.Close() })
				specs2, _, _ := srv.advertisedToolSpecsFor(ctx, registry, nil, "go", mode)
				var names []string
				for _, s := range specs2 {
					names = append(names, s.Function.Name)
				}
				return names
			}
			offers := func(names []string, tool string) bool {
				return slices.ContainsFunc(names, func(n string) bool { return strings.HasSuffix(n, tool) })
			}
			// Task 2 runs as an ordinary turn. Since 2026-12-09 recall is a long
			// task's tool (recall.go), so that turn offers it in neither arm; Round 9
			// ran on 06e6a1f, when arm B's ordinary turn offered it. A long task in
			// arm B still is.
			want := arm == experienceKept
			names := menu(modeAuto)
			if offers(names, builtinRecallName) || offers(names, builtinReadSkillName) != want {
				t.Fatalf("arm %s's ordinary turn offers recall=%v read_skill=%v, want false and %v: %v",
					arm, offers(names, builtinRecallName), offers(names, builtinReadSkillName), want, names)
			}
			if long := menu(modeFix); offers(long, builtinRecallName) != want {
				t.Fatalf("arm %s's long task offers recall=%v, want %v: %v", arm, offers(long, builtinRecallName), want, long)
			}
			if !want {
				return
			}
			m := loadMadeExperience(t, dir, p.name)
			own, others := draftedSkillNames(t, dir, p.name)
			if own != "drafted-0" || len(others) != len(experiencePairs)-1 {
				t.Fatalf("own skill %q, others %v", own, others)
			}
			if !strings.Contains(system, own) {
				t.Error("arm B's skills index does not list the pair's own skill")
			}
			sigs := []string{`builtin__recall({"query":"task 1 of gen_codes"})`, `builtin__read_skill({"name":"drafted-3"})`}
			recall, found, ownSkill, other := experienceUse(srv, sigs, m.TaskID, own, others)
			if !recall || !found || ownSkill || !other {
				t.Errorf("experienceUse = recall %v found %v own %v other %v", recall, found, ownSkill, other)
			}
			if _, found, _, _ := experienceUse(srv, sigs[:1], "20990101-000000-abcd", own, others); found {
				t.Error("recall's result was taken as another task")
			}
		})
	}
}
