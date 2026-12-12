package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// `mochiii jobs` (jobscli.go), with a fake timer and fixed time.

// fakeTimer is a jobTimer that records what it was asked.
type fakeTimer struct {
	unavailable, installErr error
	installs, removes       []string
	folderAtRemove          []bool // whether the job's folder was there when remove ran
	set                     map[string]bool
}

func (f *fakeTimer) available() error { return f.unavailable }
func (f *fakeTimer) install(j job, s schedule, dir string) error {
	f.installs = append(f.installs, j.Name+" | "+s.String()+" | "+dir)
	if f.installErr != nil {
		return f.installErr
	}
	f.set[j.Name] = true
	return nil
}
func (f *fakeTimer) remove(name string) error {
	dir, _ := jobDir(name)
	_, err := os.Stat(dir)
	f.folderAtRemove = append(f.folderAtRemove, err == nil)
	f.removes = append(f.removes, name)
	delete(f.set, name)
	return nil
}
func (f *fakeTimer) installed(name string) (bool, error) { return f.set[name], nil }
func (f *fakeTimer) describe(name string) string         { return "the test's timer for " + name }

// cliTest is the jobs commands' surroundings: a scratch home, a project in
// it, a person typing input at a terminal (or not), and the time fixed at a
// Thursday 08:00.
type cliTest struct {
	root     string
	timer    *fakeTimer
	out, err *bytes.Buffer
	applied  [][]string
	env      jobsEnv
}

func newCLITest(t *testing.T, input string, terminal bool) *cliTest {
	t.Helper()
	state := jobsTestHome(t)
	home := filepath.Dir(filepath.Dir(state))
	root := filepath.Join(home, "work", "api")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	c := &cliTest{root: root, timer: &fakeTimer{set: map[string]bool{}}, out: &bytes.Buffer{}, err: &bytes.Buffer{}}
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.Local)
	c.env = jobsEnv{in: strings.NewReader(input), out: c.out, err: c.err, terminal: terminal, timer: c.timer,
		now:     func() time.Time { return now },
		program: func() (string, error) { return testProgram, nil },
		environ: func() []string {
			return []string{"HOME=" + home, "PATH=/usr/bin:/bin", "MOCHIII_API_KEY=sk-in-the-shell", "LANG=C.UTF-8"}
		},
		applyEnv: func(env []string) error { c.applied = append(c.applied, env); return nil },
	}
	return c
}

func (c *cliTest) jobs(args ...string) int { return jobsMain(args, c.env) }

// addArgs is a valid `jobs add` for the test's project.
func (c *cliTest) addArgs(name string, more ...string) []string {
	return append([]string{"add", name, "--workspace", c.root, "--schedule", "weekdays 09:00", "-p", "Run the tests; say which fail.",
		"--allow", "run"}, more...)
}

func jobFolderExists(t *testing.T, name string) bool {
	t.Helper()
	dir, err := jobDir(name)
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Lstat(dir)
	return err == nil
}

// ADDING A JOB SHOWS WHAT IT WILL DO AND ASKS; y adds it and sets its timer.
// What the job keeps of the environment carries no key.
func TestAddingAJobShowsItAndAsksFirst(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	if code := c.jobs(c.addArgs("morning-tests")...); code != exitDone {
		t.Fatalf("exit %d\n%s%s", code, c.out, c.err)
	}
	for _, want := range []string{
		"A job for " + filepath.FromSlash("~/work/api") + ":",
		"morning-tests  weekdays at 09:00 (next: Thu 10 Dec 09:00)",
		`asks           "Run the tests; say which fail."`,
		"may            read and search the project, propose changes, run its build and tests in a private copy, sandboxed",
		"never          change your files, run a shell, read outside the project",
		"each run       stops at 500,000 tokens or 30 minutes, and within today's limit",
		"started by     the test's timer for morning-tests, while you are logged in",
		"Add it? [y/N] ",
		"Added. It runs next Thu 10 Dec 09:00",
	} {
		if !strings.Contains(c.out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, c.out)
		}
	}
	j, err := loadJob("morning-tests")
	if err != nil {
		t.Fatal(err)
	}
	if j.Root != c.root || j.Program != testProgram || j.Schedule != "weekdays 09:00" || j.MaxTokens != jobDefaultMaxTokens {
		t.Errorf("the job: %+v", j)
	}
	if slices.ContainsFunc(j.Env, func(kv string) bool { return strings.HasPrefix(kv, "MOCHIII_") }) {
		t.Errorf("the job keeps %v", j.Env)
	}
	dir, _ := jobDir("morning-tests")
	if want := "morning-tests | weekdays 09:00 | " + dir; !slices.Equal(c.timer.installs, []string{want}) {
		t.Errorf("the timer was asked %v", c.timer.installs)
	}

	again := newCLITestSameHome(t, c, "y\n")
	if code := again.jobs(again.addArgs("morning-tests")...); code != exitUsage || !strings.Contains(again.err.String(), "already exists") {
		t.Errorf("a second job by the name: exit %d, %s", code, again.err)
	}
}

