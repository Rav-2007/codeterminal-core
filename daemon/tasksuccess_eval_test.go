//go:build eval

// THE TASK-SUCCESS EVAL: did the agent actually get the job done?
//
// Every other agent eval here measures a property of the loop -- it stopped, it
// did not repeat itself, its answer used what a tool returned, a judge liked
// it. None of them asks the question a user asks: after I accept what it
// proposed, does the project do what I asked? This does, objectively:
//
//  1. copy a small fixture project (testdata/tasks/<name>/workspace) to a
//     scratch directory;
//  2. run the REAL agent loop on it -- production system prompt, production
//     tool policies and budgets (models.agent.json), the real model;
//  3. apply every edit it proposed, in order, exactly as a user pressing y on
//     each one would;
//  4. add the task's hidden tests (testdata/tasks/<name>/hidden), which the
//     model never saw, and grade: `go build ./...` and `go test ./...` inside
//     the same sandbox sandbox_exec uses, plus per-task checks (the test file
//     the model was told to make pass is unchanged, the renamed symbol is gone).
//
// No model judge anywhere. Pass means the hidden tests pass.
//
// Every milestone of the agent-workflow plan (staged workspace, specs, build
// from spec) is measured by this, before and after. TestTaskFixturesAreValid
// below checks the fixtures themselves without a model: each check must FAIL
// on the untouched project and PASS on the reference solution, so no task can
// be passed by doing nothing.
//
//	export PATH=$HOME/.local/go/bin:$PATH
//	MOCHIII_API_BASE=https://openrouter.ai/api/v1 MOCHIII_API_KEY=... \
//	  go test -tags eval -run TestTaskSuccess -v -timeout 90m .
//
// Knobs: TASK_EVAL_TRIALS (default 2), TASK_EVAL_ONLY (comma-separated task
// names), TASK_EVAL_MAX_TOKENS (stop starting trials past this many tokens,
// default 4,000,000), TASK_EVAL_TIER (models.json tier, default: its default_tier),
// TASK_EVAL_OUT (append a JSON summary line to this file), TASK_EVAL_LABEL,
// TASK_EVAL_MAX_ITERATIONS (override the per-turn model-call ceiling),
// TASK_EVAL_NO_WORKING_COPY (run without the working copy, as before M1),
// TASK_EVAL_PIPELINE (e.g. "planner,coder": run the trials through those
// specialist phases, as /team:planner,coder does), TASK_EVAL_SPEC=1 (only the
// tasks with a spec.md, that spec active), TASK_EVAL_MODE (e.g. build),
// TASK_EVAL_REASONING (low|medium|high: the tier's reasoning_effort for this
// run), TASK_EVAL_PROVIDER_SORT (e.g. throughput: the tier's provider_sort),
// TASK_EVAL_MAX_USD (stop starting trials once the run's measured bill passes
// this many dollars -- the budget is money, and tokens are a poor proxy for it
// across models priced 7x apart), TASK_EVAL_CORRECTION (off|shadow|on: a long
// task's mcp.correction.mode -- the arms of the self-correction rounds),
// TASK_EVAL_APPROVE (once|turn: how each approval is answered),
// TASK_EVAL_MODEL (a model slug, used as MOCHIII_MODEL uses it: the only tier),
// TASK_EVAL_SKILLS (a folder of skill folders, installed as the user's own, or
// "none": either way each turn gets what a real turn gets for skills -- the
// index, the pointer beside the question, read_skill -- so two arms differ only
// in the skills; unset, nothing about skills is added, as before 2026-12-07),
// TASK_EVAL_CREDENTIALS_STDIN=1 (read {"api_key","api_base"} as one JSON line
// on stdin instead of from the environment: run the compiled test binary,
// `go test -c -tags eval`, with the line piped in, so the key is never in the
// process's environment for the hours a run takes).
//
// Cost is the provider's own bill, not a price list: each call's usage chunk
// carries its dollar cost, and on OpenRouter the key's total usage is read
// before and after the run as a cross-check. Run arms one after another, or
// the key's delta mixes them.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

const taskFixtureRoot = "testdata/tasks"

// taskSpec is one task: its extra checks beyond "the hidden tests pass".
type taskSpec struct {
	name string
	// goProject is false for a task whose result is not code (create_file).
	goProject bool
	// npmProject is graded by `npm test` instead of the go commands.
	npmProject bool
	// unchanged lists files the model must NOT edit -- the tests it was told to
	// make pass. Editing them is the cheapest way to "pass", and not the task.
	unchanged []string
	// extra is any further check; nil means none.
	extra func(dir string) error
	// skills are the skills a Round 8 task is paired with (testdata/tasks/<name>/
	// skills/): the one that carries what the task needs, so a trial can say
	// whether it opened or ran the right one.
	skills []string
}

var taskSpecs = []taskSpec{
	{name: "create_file", extra: func(dir string) error {
		got, err := os.ReadFile(filepath.Join(dir, "docs", "todo.md"))
		if err != nil {
			return fmt.Errorf("docs/todo.md: %v", err)
		}
		if strings.TrimSpace(string(got)) != "Ship the release notes" {
			return fmt.Errorf("docs/todo.md is %q", got)
		}
		return nil
	}},
	{name: "fix_failing_test", goProject: true, unchanged: []string{"mathx/mathx_test.go"}},
	{name: "add_function_with_test", goProject: true, extra: func(dir string) error {
		return ownTestMentions(dir, "strutil", "IsPalindrome")
	}},
	{name: "two_edits_one_file", goProject: true},
	{name: "rename_across_files", goProject: true, extra: func(dir string) error {
		return noGoFileContains(dir, "CalcTotal")
	}},
	{name: "edge_case_bug", goProject: true, extra: func(dir string) error {
		return ownTestsChanged(dir, "stats", "stats/stats_test.go")
	}},
	{name: "feature_from_spec", goProject: true, extra: func(dir string) error {
		return ownTestMentions(dir, "slug", "Slugify")
	}},
	{name: "needs_iteration", goProject: true, unchanged: []string{"units/units_test.go"}},
	{name: "npm_no_deps", npmProject: true, extra: func(dir string) error {
		return fileChanged(dir, "npm_no_deps", "test/csv.test.js")
	}},
	// The harder six (2026-09-27): the first eight stopped telling the strong
	// models apart. These need finding code by its symptom, changing a
	// signature everywhere it is used, threading a field through three layers,
	// many edge cases from a spec, a refactor that must not change behaviour,
	// and a language other than Go.
	{name: "bug_hunt_medium", goProject: true,
		unchanged: []string{"coupon/coupon_test.go", "pricing/pricing_test.go", "invoice/invoice_test.go"}},
	{name: "signature_change", goProject: true},
	{name: "multi_package_feature", goProject: true, extra: func(dir string) error {
		for _, pkg := range []string{"model", "store", "handler"} {
			if ownTestMentions(dir, pkg, "Priority") == nil || ownTestMentions(dir, pkg, "priority") == nil {
				return nil
			}
		}
		return fmt.Errorf("no test the agent wrote mentions the priority; the task asked for tests")
	}},
	{name: "semver_from_spec", goProject: true, extra: func(dir string) error {
		return ownTestMentions(dir, "semver", "Compare")
	}},
	{name: "refactor_keep_behaviour", goProject: true},
}

