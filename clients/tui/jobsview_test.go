package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A job's runs, said in the chat (jobsview.go).

// aDoneResult is a run that asked the model and answered: 41k tokens, $0.02.
func aDoneResult(answer string) *headlessResult {
	return &headlessResult{Schema: 1, Stop: "done", Result: answer,
		Usage: headlessUsage{Calls: 3, PromptTokens: 40000, CompletionTokens: 1234, CostUSD: 0.0211}}
}

func saveTestJob(t *testing.T, name, root string) {
	t.Helper()
	if _, err := saveJob(aJob(name, root)); err != nil {
		t.Fatal(err)
	}
}

// twoHoursAgo is a run that started 2h1m ago and ended a minute later.
func twoHoursAgo(now time.Time) time.Time { return now.Add(-2*time.Hour - time.Minute) }

// A JOB'S NEW RUN IS SAID ONCE, at the next launch in its project.
func TestAJobsNewRunIsSaidOnceAtLaunch(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	saveTestJob(t, "nightly", testRoot("/srv/api"))
	writeTestRun(t, "nightly", twoHoursAgo(now), runDone, aDoneResult("All green."))

	want := "◷ Job nightly ran 2h ago: done · 41k tokens · $0.02\n  /jobs nightly shows its answer"
	if got := jobRunsNote(testRoot("/srv/api"), now); got != want {
		t.Errorf("the launch line:\n got %q\nwant %q", got, want)
	}
	if got := jobRunsNote(testRoot("/srv/api"), now); got != "" {
		t.Errorf("a second launch said it again: %q", got)
	}
	writeTestRun(t, "nightly", now.Add(-31*time.Minute), runDone, aDoneResult("Still green."))
	if got := jobRunsNote(testRoot("/srv/api"), now); !strings.HasPrefix(got, "◷ Job nightly ran 30m ago: done") || strings.Count(got, "◷") != 1 {
		t.Errorf("the next run: %q", got)
	}
}

// ONLY THIS PROJECT'S JOBS ARE SAID, and another project's runs are left for
// a launch there.
func TestOnlyThisProjectsJobRunsAreSaid(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	saveTestJob(t, "api-tests", testRoot("/srv/api"))
	saveTestJob(t, "web-tests", testRoot("/srv/web"))
	writeTestRun(t, "api-tests", twoHoursAgo(now), runDone, aDoneResult("ok"))
	writeTestRun(t, "web-tests", twoHoursAgo(now), runDone, aDoneResult("ok"))

	if got := jobRunsNote(testRoot("/srv/api"), now); !strings.Contains(got, "api-tests") || strings.Contains(got, "web-tests") {
		t.Errorf("in /srv/api: %q", got)
	}
	if got := jobRunsNote(testRoot("/srv/web"), now); !strings.Contains(got, "web-tests") || strings.Contains(got, "api-tests") {
		t.Errorf("in /srv/web, after a launch in /srv/api: %q", got)
	}
	if got := jobRunsNote("", now); got != "" {
		t.Errorf("with no project: %q", got)
	}
}

// AT MOST THREE LINES, NEWEST FIRST, then how many more; every one is then seen.
func TestAtMostThreeJobRunsAreSaid(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	for i, name := range []string{"j1", "j2", "j3", "j4", "j5"} {
		saveTestJob(t, name, testRoot("/srv/api"))
		writeTestRun(t, name, now.Add(-time.Duration(10-i)*time.Hour), runDone, aDoneResult("ok"))
	}
	got := jobRunsNote(testRoot("/srv/api"), now)
	lines := strings.Split(got, "\n")
	if len(lines) != 7 || !strings.HasPrefix(lines[0], "◷ Job j5 ") || !strings.HasPrefix(lines[2], "◷ Job j4 ") ||
		!strings.HasPrefix(lines[4], "◷ Job j3 ") || lines[6] != "◷ and 2 more: /jobs" {
		t.Errorf("the launch lines:\n%s", got)
	}
	if again := jobRunsNote(testRoot("/srv/api"), now); again != "" {
		t.Errorf("the two not shown were said at the next launch: %q", again)
	}
}