// newCLITestSameHome is another command in the same home.
func newCLITestSameHome(t *testing.T, c *cliTest, input string) *cliTest {
	t.Helper()
	d := *c
	d.out, d.err = &bytes.Buffer{}, &bytes.Buffer{}
	d.env.in, d.env.out, d.env.err = strings.NewReader(input), d.out, d.err
	return &d
}

// ANYTHING BUT y ADDS NOTHING.
func TestAJobNotConfirmedIsNotAdded(t *testing.T) {
	for _, input := range []string{"n\n", "\n", "", "yes please\n", "Y es\n"} {
		c := newCLITest(t, input, true)
		if code := c.jobs(c.addArgs("nightly")...); code != exitDone || jobFolderExists(t, "nightly") || len(c.timer.installs) > 0 {
			t.Errorf("input %q: exit %d, folder %v, timer %v", input, code, jobFolderExists(t, "nightly"), c.timer.installs)
		}
	}
}

// WITHOUT A TERMINAL NOTHING IS ADDED: a job is made by a person who has read
// what it will do, never by a script or a model's command.
//
// Neuter check: drop `case !env.terminal` from jobsAdd.
func TestAddingAJobWithoutATerminalCreatesNothing(t *testing.T) {
	c := newCLITest(t, "y\n", false)
	if code := c.jobs(c.addArgs("nightly")...); code != exitError || !strings.Contains(c.err.String(), "needs you at a terminal") {
		t.Errorf("exit %d: %s", code, c.err)
	}
	if jobFolderExists(t, "nightly") || len(c.timer.installs) > 0 {
		t.Error("something was created")
	}
}

// WHAT A JOB CANNOT HAVE IS REFUSED, and nothing is created.
func TestAddRefusesWhatAJobCannotHave(t *testing.T) {
	for _, extra := range [][]string{
		{"--allow", "run,edit"}, {"--save", "x"}, {"--output", "json"}, {"--keep-daemon"}, {"--timeout", "3h"},
		{"--schedule", "every 30m"}, {"--max-tokens", "0"}, {"stray"}, {"--max-usd", "-1"},
	} {
		c := newCLITest(t, "y\n", true)
		if code := c.jobs(c.addArgs("nightly", extra...)...); code == exitDone || jobFolderExists(t, "nightly") {
			t.Errorf("%v: exit %d, created %v\n%s", extra, code, jobFolderExists(t, "nightly"), c.err)
		}
	}
	c := newCLITest(t, "y\n", true)
	if code := c.jobs("add", "nightly", "--workspace", c.root, "-p", "x"); code != exitUsage || !strings.Contains(c.err.String(), "needs its schedule") {
		t.Errorf("no schedule: exit %d, %s", code, c.err)
	}
	c = newCLITest(t, "y\n", true)
	if code := c.jobs("add", "nightly", "--workspace", c.root, "--schedule", "hourly"); code != exitUsage || !strings.Contains(c.err.String(), "needs its question") {
		t.Errorf("no question: exit %d, %s", code, c.err)
	}
	c = newCLITest(t, "y\n", true)
	if code := c.jobs("add", "Bad/Name", "--workspace", c.root, "--schedule", "hourly", "-p", "x"); code == exitDone {
		t.Error("a bad name was added")
	}
}