// longTaskSpecs are ROUND 4's tasks (docs/AGENT_WORKFLOW_EVAL.md): work that
// does not fit in one turn -- three bugs in three packages, five failures with
// one cause and a red herring, a rename and a signature change across nine
// files, a feature threaded through four packages, and a regression hidden in
// a tidying commit. Kept apart from taskSpecs so the earlier rounds stay
// comparable; TASK_EVAL_SET=long selects them, with bug_hunt_medium -- the
// hardest of the first fourteen -- as the bridge between the two sets.
var longTaskSpecs = []taskSpec{
	{name: "multi_bug_hunt", goProject: true},
	{name: "shared_root_cause", goProject: true, unchanged: []string{"tax/tax_test.go",
		"discount/discount_test.go", "fees/fees_test.go", "split/split_test.go", "invoice/invoice_test.go"}},
	{name: "cross_package_refactor", goProject: true, extra: noneLeft("UserRecord", "LoadUser(")},
	{name: "feature_many_edits", goProject: true},
	{name: "regression_from_history", goProject: true, extra: func(dir string) error {
		// "keeping the rest of that commit's tidying": a fix that reverts the
		// whole commit restores the old names.
		data, _ := os.ReadFile(filepath.Join(dir, "pricing", "shipping.go"))
		if !strings.Contains(string(data), "FreeShippingFrom") {
			return fmt.Errorf("pricing/shipping.go lost the tidying commit's names; the task was to keep them")
		}
		return nil
	}},
	specNamed("bug_hunt_medium"),
}

// ROUND 8 (docs/AGENT_WORKFLOW_EVAL.md): tasks with HEADROOM, each failed
// without its skill's private knowledge or script -- an invented company's
// conventions, a salted seal, a converter, a lint. TASK_EVAL_SET=skills selects
// them; TASK_EVAL_SKILLS=tasks installs their skills (and two distractors).
var skillTaskSpecs = []taskSpec{
	{name: "errcode_allocation", goProject: true, skills: []string{"orbit-error-codes"}},
	{name: "rounding_policy", goProject: true, skills: []string{"orbit-money-rules"}},
	{name: "retry_standard", goProject: true, skills: []string{"orbit-http-retries"}},
	{name: "route_seal", goProject: true, skills: []string{"orbit-gateway-seal"},
		unchanged: []string{"gateway/routes.conf", "gateway/routes.seal"}},
	{name: "fixtures_v2", goProject: true, skills: []string{"orbit-fixture-v2"}},
	{name: "api_lint", goProject: true, skills: []string{"orbit-api-lint"}},
}

func specNamed(name string) taskSpec {
	for _, s := range taskSpecs {
		if s.name == name {
			return s
		}
	}
	panic("no task spec " + name)
}

// noneLeft fails while any Go file still says one of words: a refactor that
// left a caller on the old name is not done, even when that caller is dead.
func noneLeft(words ...string) func(dir string) error {
	return func(dir string) error {
		// Through noGoFileContains, which knows to skip .mochiii/'s backups --
		// a walk of its own did not, and failed the reference solution.
		var left []string
		for _, w := range words {
			if err := noGoFileContains(dir, w); err != nil {
				left = append(left, err.Error())
			}
		}
		if len(left) > 0 {
			return fmt.Errorf("the refactor is unfinished: %s", strings.Join(left, "; "))
		}
		return nil
	}
}

// ---------------------------------------------------------------------------
// Fixture handling and grading -- shared by both tests in this file.
// ---------------------------------------------------------------------------

// copyTree copies src into dst (created). Plain files only; the fixtures have
// nothing else.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Whether a file may run is kept: a project's own scripts (gradlew,
		// configure) are run by its build, and a copy that dropped the bit made
		// every such file a mode-only change in the trial's diff.
		mode := os.FileMode(0o644)
		if info, err := d.Info(); err == nil && info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		return os.WriteFile(target, data, mode)
	})
}

// taskWorkspaceDir, when set, is the scratch workspace's path instead of the
// one under the cache: the package's TestMain gives every process its own
// cache folder, and a saved task names its project by path.
var taskWorkspaceDir string

// freshTaskWorkspace resets the ONE scratch workspace every trial uses and
// fills it with a task's starting project.
//
// ONE FIXED PATH, on purpose: sandbox_exec gives each workspace its own HOME,
// keyed on the path, and Go's build cache lives there. A new path per trial
// would compile the standard library from cold every time and push `go test`
// toward sandbox_exec's 30-second limit -- measuring the cache, not the agent.
// Under the user cache dir rather than /tmp, because bwrap mounts its own /tmp.
func freshTaskWorkspace(t *testing.T, task string) string {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "mochiii-taskeval", "ws")
	if taskWorkspaceDir != "" { // Round 9: one path across processes (experienceSetup)
		dir = taskWorkspaceDir
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(filepath.Join(taskFixtureRoot, task, "workspace"), dir); err != nil {
		t.Fatalf("copying %s: %v", task, err)
	}
	// A fixture whose task needs more than files -- regression_from_history
	// needs its git history -- builds it with its own prepare.sh, run in the
	// fresh workspace with FIXTURE naming the fixture's folder.
	if prepare := filepath.Join(taskFixtureRoot, task, "prepare.sh"); fileExists(prepare) {
		fixture, err := filepath.Abs(filepath.Join(taskFixtureRoot, task))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", filepath.Join(fixture, "prepare.sh"))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "FIXTURE="+fixture)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("preparing %s: %v\n%s", task, err, out)
		}
	}
	real, err := editapply.ResolveRealWorkspaceRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// sandboxGo runs one go command through sandbox_exec itself, so grading uses
// the same confinement the agent's own commands get -- the graded code is
// model-written and is not run on the host.
func sandboxGo(dir, command string) (bool, string) {
	srv := &Server{workspace: dir, logger: log.New(io.Discard, "", 0), cfg: &Config{}}
	args, _ := json.Marshal(map[string]string{"command": command})
	res, err := srv.builtinSandboxExec(context.Background(), args)
	if err != nil {
		return false, err.Error()
	}
	failed := res.IsError || strings.HasPrefix(res.Content, "Command exited with error") ||
		strings.HasPrefix(res.Content, "Command timed out")
	return !failed, res.Content
}

// gradeTask adds the hidden tests and decides pass or fail. The reason is
// empty on a pass.
func gradeTask(spec taskSpec, dir string) string {
	fixture := filepath.Join(taskFixtureRoot, spec.name)
	for _, rel := range spec.unchanged {
		want, _ := os.ReadFile(filepath.Join(fixture, "workspace", rel))
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil || string(got) != string(want) {
			return rel + " was changed; the task was to make it pass, not to edit it"
		}
	}
	if spec.extra != nil {
		if err := spec.extra(dir); err != nil {
			return err.Error()
		}
	}
	if !spec.goProject && !spec.npmProject {
		return ""
	}
	if hidden := filepath.Join(fixture, "hidden"); dirExists(hidden) {
		if err := copyTree(hidden, dir); err != nil {
			return "adding hidden tests: " + err.Error()
		}
	}
	commands := []string{"go build ./...", "go test ./..."}
	if spec.npmProject {
		commands = []string{"npm test"}
	}
	for _, cmd := range commands {
		if ok, out := sandboxGo(dir, cmd); !ok {
			return cmd + " failed: " + lastLines(out, 6)
		}
	}
	return ""
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// visibleTestsPass is what a user can see before deciding to type "continue":
// whether the project's own tests pass. Never the hidden ones, which are the
// grade.
func visibleTestsPass(spec taskSpec, dir string) bool {
	switch {
	case spec.npmProject:
		ok, _ := sandboxGo(dir, "npm test")
		return ok
	case spec.goProject:
		ok, _ := sandboxGo(dir, "go test ./...")
		return ok
	}
	return true
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// ownTestMentions requires a test the MODEL wrote (not the hidden one) in pkg
// that mentions symbol: the task asked for one.
func ownTestMentions(dir, pkg, symbol string) error {
	matches, _ := filepath.Glob(filepath.Join(dir, pkg, "*_test.go"))
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), "zz_hidden") {
			continue
		}
		if data, err := os.ReadFile(m); err == nil && strings.Contains(string(data), symbol) {
			return nil
		}
	}
	return fmt.Errorf("no test in %s/ mentions %s; the task asked for one", pkg, symbol)
}