// A RUN FROM MORE THAN A WEEK AGO IS NOT NEWS, and one still going is said
// when it has ended.
func TestOldAndRunningRunsAreNotSaid(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	saveTestJob(t, "weekly", testRoot("/srv/api"))
	writeTestRun(t, "weekly", now.Add(-8*24*time.Hour), runDone, aDoneResult("ok"))
	if got := jobRunsNote(testRoot("/srv/api"), now); got != "" {
		t.Errorf("a run 8 days old: %q", got)
	}

	saveTestJob(t, "nightly", testRoot("/srv/api"))
	dir, _ := jobDir("nightly")
	lock, ok, err := takeJobLock(filepath.Join(dir, "lock"))
	if err != nil || !ok {
		t.Fatalf("the job's lock: %v %v", ok, err)
	}
	started := now.Add(-5 * time.Minute)
	running := jobRun{Schema: jobRunSchema, Job: "nightly", Stamp: runStamp(started), By: jobByTimer, Started: started,
		State: runRunning, PID: os.Getpid()}
	if err := writeRun("nightly", running); err != nil {
		t.Fatal(err)
	}
	if got := jobRunsNote(testRoot("/srv/api"), now); got != "" {
		t.Errorf("a run still going: %q", got)
	}
	ended := now.Add(-time.Minute)
	running.State, running.Ended, running.Result = runDone, &ended, aDoneResult("ok")
	if err := writeRun("nightly", running); err != nil {
		t.Fatal(err)
	}
	lock.release()
	if got := jobRunsNote(testRoot("/srv/api"), now); !strings.HasPrefix(got, "◷ Job nightly ran 1m ago: done") {
		t.Errorf("the run once it ended: %q", got)
	}
}

// A SKIP NEVER HIDES THE RUN IT WAITED ON: an hourly job whose run takes
// longer skips the next hour, and that skip is newer than the run whose
// answer the launch, /jobs and `mochiii jobs` must show.
//
// Neuter check: make latestRun return the newest record.
func TestASkipNeverHidesTheRunItWaitedOn(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	saveTestJob(t, "hourly", testRoot("/srv/api"))
	writeTestRun(t, "hourly", now.Add(-3*time.Hour), runSkipped, nil)
	if r, ok, err := latestRun("hourly"); err != nil || !ok || r.State != runSkipped {
		t.Errorf("with only a skip: %+v %v %v", r, ok, err)
	}
	writeTestRun(t, "hourly", twoHoursAgo(now), runDone, aDoneResult("Two tests fail."))
	for _, at := range []time.Duration{-90 * time.Minute, -30 * time.Minute} {
		writeTestRun(t, "hourly", now.Add(at), runSkipped, nil)
	}
	if got := jobRunsNote(testRoot("/srv/api"), now); !strings.HasPrefix(got, "◷ Job hourly ran 2h ago: done") {
		t.Errorf("the launch said %q", got)
	}
	if got := jobRunsNote(testRoot("/srv/api"), now); got != "" {
		t.Errorf("the second launch said %q", got)
	}
	got := jobShowText("hourly", false, now)
	if !strings.HasPrefix(got, "hourly ran 2h ago by the timer: done · 41k tokens · $0.02 · 1m0s\n(2 later runs skipped: a run was still going)\n") ||
		!strings.Contains(got, "Two tests fail.") {
		t.Errorf("/jobs hourly:\n%s", got)
	}
}

// EACH WAY A RUN ENDS HAS ITS LINE, and a run that stopped before asking the
// model says so, with what fixes a missing key.
func TestEachWayARunEndsHasItsLaunchLine(t *testing.T) {
	now := time.Now()
	start := twoHoursAgo(now)
	end := start.Add(time.Minute)
	for _, tc := range []struct {
		state, why, stop string
		usage            bool
		want             string
	}{
		{runIncomplete, "it reached its token cap", "incomplete:max-tokens", true,
			"◷ Job j ran 2h ago and ended early: it reached its token cap · 41k tokens · $0.02\n  /jobs j shows its answer"},
		{runStopped, "no API key is stored", "error:no_key", false,
			"◷ Job j stopped 2h ago before asking the model: no API key is stored\n" +
				"  mochiii connect stores one where jobs find it · /jobs j shows the record"},
		{runStopped, "today's spend limit is reached", "error:spend_limit", false,
			"◷ Job j stopped 2h ago before asking the model: today's spend limit is reached\n  /jobs j shows the record"},
		{runFailed, "429 slow down", "error:rate_limited", false, "◷ Job j failed 2h ago: 429 slow down\n  /jobs j shows the record"},
		{runSkipped, "the run before it was still going", "", false,
			"◷ Job j was skipped 2h ago: the run before it was still going\n  /jobs j shows the record"},
		{runInterrupted, "it was killed before it ended", "", false,
			"◷ Job j was interrupted 2h ago: it was killed before it ended\n  /jobs j shows the record"},
	} {
		r := jobRun{Job: "j", State: tc.state, Why: tc.why, Started: start, Ended: &end}
		if tc.stop != "" {
			r.Result = &headlessResult{Stop: tc.stop}
			if tc.usage {
				r.Result = aDoneResult("")
				r.Result.Stop = tc.stop
			}
		}
		if got := jobRunLaunchLine(r, now); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.state, got, tc.want)
		}
	}
}