// NOT THE HOME FOLDER, OR ONE THAT HOLDS IT: a job's project is all it reads.
func TestAddRefusesTheHomeFolder(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	home := os.Getenv("HOME")
	for _, ws := range []string{home, filepath.Dir(home)} {
		if code := c.jobs("add", "nightly", "--workspace", ws, "--schedule", "hourly", "-p", "x"); code != exitUsage ||
			!strings.Contains(c.err.String(), "home folder") {
			t.Errorf("%s: exit %d, %s", ws, code, c.err)
		}
	}
	state, err := stateDir()
	if err != nil {
		t.Fatal(err)
	}
	inState := filepath.Join(state, "proj")
	if err := os.MkdirAll(inState, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := c.jobs("add", "nightly", "--workspace", inState, "--schedule", "hourly", "-p", "x"); code != exitUsage ||
		!strings.Contains(c.err.String(), "state folder") {
		t.Errorf("inside the state folder: exit %d, %s", code, c.err)
	}
	if jobFolderExists(t, "nightly") {
		t.Error("a job was created")
	}
}

// WHERE THE SYSTEM HAS NO TIMER, AND WHERE SETTING IT FAILS, NO JOB IS LEFT.
func TestAJobIsOnlyKeptWithItsTimer(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	c.timer.unavailable = errors.New("this system has no systemd user manager")
	if code := c.jobs(c.addArgs("nightly")...); code != exitError || !strings.Contains(c.err.String(), "no systemd user manager") {
		t.Errorf("no timer: exit %d, %s", code, c.err)
	}
	c = newCLITest(t, "y\n", true)
	c.timer.installErr = errors.New("systemctl --user enable: Access denied")
	if code := c.jobs(c.addArgs("nightly")...); code != exitError || jobFolderExists(t, "nightly") {
		t.Errorf("a failed timer: exit %d, folder %v", code, jobFolderExists(t, "nightly"))
	}
}

// REMOVING A JOB TAKES ITS TIMER AWAY FIRST, then its folder, after a y at a
// terminal.
func TestRemovingAJobTakesItsTimerFirst(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	if code := c.jobs(c.addArgs("nightly")...); code != exitDone {
		t.Fatal(c.err)
	}
	script := newCLITestSameHome(t, c, "y\n")
	script.env.terminal = false
	if code := script.jobs("remove", "nightly"); code != exitError || !jobFolderExists(t, "nightly") {
		t.Errorf("remove without a terminal: exit %d", code)
	}
	no := newCLITestSameHome(t, c, "n\n")
	if code := no.jobs("remove", "nightly"); code != exitDone || !jobFolderExists(t, "nightly") || len(c.timer.removes) > 0 {
		t.Errorf("remove answered n: exit %d", code)
	}
	yes := newCLITestSameHome(t, c, "y\n")
	if code := yes.jobs("remove", "nightly"); code != exitDone || jobFolderExists(t, "nightly") {
		t.Fatalf("remove: exit %d\n%s", code, yes.err)
	}
	if !slices.Equal(c.timer.removes, []string{"nightly"}) || !slices.Equal(c.timer.folderAtRemove, []bool{true}) {
		t.Errorf("the timer was removed %v, with the folder there: %v", c.timer.removes, c.timer.folderAtRemove)
	}
	if !strings.Contains(yes.out.String(), "Remove the job nightly (weekdays at 09:00, in "+filepath.FromSlash("~/work/api")+") and its 0 run records? [y/N]") {
		t.Errorf("the question: %s", yes.out)
	}
	if code := yes.jobs("remove", "nightly"); code != exitError {
		t.Errorf("removing it twice: exit %d", code)
	}
}

// THE LIST AND A RUN'S RECORD say what happened, and what the run proposed.
func TestListAndShowSayWhatRan(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	if code := c.jobs(c.addArgs("nightly")...); code != exitDone {
		t.Fatal(c.err)
	}
	ran := c.env.now().Add(-2 * time.Hour)
	writeTestRun(t, "nightly", ran, runDone, &headlessResult{Schema: 1, Stop: "done", Result: "Two tests fail: TestA and TestB.\x1b]0;pwned\x07",
		Edits: []headlessEdit{{File: "a.txt\x1b]0;pwned\x07", Diff: "- helo\n+ hello\x1b]0;pwned\x07"}},
		Usage: headlessUsage{Calls: 3, PromptTokens: 40000, CompletionTokens: 1234, CostUSD: 0.0211}})

	list := newCLITestSameHome(t, c, "")
	if code := list.jobs(); code != exitDone {
		t.Fatal(list.err)
	}
	for _, want := range []string{"nightly  " + filepath.FromSlash("~/work/api"), "weekdays at 09:00 · next Thu 10 Dec 09:00",
		"last run 1h ago: done · 41k tokens · $0.02", "the program this job starts is gone (" + testProgram + ")"} {
		if !strings.Contains(list.out.String(), want) {
			t.Errorf("the list lacks %q:\n%s", want, list.out)
		}
	}

	show := newCLITestSameHome(t, c, "")
	if code := show.jobs("show", "nightly"); code != exitDone {
		t.Fatal(show.err)
	}
	for _, want := range []string{"nightly ran 1h ago by the timer: done · 41k tokens · $0.02 · 1m0s",
		"Two tests fail: TestA and TestB.", "(1 proposed change, not written: mochiii jobs show nightly --diff)"} {
		if !strings.Contains(show.out.String(), want) {
			t.Errorf("show lacks %q:\n%s", want, show.out)
		}
	}
	diff := newCLITestSameHome(t, c, "")
	if code := diff.jobs("show", "nightly", "--diff"); code != exitDone || !strings.Contains(diff.out.String(), "--- a.txt\n- helo\n+ hello") {
		t.Errorf("show --diff: exit %d\n%s", code, diff.out)
	}
	// What a run wrote is printed straight to the terminal here, not through
	// the chat's own sanitising.
	for what, out := range map[string]string{"show": show.out.String(), "show --diff": diff.out.String()} {
		if strings.Contains(out, "pwned") || strings.Contains(out, "\x1b]") {
			t.Errorf("%s printed the run's escape sequence: %q", what, out)
		}
	}
	if code := diff.jobs("show", "nope"); code != exitError {
		t.Errorf("show of a job that is not there: exit %d", code)
	}
}

// `jobs run` RUNS IT AS THE TIMER WOULD: in the job's recorded environment,
// recorded by who started it, and with the run's exit code.
func TestRunningAJobByHandIsTheTimersRun(t *testing.T) {
	c := newCLITest(t, "y\n", true)
	if code := c.jobs(c.addArgs("nightly")...); code != exitDone {
		t.Fatal(c.err)
	}
	old := daemonWorkspaceRoot
	t.Cleanup(func() { setDaemonWorkspaceRoot(old) })
	headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Token: "All green."})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	})
	service := &serviceFake{}
	var by []string
	c.env.runner = func(b string, errOut io.Writer) jobRunner {
		by = append(by, b)
		return jobRunner{by: b, errOut: errOut, ensure: service.ensure, stop: service.stop, now: time.Now, lockRetry: time.Millisecond,
			projectWait: jobProjectWait}
	}
	j, _ := loadJob("nightly")
	if code := c.jobs("run", "nightly"); code != exitDone || !strings.Contains(c.out.String(), "All green.") {
		t.Errorf("run: exit %d\n%s%s", code, c.out, c.err)
	}
	if code := c.jobs("run", "nightly", "--timer"); code != exitDone || !strings.Contains(c.err.String(), "mochiii job nightly: done") {
		t.Errorf("run --timer: exit %d\n%s", code, c.err)
	}
	if !slices.Equal(by, []string{jobByYou, jobByTimer}) || len(c.applied) != 2 || !slices.Equal(c.applied[0], j.Env) {
		t.Errorf("started by %v, with the environments %v (the job's is %v)", by, c.applied, j.Env)
	}
	for _, bad := range [][]string{{"run"}, {"run", "a", "b"}, {"run", "nightly", "--now"}} {
		if code := c.jobs(bad...); code != exitUsage {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}