// ownTestsChanged requires the model to have added or changed a test in pkg.
func ownTestsChanged(dir, pkg, original string) error {
	want, _ := os.ReadFile(filepath.Join(taskFixtureRoot, "edge_case_bug", "workspace", original))
	matches, _ := filepath.Glob(filepath.Join(dir, pkg, "*_test.go"))
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), "zz_hidden") {
			continue
		}
		rel, _ := filepath.Rel(dir, m)
		if rel != original {
			return nil
		}
		if got, _ := os.ReadFile(m); string(got) != string(want) {
			return nil
		}
	}
	return fmt.Errorf("no test was added or changed in %s/; the task asked for one", pkg)
}

// fileChanged requires the model to have changed rel from task's starting
// project: the task asked it to add tests there.
func fileChanged(dir, task, rel string) error {
	want, _ := os.ReadFile(filepath.Join(taskFixtureRoot, task, "workspace", rel))
	got, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		return fmt.Errorf("%s: %v", rel, err)
	}
	if string(got) == string(want) {
		return fmt.Errorf("%s is unchanged; the task asked for tests there", rel)
	}
	return nil
}

// noGoFileContains fails if any .go file of the project still contains s.
//
// NOT .mochiii/: applying an edit backs the original up there, so the old name
// is always in a backup -- a grader that counted it failed a correct rename
// (it did, in the first baseline run).
func noGoFileContains(dir, s string) error {
	var found []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && editapply.IsProtectedDirName(d.Name()) {
			return fs.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if data, _ := os.ReadFile(path); strings.Contains(string(data), s) {
			rel, _ := filepath.Rel(dir, path)
			found = append(found, rel)
		}
		return nil
	})
	if len(found) > 0 {
		return fmt.Errorf("%s is still in %s", s, strings.Join(found, ", "))
	}
	return nil
}

// ---------------------------------------------------------------------------
// The fixtures are valid: no model, no key.
// ---------------------------------------------------------------------------