// WHAT A RUN WROTE IS READ BACK FROM A FILE, so what reaches the terminal is
// sanitised and on one line.
func TestALaunchLineIsSanitised(t *testing.T) {
	now := time.Now()
	end := now.Add(-time.Hour)
	got := jobRunLaunchLine(jobRun{Job: "j", State: runFailed, Why: "429\x1b]0;pwned\x07 slow\ndown\r\x1b[2J", Started: end, Ended: &end}, now)
	if head, _, _ := strings.Cut(got, "\n"); head != "◷ Job j failed 1h ago: 429 slow down" {
		t.Errorf("the line: %q", got)
	}
}

// THE LAUNCH ADDS ONE LINE OF ITS OWN for this project's new runs.
func TestTheLaunchNotesThisProjectsJobRuns(t *testing.T) {
	jobsTestHome(t)
	now := time.Now()
	saveTestJob(t, "nightly", "/workspace")
	writeTestRun(t, "nightly", twoHoursAgo(now), runDone, aDoneResult("ok"))
	m := newTestModelWithRoot(testRoot("/workspace"))
	before := len(m.turns)
	m.noteAtLaunch(nil, now)
	if len(m.turns) != before+1 || m.turns[before].role != roleSystem || !strings.HasPrefix(m.turns[before].text, "◷ Job nightly ran 2h ago") {
		t.Fatalf("the launch added %d turn(s): %+v", len(m.turns)-before, m.turns[before:])
	}
	m = newTestModelWithRoot(testRoot("/workspace"))
	m.noteAtLaunch(nil, now)
	if len(m.turns) != before {
		t.Error("the second launch said it again")
	}
}

// /jobs AND /jobs <name>, in the chat: this project's jobs, and one's answer,
// said locally and never sent to the model.
func TestJobsInTheChat(t *testing.T) {
	jobsTestHome(t)
	m := enterLine(newTestModelWithRoot(testRoot("/workspace")), "/jobs")
	last := m.turns[len(m.turns)-1]
	if !strings.HasPrefix(last.text, "This project has no scheduled jobs.") || !last.local {
		t.Errorf("/jobs with none: %+v", last)
	}

	now := time.Now()
	saveTestJob(t, "nightly", "/workspace")
	saveTestJob(t, "other", testRoot("/srv/web"))
	res := aDoneResult("Two tests fail.\x1b]0;pwned\x07")
	res.Edits = []headlessEdit{{File: "a.txt", Diff: "- helo\n+ hello"}}
	writeTestRun(t, "nightly", twoHoursAgo(now), runDone, res)

	m = enterLine(m, "/jobs")
	last = m.turns[len(m.turns)-1]
	for _, want := range []string{"nightly  weekdays at 09:00 · next ", "    last run 2h ago: done · 41k tokens · $0.02",
		"/jobs <name> shows a job's last answer.", "1 more in other projects: mochiii jobs lists them."} {
		if !strings.Contains(last.text, want) {
			t.Errorf("/jobs lacks %q:\n%s", want, last.text)
		}
	}
	if strings.Contains(last.text, "other  ") || !last.local || last.role != roleAssistant {
		t.Errorf("/jobs: %+v", last)
	}

	m = enterLine(m, "/jobs nightly")
	last = m.turns[len(m.turns)-1]
	for _, want := range []string{"nightly ran 2h ago by the timer: done · 41k tokens · $0.02 · 1m0s", "\nTwo tests fail.\n",
		"(1 proposed change, not written: mochiii jobs show nightly --diff)"} {
		if !strings.Contains(last.text, want) {
			t.Errorf("/jobs nightly lacks %q:\n%q", want, last.text)
		}
	}
	if strings.Contains(last.text, "pwned") || !last.local {
		t.Errorf("/jobs nightly: %+v", last)
	}
	if m = enterLine(m, "/jobs nope"); !strings.HasPrefix(m.turns[len(m.turns)-1].text, "jobs: ") {
		t.Errorf("/jobs nope: %q", m.turns[len(m.turns)-1].text)
	}
}

// ONLY THE LAUNCH SAYS JOB RUNS. Saying them marks them seen, so a second
// caller would use the lines up before the launch showed them.
func TestOnlyTheLaunchSaysJobRuns(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sites := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "//") || strings.HasPrefix(code, "func ") {
				continue
			}
			for _, call := range []string{"noteAtLaunch(", "jobRunsNote(", "markSeen("} {
				if strings.Contains(code, call) {
					sites[call] = append(sites[call], f)
				}
			}
		}
	}
	for call, want := range map[string]string{"noteAtLaunch(": "main.go", "jobRunsNote(": "jobsview.go", "markSeen(": "jobsview.go"} {
		if got := sites[call]; len(got) != 1 || got[0] != want {
			t.Errorf("%s is called from %v, want only %s", call, got, want)
		}
	}
}