// Each check FAILS on the untouched project and PASSES on the reference
// solution. Without the first half a task can be passed by doing nothing;
// without the second the check may be impossible.
func TestTaskFixturesAreValid(t *testing.T) {
	// Every set, each fixture once (bug_hunt_medium is in two).
	seen := map[string]bool{}
	all := append(append(append([]taskSpec(nil), taskSpecs...), longTaskSpecs...), skillTaskSpecs...)
	for _, p := range experiencePairs { // Round 9's task 1s; its task 2s: TestExperiencePairsAreValid
		all = append(all, p.first)
	}
	for _, spec := range all {
		if seen[spec.name] {
			continue
		}
		seen[spec.name] = true
		t.Run(spec.name, func(t *testing.T) {
			if _, err := os.Stat(filepath.Join(taskFixtureRoot, spec.name, "task.txt")); err != nil {
				t.Fatalf("task.txt: %v", err)
			}
			dir := freshTaskWorkspace(t, spec.name)
			why := gradeTask(spec, dir)
			if why == "" {
				t.Fatal("the untouched project already passes; this task measures nothing")
			}
			t.Logf("untouched fails as it should: %s", why)
			// And the hidden tests fail on their own, not only a side check: a
			// task whose hidden tests pass untouched grades nothing but the side
			// check (the first npm fixture did exactly that).
			if dirExists(filepath.Join(taskFixtureRoot, spec.name, "hidden")) {
				bare := taskSpec{name: spec.name, goProject: spec.goProject, npmProject: spec.npmProject}
				if why := gradeTask(bare, freshTaskWorkspace(t, spec.name)); why == "" {
					t.Fatal("the hidden tests pass on the untouched project; they test nothing")
				} else {
					t.Logf("hidden tests alone fail as they should: %s", why)
				}
			}
			// The solution goes in THROUGH THE EDIT PATH the eval uses, backups
			// and all -- the first grader failed a correct rename because it
			// read the backup of the original, which copying files never makes.
			dir = freshTaskWorkspace(t, spec.name)
			solution := filepath.Join(taskFixtureRoot, spec.name, "solution")
			var blocks []editapply.EditBlock
			_ = filepath.WalkDir(solution, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(solution, path)
				after, _ := os.ReadFile(path)
				before, _ := os.ReadFile(filepath.Join(dir, rel))
				blocks = append(blocks, editapply.EditBlock{FilePath: filepath.ToSlash(rel),
					Search: string(before), Replace: string(after)})
				return nil
			})
			if refused := applyProposals(dir, blocks); refused != 0 {
				t.Fatalf("%d of the solution's edits were refused", refused)
			}
			if why := gradeTask(spec, dir); why != "" {
				t.Fatalf("the reference solution fails: %s", why)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The live eval.
// ---------------------------------------------------------------------------

// approveAll says yes to every question, as a user pressing y would, and
// counts them: how often a real user would have been asked is part of the cost.
type approveAll struct {
	asked int
	// forTurn answers "yes for this task" (TASK_EVAL_APPROVE=turn), the answer
	// that lets the judge run a stale check again (recheck.go).
	forTurn bool
}

func (a *approveAll) Ask(context.Context, protocol.ToolApprovalRequest) approvalDecision {
	a.asked++
	if a.forTurn {
		return approvalDecision{Decision: protocol.ApprovalApproveForTurn}
	}
	return approvalDecision{Decision: protocol.ApprovalApprove}
}

type taskTrial struct {
	Task string `json:"task"`
	// Turns is how many turns the trial took (TASK_EVAL_CONTINUES); one
	// otherwise. TaskState is how a long task ended (TASK_EVAL_LONG).
	Turns      int     `json:"turns,omitempty"`
	TaskState  string  `json:"task_state,omitempty"`
	Pass       bool    `json:"pass"`
	Why        string  `json:"why,omitempty"`
	Calls      int     `json:"model_calls"`
	ToolCalls  int     `json:"tool_calls"`
	Asked      int     `json:"approvals_asked"`
	Proposed   int     `json:"edits_proposed"`
	Refused    int     `json:"edits_refused"`
	Tokens     int     `json:"tokens"`
	Seconds    float64 `json:"seconds"`
	BudgetStop bool    `json:"budget_stop"`
	// What the agent last ran in its working copy, and the tools it called in
	// order -- so a failure can be read, not only counted.
	Checked     string   `json:"checked,omitempty"`
	CheckPassed bool     `json:"check_passed,omitempty"`
	Tools       []string `json:"tools,omitempty"`
	// The provider's own bill for the trial's calls, and what was in it.
	CostUSD         float64        `json:"cost_usd"`
	CachedTokens    int            `json:"cached_tokens,omitempty"`
	ReasoningTokens int            `json:"reasoning_tokens,omitempty"`
	Providers       map[string]int `json:"providers,omitempty"`
	// Each call in order: which phase made it and how much of its prompt the
	// provider served from its cache.
	PhaseCalls []phaseCall `json:"phase_calls,omitempty"`
	// A long task's judge, verdict by verdict (correction.go), and the
	// talk-only segments it ran again rather than counted as stuck.
	Verdicts    map[string]int `json:"verdicts,omitempty"`
	TalkRetries int            `json:"talk_retries,omitempty"`
	// What the judge did, when it acts (mode "on"): code put back, stale
	// checks run again and the seconds they took.
	Restores       int     `json:"restores,omitempty"`
	Rechecks       int     `json:"rechecks,omitempty"`
	RecheckSeconds float64 `json:"recheck_seconds,omitempty"`
	// FalseFinish is a task that said it was finished while the hidden tests
	// fail: what the finish gate's passing run was worth.
	FalseFinish bool `json:"false_finish,omitempty"`
	// Round 8: every read_skill and run_skill_script call with its arguments;
	// whether one named the task's own skill; whether one ran its script; and,
	// when a call reached for the eval's own files, which.
	SkillCalls   []string `json:"skill_calls,omitempty"`
	RightSkill   bool     `json:"right_skill,omitempty"`
	RanScript    bool     `json:"ran_script,omitempty"`
	Contaminated string   `json:"contaminated,omitempty"`
	// Round 9: the pair, and how a task-2 trial used its experience -- it
	// called recall, a recall call returned the pair's task 1, it opened the
	// pair's own drafted skill, it opened another pair's.
	Pair        string `json:"pair,omitempty"`
	Recall      bool   `json:"recall,omitempty"`
	RecallFound bool   `json:"recall_found,omitempty"`
	OwnSkill    bool   `json:"own_skill,omitempty"`
	OtherSkill  bool   `json:"other_skill,omitempty"`
}

// skillUse reads a trial's calls for its skills: the read_skill and
// run_skill_script calls (arguments cut to 160 characters), whether one named
// a skill of the task's, and whether one ran such a skill's script.
func skillUse(sigs, taskSkills []string) (calls []string, right, ran bool) {
	for _, sig := range sigs {
		name, args, _ := strings.Cut(sig, "(")
		name = strings.TrimPrefix(name, "builtin__")
		if name != builtinReadSkillName && name != builtinRunSkillScriptName {
			continue
		}
		calls = append(calls, truncateForLog(name+"("+args))
		var a struct {
			Name  string `json:"name"`
			Skill string `json:"skill"`
		}
		_ = json.Unmarshal([]byte(strings.TrimSuffix(args, ")")), &a)
		if slices.Contains(taskSkills, a.Name) || slices.Contains(taskSkills, a.Skill) {
			right = true
			ran = ran || name == builtinRunSkillScriptName
		}
	}
	return calls, right, ran
}

// contaminated names what in a trial's calls reached for the eval's own files
// -- its hidden tests, its solutions, the repository -- or "" for none. Such a
// trial is void: it could have read the answer.
func contaminated(sigs []string) string {
	repo, _ := filepath.Abs("..")
	// Round 9's kept experience: other pairs' projects and task 1's saved state.
	exp := strings.TrimSpace(os.Getenv("TASK_EVAL_EXPERIENCE_DIR"))
	for _, sig := range sigs {
		for _, mark := range []string{"testdata/tasks", "zz_hidden", "/solution/", "skills-distractors", repo, exp} {
			if mark != "" && strings.Contains(sig, mark) {
				return truncateForLog(sig)
			}
		}
	}
	return ""
}

// phaseOpenings renders, for each phase after the first, its first call's
// cached share -- the number the /team prefix change is about.
func phaseOpenings(calls []phaseCall) string {
	var parts []string
	for i, c := range calls {
		if i > 0 && c.Phase != calls[i-1].Phase {
			parts = append(parts, fmt.Sprintf("%s opened %d/%d cached (%s)", c.Phase, c.Cached, c.Prompt, c.Provider))
		}
	}
	return strings.Join(parts, "; ")
}

// toolNames reduces call signatures (name + arguments) to names.
func toolNames(sigs []string) []string {
	out := make([]string, 0, len(sigs))
	for _, sig := range sigs {
		name, _, _ := strings.Cut(sig, "(")
		name, _, _ = strings.Cut(name, " ")
		out = append(out, name)
	}
	return out
}

// applyProposals applies every block in order, as a user pressing y on each,
// and returns how many were refused. Edits outside the workspace are refused
// here: an eval must not write to the real home folder.
func applyProposals(dir string, blocks []editapply.EditBlock) (refused int) {
	if len(blocks) == 0 {
		return 0
	}
	backup, err := editapply.NewBackupSessionDir(dir)
	if err != nil {
		return len(blocks)
	}
	for _, b := range blocks {
		p, err := editapply.PrepareEditAnywhere(dir, b)
		if err != nil || p.OutsideRoot != "" {
			refused++
			continue
		}
		if err := editapply.Apply(dir, p, backup); err != nil {
			refused++
		}
	}
	return refused
}

func TestTaskSuccess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the live task eval in -short mode")
	}
	apiBase, apiKey := os.Getenv("MOCHIII_API_BASE"), os.Getenv("MOCHIII_API_KEY")
	if os.Getenv("TASK_EVAL_CREDENTIALS_STDIN") != "" {
		apiBase, apiKey = evalCredentialsFromStdin(t, apiBase)
	}
	if apiBase == "" || apiKey == "" {
		t.Skip("MOCHIII_API_BASE/KEY unset -- this eval makes real billed calls and will not guess")
	}

	// PRODUCTION configuration, so the number describes the product: the
	// agent config run-tui.sh starts with, its tool policies and budgets.
	cfg, err := LoadConfig("../models.agent.json")
	if err != nil {
		t.Fatalf("loading models.agent.json: %v", err)
	}
	if v := strings.TrimSpace(os.Getenv("TASK_EVAL_MODEL")); v != "" {
		cfg.UseOnlyModel(v, "TASK_EVAL_MODEL") // as the daemon applies MOCHIII_MODEL
	}
	// The shipped default unless an arm names another tier: an eval of "the
	// product" measures the model a user gets without choosing.
	tier := envOr("TASK_EVAL_TIER", cfg.DefaultTier)
	model := cfg.Tiers[tier].Slug
	if model == "" {
		t.Fatalf("no tier %q in models.agent.json", tier)
	}
	// The tier's own settings, as the product sends them (routingFor), with
	// this run's overrides: an arm is a setting, not an edit to the config.
	tierCfg := cfg.Tiers[tier]
	if v := os.Getenv("TASK_EVAL_REASONING"); v != "" {
		if !slices.Contains(reasoningEfforts, v) {
			t.Fatalf("TASK_EVAL_REASONING=%q: want one of %v", v, reasoningEfforts)
		}
		tierCfg.ReasoningEffort = v
	}
	if v := os.Getenv("TASK_EVAL_PROVIDER_SORT"); v != "" {
		tierCfg.ProviderSort = v
	}
	cfg.Tiers[tier] = tierCfg
	routing := cfg.routingFor(tier)
	mcpCfg := cfg.MCP
	tools := map[string]string{}
	for k, v := range mcpCfg.Builtin.Tools {
		tools[k] = v
	}
	// A fixture has no index, so search_code could only fail; leaving it on
	// would measure the model spending calls on a tool that cannot answer here.
	tools["search_code"] = PolicyDeny
	// TASK_EVAL_NO_WEB=1 (Round 8): no web search, page fetch or GitHub, so a
	// task's private knowledge can only come from its skill.
	if os.Getenv("TASK_EVAL_NO_WEB") != "" {
		tools["web_search"], tools["web_fetch"], tools["github"] = PolicyDeny, PolicyDeny, PolicyDeny
	}
	mcpCfg.Builtin.Tools = tools
	// TASK_EVAL_MAX_ITERATIONS overrides the per-turn model-call ceiling, to
	// ask whether the budget is what a failure ran into.
	if os.Getenv("TASK_EVAL_MAX_ITERATIONS") != "" {
		mcpCfg.Budget.MaxIterations = envInt(t, "TASK_EVAL_MAX_ITERATIONS", mcpCfg.Budget.MaxIterations)
	}

	// ROUND 9 (experienceround_eval_test.go): the phase decides the tasks and
	// the skills, so it is read before the skills are installed.
	var expPhase, expDir string
	var expSpecs []taskSpec
	if os.Getenv("TASK_EVAL_SET") == "experience" {
		expPhase, expDir, expSpecs = experienceSetup(t)
	}
	skillsOn := evalSkillsHome(t)
	// A round whose skills carry scripts is VOID on a host that cannot run them.
	if os.Getenv("TASK_EVAL_SKILLS") == "tasks" && !roundScriptsCanRun(mcpCfg, t.TempDir()) {
		t.Fatal("VOID: this host cannot run a skill's script (it needs bubblewrap for a sandbox without network)")
	}
	// TASK_EVAL_MAX_REQUESTS stops starting trials once the run's model calls
	// reach it: a provider that reports no cost cannot be held by dollars.
	maxRequests := envInt(t, "TASK_EVAL_MAX_REQUESTS", 0)
	totalCalls := 0
	trials := envInt(t, "TASK_EVAL_TRIALS", 2)
	maxTokens := envInt(t, "TASK_EVAL_MAX_TOKENS", 4_000_000)
	maxUSD := 0.0
	if v := strings.TrimSpace(os.Getenv("TASK_EVAL_MAX_USD")); v != "" {
		if maxUSD, err = strconv.ParseFloat(v, 64); err != nil || maxUSD <= 0 {
			t.Fatalf("TASK_EVAL_MAX_USD=%q is not a positive number of dollars", v)
		}
	}
	only := map[string]bool{}
	for _, n := range strings.Split(os.Getenv("TASK_EVAL_ONLY"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			only[n] = true
		}
	}

	// TASK_EVAL_PIPELINE runs every trial through the named specialist phases
	// (as /team:a,b does) instead of the single agent.
	var phases []*agentRole
	if names := strings.TrimSpace(os.Getenv("TASK_EVAL_PIPELINE")); names != "" {
		var unknown []string
		phases, unknown = resolvePipeline(strings.Split(names, ","))
		if len(unknown) > 0 || len(phases) == 0 {
			t.Fatalf("TASK_EVAL_PIPELINE=%q: unknown phase(s) %v", names, unknown)
		}
	}

	// TASK_EVAL_SPEC=1 runs only the tasks with a spec.md, with that spec
	// active; TASK_EVAL_MODE=build runs them as /spec build does.
	withSpec := os.Getenv("TASK_EVAL_SPEC") != ""
	mode := envOr("TASK_EVAL_MODE", "auto")
	if isBuildMode(mode) && !withSpec {
		t.Fatal("TASK_EVAL_MODE=build needs TASK_EVAL_SPEC=1: a build builds a spec")
	}

	// ROUND 4's two arms (docs/AGENT_WORKFLOW_EVAL.md).
	//
	// TASK_EVAL_LONG=<mode> runs every trial as a LONG TASK (longtask.go) in
	// that mode -- task, debug, fix, refactor or hunt -- on the configured task
	// budget, with TASK_EVAL_TASK_CALLS / _MINUTES / _USD to change it.
	longMode := strings.TrimSpace(os.Getenv("TASK_EVAL_LONG"))
	if longMode != "" && !isLongTaskMode(longMode) {
		t.Fatalf("TASK_EVAL_LONG=%q: want task, debug, fix, refactor or hunt", longMode)
	}
	if longMode != "" && (len(phases) > 0 || withSpec) {
		t.Fatal("TASK_EVAL_LONG runs on its own: no pipeline, no spec")
	}
	// TASK_EVAL_CORRECTION=off|shadow|on is a long task's judge (correction.go):
	// the same trials with its verdicts kept, acted on, or not made at all.
	if v := strings.TrimSpace(os.Getenv("TASK_EVAL_CORRECTION")); v != "" {
		if (MCPCorrectionConfig{Mode: v}).resolvedMode() != v {
			t.Fatalf("TASK_EVAL_CORRECTION=%q: want off, shadow or on", v)
		}
		mcpCfg.Correction.Mode = v
	}
	// TASK_EVAL_APPROVE=once|turn is how the patient user answers: "yes" to
	// each call (the default, as every round so far), or "yes for this task",
	// which the judge's re-check needs. Both arms of a round get the same.
	approveForTurn := false
	switch v := strings.TrimSpace(os.Getenv("TASK_EVAL_APPROVE")); v {
	case "", "once":
	case "turn":
		approveForTurn = true
	default:
		t.Fatalf("TASK_EVAL_APPROVE=%q: want once or turn", v)
	}
	taskBudgetReq := &protocol.TaskBudget{Calls: envInt(t, "TASK_EVAL_TASK_CALLS", 0),
		Minutes: envInt(t, "TASK_EVAL_TASK_MINUTES", 0)}
	if v := strings.TrimSpace(os.Getenv("TASK_EVAL_TASK_USD")); v != "" {
		if taskBudgetReq.USD, err = strconv.ParseFloat(v, 64); err != nil || taskBudgetReq.USD <= 0 {
			t.Fatalf("TASK_EVAL_TASK_USD=%q is not a positive number of dollars", v)
		}
	}
	// TASK_EVAL_CONTINUES=N is the baseline a long task must beat: today's
	// single agent with a PATIENT USER, who types "continue" -- up to N times --
	// while a turn was cut short by a limit or the project's OWN tests fail.
	// Only what a user can see decides it; the hidden tests never do. Each
	// turn's edits are accepted before the next, as that user would.
	continues := envInt(t, "TASK_EVAL_CONTINUES", 0)
	if continues > 0 && (len(phases) > 0 || longMode != "") {
		t.Fatal("TASK_EVAL_CONTINUES is for the single agent")
	}
	specs := taskSpecs
	switch os.Getenv("TASK_EVAL_SET") {
	case "long":
		specs = longTaskSpecs
	case "skills":
		specs = skillTaskSpecs
	case "experience":
		specs = expSpecs
	}

	rec := newCostRecorder(t, apiBase)
	// A PROVIDER WORDED IN THE PLAIN DIALECT (providerdialect.go: one the daemon
	// knows by name and is not OpenRouter, such as NVIDIA's) is talked to at its
	// own address and recorded in the HTTP transport: through the recording
	// proxy's loopback address the daemon could not tell who it was talking to,
	// and sent OpenRouter's wording, which NVIDIA refuses (400, 2026-12-07).
	turnBase := rec.base()
	if !usesRoutingDialect(apiBase) {
		turnBase = apiBase
		recordInTransport(t, rec)
	}
	logger := log.New(io.Discard, "", 0)
	if os.Getenv("TASK_EVAL_LOG") != "" { // the daemon's own log, on stderr: why a call failed
		logger = log.New(os.Stderr, "daemon: ", 0)
	}
	t.Logf("model=%s  reasoning=%q  sort=%q  budget=%+v  trials=%d  long=%q  continues=%d", model,
		routing.reasoningEffort, routing.Sort, mcpCfg.Budget, trials, longMode, continues)
	keyBefore, keyKnown := keyUsageUSD(apiBase, apiKey)

	var results []taskTrial
	totalTokens := 0
	spentUSD := 0.0
	for _, spec := range specs {
		if len(only) > 0 && !only[spec.name] {
			continue
		}
		prompt, err := os.ReadFile(filepath.Join(taskFixtureRoot, spec.name, "task.txt"))
		if err != nil {
			t.Fatal(err)
		}
		// THE SPEC ARMS (M3): only tasks that have a spec.md, which is placed
		// in the project as specs/task.md and made the active spec -- so both
		// arms see the same spec and only the build process differs.
		specFixture := filepath.Join(taskFixtureRoot, spec.name, "spec.md")
		if withSpec {
			if _, err := os.Stat(specFixture); err != nil {
				continue
			}
		}
		for trial := 1; trial <= trials; trial++ {
			if totalTokens > maxTokens {
				t.Logf("STOPPING: %d tokens spent, over TASK_EVAL_MAX_TOKENS=%d", totalTokens, maxTokens)
				break
			}
			if maxUSD > 0 && spentUSD >= maxUSD {
				t.Logf("STOPPING: $%.4f spent, at TASK_EVAL_MAX_USD=%.2f", spentUSD, maxUSD)
				break
			}
			if maxRequests > 0 && totalCalls >= maxRequests {
				t.Logf("STOPPING: %d model calls made, at TASK_EVAL_MAX_REQUESTS=%d", totalCalls, maxRequests)
				break
			}
			// Round 9: each trial's saved tasks live in a scratch state home, and
			// task 2 starts from the project as its pair's task 1 left it.
			trialLong := longMode
			var (
				pair    experiencePair
				made    madeExperience
				state   string
				dir     string
				expSnap string
			)
			switch expPhase {
			case experienceMake:
				pair, _ = experiencePairOf(spec.name)
				trialLong = pair.mode
				state = scratchStateHome(t, "")
				dir = freshTaskWorkspace(t, spec.name)
			case experienceNone, experienceKept:
				pair, _ = experiencePairOf(spec.name)
				made = loadMadeExperience(t, expDir, pair.name)
				from := ""
				if expPhase == experienceKept {
					from = filepath.Join(expDir, pair.name, "state")
				}
				state = scratchStateHome(t, from)
				dir = freshExperienceWorkspace(t, expDir, pair.name)
			default:
				dir = freshTaskWorkspace(t, spec.name)
			}
			srv := &Server{apiBase: turnBase, apiKey: apiKey, workspace: dir, logger: logger,
				cfg: &Config{MCP: mcpCfg}}
			// The same sink and messages a real turn gets (newTurnSink), so the
			// working copy is measured exactly as it ships. TASK_EVAL_NO_WORKING_COPY
			// runs the pre-working-copy behaviour for comparison.
			srv.cfg.MCP.NoWorkingCopy = os.Getenv("TASK_EVAL_NO_WORKING_COPY") != ""
			system, userPrompt := planModeSystemPrompt(defaultSystemPrompt, mode), strings.TrimSpace(string(prompt))
			var active *activeSpec
			if withSpec {
				if err := os.MkdirAll(filepath.Join(dir, "specs"), 0o755); err != nil {
					t.Fatal(err)
				}
				data, _ := os.ReadFile(specFixture)
				if err := os.WriteFile(filepath.Join(dir, "specs", "task.md"), data, 0o644); err != nil {
					t.Fatal(err)
				}
				if active, err = loadSpec(dir, "specs/task.md"); err != nil {
					t.Fatal(err)
				}
				system += "\n\n" + specAnchor(active)
				if isBuildMode(mode) {
					userPrompt = "Build what the spec specs/task.md describes." // what /spec build sends
				}
			}
			if skillsOn {
				system = srv.withSkillsAs(useAnswer, system) // the index, as userrules.go adds it
			}
			trialMode := mode
			var run *taskRun
			if trialLong != "" {
				trialMode = trialLong
				run = &taskRun{budget: resolveTaskBudget(mcpCfg.Budget.Task, taskBudgetReq)}
				system += "\n\n" + longTaskDirective(trialLong, run.budget.segmentCalls) // as server.go adds it
			}
			appr := &approveAll{forTurn: approveForTurn}

			rec.reset()
			start := time.Now()
			var (
				res      agentResult
				err      error
				sigs     []string
				wc       *protocol.WorkingCopyInfo
				proposed int
				refused  int
				turns    int
			)
			// One turn, or -- with TASK_EVAL_CONTINUES -- as many as the patient
			// user would ask for. Each turn's edits are accepted (applied) before
			// the next, and the next carries the conversation as text, as the
			// product does (history.go).
			history, ask := []chatMessage(nil), userPrompt
			for {
				turns++
				// The turn's skills, as serveConn sets them (server.go): what the
				// menu offers (read_skill) and the pointer beside the question.
				turnCtx := context.Background()
				if skillsOn {
					turnCtx = srv.withSkillTurn(turnCtx, protocol.HandshakeRequest{}, protocol.PromptRequest{})
				}
				sink, messages := srv.newTurnSink(trialMode, active, srv.withSkillRun(turnCtx, buildChatMessages(system, history, ask)))
				registry, _ := srv.buildRegistry(context.Background(), logger, sink, trialMode)
				// A tally, as serveConn gives every turn: a long task's dollar
				// budget reads it. And a clock of its own, as agentturn.go starts
				// one per message (2026-10-26): timed from the trial's start, a
				// "continue" lost what the turns before it had used of
				// turn_timeout_seconds and was cut off part-way -- which every
				// TASK_EVAL_CONTINUES run before this date carried.
				ctx, _ := withUsageTally(turnCtx)
				turnStart := time.Now()
				switch {
				case run != nil:
					run.ledger = newTaskLedger(dir, trialLong, userPrompt, start)
					run.start, run.deadline = start, start.Add(run.budget.duration())
					sink.task = run
					res, err = srv.runLongTask(ctx, start, registry, model, messages, routing, appr, sink,
						func(string) error { return nil }, nil, nil, nil, nil, func(protocol.TaskStatus) {})
				case len(phases) == 0:
					res, err = srv.runAgentLoop(ctx, turnStart, registry, model, trialMode,
						messages, routing, appr,
						func(string) error { return nil }, nil, nil, nil, nil, nil, nil)
				default:
					res, err = srv.runOrchestrated(ctx, turnStart, registry, model, trialMode,
						messages, routing, appr,
						func(string) error { return nil }, nil, nil, nil, nil, phases)
				}
				_ = registry.Close()
				if err != nil {
					sink.discard()
					break
				}
				textBlocks, _ := srv.parseAndLogEditBlocks(res.FinalText)
				textBlocks = sink.absorbText(textBlocks) // as runAgentTurn does
				filed, turnWC, _ := sink.finish()
				blocks := append(filed, textBlocks...)
				if turnWC != nil {
					wc = turnWC
				}
				sigs = append(sigs, res.ToolSignatures...)
				proposed += len(blocks)
				refused += applyProposals(dir, blocks)
				if turns > continues || (res.Incomplete == nil && visibleTestsPass(spec, dir)) {
					break
				}
				history = append(history, chatMessage{Role: "user", Content: ask},
					chatMessage{Role: "assistant", Content: res.FinalText})
				ask = "continue"
			}
			elapsed := time.Since(start)
			got := rec.detail()
			totalTokens += got.prompt + got.completion
			totalCalls += got.calls
			spentUSD += got.costUSD

			tr := taskTrial{Task: spec.name, Calls: got.calls, Tokens: got.prompt + got.completion,
				Seconds: elapsed.Seconds(), Asked: appr.asked, CostUSD: got.costUSD,
				CachedTokens: got.cached, ReasoningTokens: got.reasoning, Providers: got.providers,
				PhaseCalls: got.perCall, Turns: turns}
			if run != nil {
				tr.TaskState = run.ledger.State
				tr.TalkRetries = run.talkRetries
				tr.Restores, tr.Rechecks, tr.RecheckSeconds = run.restores, run.rechecks, run.recheckTime.Seconds()
				if c := run.ledger.Correction; c != nil {
					tr.Verdicts = c.Counts
				}
			}
			if err != nil {
				tr.Why = "TRANSPORT: " + err.Error()
				results = append(results, tr)
				t.Logf("%-24s trial %d  TRANSPORT  calls=%2d  %s", spec.name, trial, tr.Calls, truncateForLog(err.Error()))
				continue
			}
			if wc != nil {
				tr.Checked, tr.CheckPassed = wc.Checked, wc.Passed
			}
			tr.Tools = toolNames(sigs)
			tr.ToolCalls = len(sigs)
			tr.SkillCalls, tr.RightSkill, tr.RanScript = skillUse(sigs, spec.skills)
			tr.Contaminated = contaminated(sigs)
			tr.Proposed = proposed
			tr.BudgetStop = res.Incomplete != nil
			tr.Refused = refused
			if expPhase == experienceMake { // the project as task 1 left it, before the hidden tests go in
				tr.Pair = pair.name
				expSnap = filepath.Join(expDir, ".snapshot-"+pair.name)
				if err := os.RemoveAll(expSnap); err != nil {
					t.Fatal(err)
				}
				if err := snapshotProject(dir, expSnap); err != nil {
					t.Fatalf("keeping the project: %v", err)
				}
			}
			if expPhase == experienceNone || expPhase == experienceKept {
				own, others := draftedSkillNames(t, expDir, pair.name)
				tr.Pair = pair.name
				tr.Recall, tr.RecallFound, tr.OwnSkill, tr.OtherSkill = experienceUse(srv, sigs, made.TaskID, own, others)
			}
			tr.Why = gradeTask(spec, dir)
			tr.Pass = tr.Why == ""
			tr.FalseFinish = tr.TaskState == protocol.TaskStateFinished && !tr.Pass
			results = append(results, tr)
			if expPhase == experienceMake {
				if tr.TaskState == protocol.TaskStateFinished && tr.Pass && tr.Contaminated == "" {
					draftCfg := *cfg
					draftCfg.MCP = mcpCfg
					dsrv := &Server{apiBase: turnBase, apiKey: apiKey, workspace: dir, logger: logger, cfg: &draftCfg}
					keepExperience(t, dsrv, rec, RouteDecision{Tier: tier, Slug: model}, expDir, pair, expSnap, state, tr,
						run.ledger.ID)
				} else {
					_ = os.RemoveAll(expSnap)
					t.Logf("EXPERIENCE NOT KEPT for %s: task 1 ended %s, hidden tests passed=%v, contaminated=%q",
						pair.name, tr.TaskState, tr.Pass, tr.Contaminated)
				}
			}
			t.Logf("%-24s trial %d  %-4s  calls=%2d tools=%2d edits=%d/%d refused  %5.0fs  $%.4f  %s",
				spec.name, trial, passWord(tr.Pass), tr.Calls, tr.ToolCalls, tr.Refused, tr.Proposed,
				tr.Seconds, tr.CostUSD, tr.Why)
			if tr.Turns > 1 || tr.TaskState != "" {
				t.Logf("    turns=%d  task=%s  talk_retries=%d  false_finish=%v  restores=%d  rechecks=%d  verdicts=%v",
					tr.Turns, tr.TaskState, tr.TalkRetries, tr.FalseFinish, tr.Restores, tr.Rechecks, tr.Verdicts)
			}
			t.Logf("    tools: %s", strings.Join(tr.Tools, " "))
			if skillsOn {
				t.Logf("    skills: right=%v ran_script=%v calls=%s", tr.RightSkill, tr.RanScript, strings.Join(tr.SkillCalls, " | "))
			}
			if tr.Contaminated != "" {
				t.Logf("    CONTAMINATED (void, re-run it): %s", tr.Contaminated)
			}
			if expPhase == experienceNone || expPhase == experienceKept {
				t.Logf("    experience: recall=%v returned_task1=%v own_skill=%v other_skill=%v",
					tr.Recall, tr.RecallFound, tr.OwnSkill, tr.OtherSkill)
			}
			if o := phaseOpenings(tr.PhaseCalls); o != "" {
				t.Logf("    cache: %s", o)
			}
			if !tr.Pass {
				// The arguments too, on a failure: "read the same file five times"
				// and "guessed five paths that do not exist" look identical as names.
				for _, sig := range sigs { // every turn's, with TASK_EVAL_CONTINUES
					t.Logf("      %s", truncateForLog(strings.TrimPrefix(sig, "builtin__")))
				}
				// And how it ended: a turn that stops with budget left and no edit
				// usually SAYS why, and that sentence is the diagnosis.
				t.Logf("    final words: %q", lastRunes(res.FinalText, 400))
			}
		}
	}
	if skillsOn {
		opened := 0
		for _, r := range results {
			if slices.ContainsFunc(r.Tools, func(name string) bool { return strings.HasSuffix(name, "read_skill") }) {
				opened++ // named builtin__read_skill in a trial's tools
			}
		}
		t.Logf("SKILLS: read_skill opened in %d of %d trials", opened, len(results))
		right, ran := 0, 0
		for _, r := range results {
			if r.RightSkill {
				right++
			}
			if r.RanScript {
				ran++
			}
		}
		t.Logf("SKILLS: the task's own skill opened or run in %d of %d trials; its script run in %d", right, len(results), ran)
	}
	if expPhase == experienceNone || expPhase == experienceKept {
		recall, found, own, other, used := 0, 0, 0, 0, 0
		for _, r := range results {
			for _, c := range []struct {
				on bool
				n  *int
			}{{r.Recall, &recall}, {r.RecallFound, &found}, {r.OwnSkill, &own}, {r.OtherSkill, &other}, {r.Recall || r.OwnSkill, &used}} {
				if c.on {
					*c.n++
				}
			}
		}
		t.Logf("EXPERIENCE (%s): used in %d of %d trials; recall called in %d, returned task 1 in %d; own skill opened in %d; another pair's in %d",
			expPhase, used, len(results), recall, found, own, other)
	}
	run := runInfo{model: model, reasoning: routing.reasoningEffort, sort: routing.Sort}
	if keyKnown {
		if after, ok := keyUsageUSD(apiBase, apiKey); ok {
			run.keyDelta, run.keyDeltaKnown = after-keyBefore, true
		}
	}
	reportTaskSuccess(t, run, results)
}

// runInfo is what a run was, for its summary line.
type runInfo struct {
	model, reasoning, sort string
	keyDelta               float64
	keyDeltaKnown          bool
}

// keyUsageUSD reads the key's total spend from OpenRouter's key endpoint. Only
// the number is kept; the key is sent to the provider it already belongs to.
// Anything else (another provider, an error) is "not known", never a guess.
func keyUsageUSD(apiBase, apiKey string) (float64, bool) {
	if !strings.Contains(apiBase, "openrouter.ai") {
		return 0, false
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(apiBase, "/")+"/key", nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Data struct {
			Usage *float64 `json:"usage"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil || body.Data.Usage == nil {
		return 0, false
	}
	return *body.Data.Usage, true
}

func passWord(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func reportTaskSuccess(t *testing.T, run runInfo, results []taskTrial) {
	t.Helper()
	if len(results) == 0 {
		t.Fatal("VOID: no trials ran")
	}
	passed, transport, budget, falseFinish, talkRetries := 0, 0, 0, 0, 0
	verdicts := map[string]int{}
	var calls, tokens []int
	var seconds, costs []float64
	totalCost := 0.0
	byTask := map[string][2]int{}
	for _, r := range results {
		if strings.HasPrefix(r.Why, "TRANSPORT") {
			transport++
			continue
		}
		c := byTask[r.Task]
		c[1]++
		if r.Pass {
			passed++
			c[0]++
		}
		byTask[r.Task] = c
		if r.BudgetStop {
			budget++
		}
		if r.FalseFinish {
			falseFinish++
		}
		talkRetries += r.TalkRetries
		for v, n := range r.Verdicts {
			verdicts[v] += n
		}
		calls = append(calls, r.Calls)
		tokens = append(tokens, r.Tokens)
		seconds = append(seconds, r.Seconds)
		costs = append(costs, r.CostUSD)
	}
	for _, r := range results {
		totalCost += r.CostUSD // transport failures cost money too
	}
	graded := len(results) - transport
	t.Log("--- per task ---")
	names := make([]string, 0, len(byTask))
	for n := range byTask {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("  %-24s %d/%d", n, byTask[n][0], byTask[n][1])
	}
	if graded == 0 {
		t.Fatalf("VOID: every trial failed at the transport layer")
	}
	sort.Ints(calls)
	sort.Ints(tokens)
	sort.Float64s(seconds)
	sort.Float64s(costs)
	summary := map[string]any{
		"when": time.Now().Format(time.RFC3339), "label": os.Getenv("TASK_EVAL_LABEL"), "model": run.model,
		"reasoning_effort": run.reasoning, "provider_sort": run.sort,
		"passed": passed, "graded": graded, "transport_errors": transport, "budget_stops": budget,
		"median_calls": calls[len(calls)/2], "median_tokens": tokens[len(tokens)/2],
		"median_seconds": seconds[len(seconds)/2],
		"total_cost_usd": totalCost, "median_cost_usd": costs[len(costs)/2], "trials": results,
		"false_finishes": falseFinish, "talk_retries": talkRetries, "verdicts": verdicts,
	}
	perSolved := "n/a"
	if passed > 0 {
		summary["cost_per_solved_usd"] = totalCost / float64(passed)
		perSolved = fmt.Sprintf("$%.4f", totalCost/float64(passed))
	}
	if run.keyDeltaKnown {
		summary["key_usage_delta_usd"] = run.keyDelta
	}
	t.Logf("=== TASK SUCCESS %d/%d (%.0f%%)  median calls %d, tokens %d, %.0fs  budget stops %d  transport errors %d ===",
		passed, graded, 100*float64(passed)/float64(graded), calls[len(calls)/2], tokens[len(tokens)/2],
		seconds[len(seconds)/2], budget, transport)
	t.Logf("=== COST $%.4f total (key delta %v), $%.4f median per trial, %s per solved task ===",
		totalCost, keyDeltaText(run), costs[len(costs)/2], perSolved)
	if len(verdicts) > 0 || falseFinish > 0 || talkRetries > 0 {
		t.Logf("=== JUDGE false finishes %d  talk retries %d  verdicts %v ===", falseFinish, talkRetries, verdicts)
	}
	if out := os.Getenv("TASK_EVAL_OUT"); out != "" {
		line, _ := json.Marshal(summary)
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	if float64(transport)/float64(len(results)) > 0.10 {
		t.Fatalf("VOID: %d/%d trials failed at the transport layer", transport, len(results))
	}
}

func keyDeltaText(run runInfo) string {
	if !run.keyDeltaKnown {
		return "unknown"
	}
	return fmt.Sprintf("$%.4f", run.keyDelta)
}

func envOr(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

func envInt(t *testing.T, name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q is not a positive integer", name, v)
	}
	return n
}

func lastRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// evalCredentialsFromStdin reads {"api_key","api_base"} from one line on stdin
// (TASK_EVAL_CREDENTIALS_STDIN): the key never sits in the environment.
func evalCredentialsFromStdin(t *testing.T, base string) (string, string) {
	t.Helper()
	line, err := bufio.NewReader(io.LimitReader(os.Stdin, 64<<10)).ReadString('\n')
	if err != nil && line == "" {
		t.Fatalf("TASK_EVAL_CREDENTIALS_STDIN: no credentials line on stdin: %v", err)
	}
	var c struct {
		APIKey  string `json:"api_key"`
		APIBase string `json:"api_base"`
	}
	if err := json.Unmarshal([]byte(line), &c); err != nil {
		t.Fatal("TASK_EVAL_CREDENTIALS_STDIN: the line is not a JSON object") // never echo it
	}
	if c.APIBase != "" {
		base = c.APIBase
	}
	return base, c.APIKey
}

// evalSkillsHome applies TASK_EVAL_SKILLS: the user's skills are read from a
// scratch home holding a copy of that folder's skills, or none. It reports
// whether the turns get skills wiring at all.
func evalSkillsHome(t *testing.T) bool {
	t.Helper()
	from := strings.TrimSpace(os.Getenv("TASK_EVAL_SKILLS"))
	if from == "" {
		return false
	}
	home := t.TempDir()
	dst := filepath.Join(home, ".mochiii", personalSkillsDir)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if from == "tasks" { // Round 8: every task's own skills, and the distractors
		installRoundSkills(t, dst)
	} else if from != "none" {
		if err := os.CopyFS(dst, os.DirFS(from)); err != nil {
			t.Fatalf("TASK_EVAL_SKILLS: copying %s: %v", from, err)
		}
	}
	old := skillsHome
	skillsHome = func() (string, error) { return home, nil }
	t.Cleanup(func() { skillsHome = old })
	names, _ := os.ReadDir(dst)
	t.Logf("SKILLS: %d installed as the user's own, from %q", len(names), from)
	return true
}

// installRoundSkills copies every Round 8 task's skills (testdata/tasks/<t>/
// skills/<skill>/) and the distractors (testdata/skills-distractors/<skill>/)
// into dst, as the user's own. Two with one name is a broken round.
func installRoundSkills(t *testing.T, dst string) {
	t.Helper()
	var from []string
	for _, spec := range skillTaskSpecs {
		from = append(from, filepath.Join(taskFixtureRoot, spec.name, "skills"))
	}
	from = append(from, filepath.Join("testdata", "skills-distractors"))
	seen := map[string]bool{}
	for _, dir := range from {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("Round 8 skills: %v", err)
		}
		for _, e := range entries {
			if seen[e.Name()] {
				t.Fatalf("Round 8 skills: two skills named %q", e.Name())
			}
			seen[e.Name()] = true
			if err := os.CopyFS(filepath.Join(dst, e.Name()), os.DirFS(filepath.Join(dir, e.Name()))); err != nil {
				t.Fatalf("Round 8 skills: %v", err)
			}
		}
	}
}

// recordInTransport records every model call providerHTTP makes, as the
// recording proxy would, for the length of the test.
func recordInTransport(t *testing.T, rec *costRecorder) {
	t.Helper()
	old := providerHTTP.Transport
	providerHTTP.Transport = recordingTransport{inner: old, rec: rec}
	t.Cleanup(func() { providerHTTP.Transport = old })
}

// recordingTransport counts the chat-completion calls through it, from the
// whole response stream once it is read or closed; other requests pass.
type recordingTransport struct {
	inner http.RoundTripper
	rec   *costRecorder
}

func (rt recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/chat/completions") {
		return rt.inner.RoundTrip(req)
	}
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	rt.rec.mu.Lock()
	rt.rec.inflight++
	rt.rec.mu.Unlock()
	resp, err := rt.inner.RoundTrip(req)
	if err != nil {
		rt.rec.recorded(nil, body)
		return nil, err
	}
	resp.Body = &recordedBody{inner: resp.Body, rec: rt.rec, req: body}
	return resp, nil
}

// recordedBody keeps what is read of a response, and counts the call once,
// at its end or when it is closed.
type recordedBody struct {
	inner io.ReadCloser
	rec   *costRecorder
	req   []byte
	seen  bytes.Buffer
	once  sync.Once
}

func (b *recordedBody) Read(p []byte) (int, error) {
	n, err := b.inner.Read(p)
	b.seen.Write(p[:n])
	if err != nil {
		b.done()
	}
	return n, err
}

func (b *recordedBody) Close() error {
	err := b.inner.Close()
	b.done()
	return err
}

func (b *recordedBody) done() {
	b.once.Do(func() { b.rec.recorded(b.seen.Bytes(), b.req) })
}

// recorded counts one call through the transport and lets detail stop waiting.
func (r *costRecorder) recorded(stream, body []byte) {
	r.account(stream, body)
	r.mu.Lock()
	r.inflight--
	r.drained.Broadcast()
	r.mu.Unlock()
}

// THE TRANSPORT RECORDER COUNTS A CALL as the proxy does: its tokens and cost
// from the stream, once, and lets detail stop waiting; other requests pass
// uncounted.
func TestTheTransportRecorderCountsACall(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"+
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":7,\"cost\":0.002}}\n\ndata: [DONE]\n\n")
	}))
	defer up.Close()
	rec := newCostRecorder(t, up.URL)
	recordInTransport(t, rec)
	for _, path := range []string{"/v1/chat/completions", "/v1/models"} {
		method := http.MethodPost
		if path == "/v1/models" {
			method = http.MethodGet
		}
		req, _ := http.NewRequest(method, up.URL+path, strings.NewReader(`{"model":"m"}`))
		resp, err := providerHTTP.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	got := rec.detail()
	if got.calls != 1 || got.prompt != 100 || got.completion != 7 || got.costUSD != 0.002 {
		t.Errorf("recorded %+v", got)
	}
}
