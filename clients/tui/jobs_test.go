package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// THE JOB AND ITS STORE (jobs.go).

// jobsTestHome gives a test its own state folder and home: on Windows
// %LOCALAPPDATA% and %USERPROFILE%, which stateDir and os.UserHomeDir read
// there.
func jobsTestHome(t *testing.T) (state string) {
	t.Helper()
	home := realTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "state"))
	}
	return filepath.Join(home, "state", "mochiii")
}

// testProgram is the mochiii a test's job names: an absolute path on the
// system the test runs on.
var testProgram = map[bool]string{false: "/opt/mochiii/mochiii", true: `C:\Program Files\mochiii\mochiii.exe`}[runtime.GOOS == "windows"]

// testRoot is a project path written the Unix way, as an absolute path on the
// system the test runs on: /srv/api is C:\srv\api on Windows.
func testRoot(p string) string {
	if runtime.GOOS == "windows" && strings.HasPrefix(p, "/") {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

// aJob is a job that checks out, for root.
func aJob(name, root string) job {
	return job{Version: jobVersion, Name: name, Root: testRoot(root), Schedule: "weekdays 09:00", Prompt: "run the tests",
		Allow: "run", MaxTokens: jobDefaultMaxTokens, TimeoutSec: int64(jobDefaultTimeout / time.Second),
		Program: testProgram, Env: []string{"HOME=/home/u", "PATH=/usr/bin:/bin"},
		Created: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
}

// A NAME IS CHECKED BEFORE ANY PATH IS BUILT FROM IT.
func TestAJobNameIsCheckedBeforeItIsAPath(t *testing.T) {
	jobsTestHome(t)
	for _, bad := range []string{"", "..", "../x", "a/b", "A", "-a", "a b", "a.b", "a_b", strings.Repeat("a", 41), "ä"} {
		if dir, err := jobDir(bad); err == nil {
			t.Errorf("%q became the folder %s", bad, dir)
		}
	}
	for _, good := range []string{"a", "0", "morning-tests", strings.Repeat("a", 40)} {
		if _, err := jobDir(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

// A JOB IS SAVED AND READ BACK, its folder and file private, and a second job
// by the same name is refused.
func TestAJobIsSavedPrivatelyAndReadBack(t *testing.T) {
	state := jobsTestHome(t)
	j := aJob("nightly", "/srv/proj")
	dir, err := saveJob(j)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(state, "jobs", "nightly") {
		t.Errorf("the job's folder is %s", dir)
	}
	got, err := loadJob("nightly")
	if err != nil || got.Prompt != j.Prompt || got.Root != j.Root || !slices.Equal(got.Env, j.Env) {
		t.Fatalf("read back %+v (%v)", got, err)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Join(state, "jobs"): 0o700, dir: 0o700, filepath.Join(dir, "runs"): 0o700, filepath.Join(dir, "job.json"): 0o600,
	} {
		fi, err := os.Lstat(path)
		switch {
		case err != nil:
			t.Errorf("%s: %v", path, err)
		case runtime.GOOS == "windows":
			// A mode there is only the read-only attribute: the owner and the
			// access control are what keep it private.
			if !ownedByMe(path, fi) || writableByOthers(path, fi) != "" {
				t.Errorf("%s: mine %v, others may write: %q", path, ownedByMe(path, fi), writableByOthers(path, fi))
			}
		case fi.Mode().Perm() != want:
			t.Errorf("%s: %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(leftovers) > 0 {
		t.Errorf("the atomic write left %v", leftovers)
	}
	if _, err := saveJob(j); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a second job by the same name: %v", err)
	}
}

// A JOB FILE THAT IS A SYMLINK, SOMEONE ELSE'S, OR WRITABLE BY OTHERS IS NOT
// READ: it names a program the timer runs.
//
// Neuter check: drop the symlink, owner or mode case from checkPrivate.
func TestAJobFileThatIsNotPrivateIsRefused(t *testing.T) {
	jobsTestHome(t)
	dir, err := saveJob(aJob("nightly", "/srv/proj"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "job.json")
	data, _ := os.ReadFile(file)

	for _, who := range othersWhoMayWrite {
		letOthersWrite(t, file, who)
		if _, err := loadJob("nightly"); err == nil || !strings.Contains(err.Error(), "written by others") {
			t.Errorf("a job file %s may write: %v", who, err)
		}
		_ = os.Remove(file)
		if err := writePrivate(file, data); err != nil {
			t.Fatal(err)
		}
		if _, err := loadJob("nightly"); err != nil {
			t.Fatalf("the job file written again: %v", err)
		}
	}

	fileIsMine = func(string, os.FileInfo) bool { return false }
	_, err = loadJob("nightly")
	fileIsMine = ownedByMe
	if err == nil || !strings.Contains(err.Error(), "another user") {
		t.Errorf("someone else's job file: %v", err)
	}

	elsewhere := filepath.Join(realTempDir(t), "job.json")
	if err := os.WriteFile(elsewhere, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(file)
	if err := os.Symlink(elsewhere, file); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("NOT RUN, the symlink case: this Windows user may not make one: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := loadJob("nightly"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("a symlinked job file: %v", err)
	}
}

// A JOB FILE IS HELD TO THE SAME RULES AT EVERY RUN AS WHEN IT WAS ADDED: one
// edited by hand to write files, run uncapped or carry a key is refused.
//
// Neuter check: drop `case o.allowEdit` from job.check.
func TestAJobIsCheckedLikeTheFirstTime(t *testing.T) {
	jobsTestHome(t)
	for name, change := range map[string]func(*job){
		"edit":       func(j *job) { j.Allow = "run,edit" },
		"no prompt":  func(j *job) { j.Prompt = "  " },
		"no cap":     func(j *job) { j.MaxTokens, j.MaxUSD = 0, 0 },
		"no timeout": func(j *job) { j.TimeoutSec = 0 },
		"over 2h":    func(j *job) { j.TimeoutSec = int64((3 * time.Hour).Seconds()) },
		"schedule":   func(j *job) { j.Schedule = "every 30m" },
		"relative":   func(j *job) { j.Root = "proj" },
		"program":    func(j *job) { j.Program = "mochiii" },
		"key":        func(j *job) { j.Env = append(j.Env, "MOCHIII_API_KEY=sk-test") },
		"version":    func(j *job) { j.Version = 2 },
		"bad allow":  func(j *job) { j.Allow = "everything" },
		"long":       func(j *job) { j.Prompt = strings.Repeat("x", jobPromptMaxBytes+1) },
		"escape":     func(j *job) { j.Root = "/srv/\x1b]0;pwned\x07proj" },
		"newline":    func(j *job) { j.Program = "/opt/mochiii\nExecStart=/bin/sh" },
	} {
		j := aJob("nightly", "/srv/proj")
		change(&j)
		if _, _, err := j.check(); err == nil {
			t.Errorf("%s: a job like this passed: %+v", name, j)
		}
	}
	if _, _, err := aJob("nightly", "/srv/proj").check(); err != nil {
		t.Errorf("the plain job: %v", err)
	}

	// Edited on disk after it was added: read, and refused.
	dir, err := saveJob(aJob("nightly", "/srv/proj"))
	if err != nil {
		t.Fatal(err)
	}
	j := aJob("nightly", "/srv/proj")
	j.Allow = "edit"
	data, _ := json.Marshal(j)
	if err := writePrivate(filepath.Join(dir, "job.json"), data); err != nil {
		t.Fatal(err)
	}
	if _, err := loadJob("nightly"); err == nil || !strings.Contains(err.Error(), "never writes your files") {
		t.Errorf("a job edited to write files: %v", err)
	}
}

// THE ENVIRONMENT A JOB KEEPS: where things are, the language, the network's
// proxies. Never a MOCHIII_ variable, a key or anything else.
//
// Neuter check: make jobEnvKey accept every key.
func TestAJobKeepsOnlyItsEnvironment(t *testing.T) {
	got, err := jobEnvOn("linux", []string{"HOME=/home/u", "PATH=/usr/bin", "LANG=en_US.UTF-8", "LC_ALL=C", "TZ=Europe/Paris",
		"XDG_STATE_HOME=/s", "XDG_RUNTIME_DIR=/run/user/1000", "https_proxy=http://p:3128", "TMPDIR=/tmp",
		"MOCHIII_API_KEY=sk-secret", "MOCHIII_API_BASE=https://x", "OPENAI_API_KEY=sk-other", "AWS_SECRET_ACCESS_KEY=a",
		"GITHUB_TOKEN=ghp_x", "SSH_AUTH_SOCK=/tmp/agent", "LD_PRELOAD=/evil.so", "LC_=x", "XDG_SESSION_ID=4", "malformed"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"HOME=/home/u", "LANG=en_US.UTF-8", "LC_ALL=C", "PATH=/usr/bin", "TMPDIR=/tmp", "TZ=Europe/Paris",
		"XDG_RUNTIME_DIR=/run/user/1000", "XDG_STATE_HOME=/s", "https_proxy=http://p:3128"}
	if !slices.Equal(got, want) {
		t.Errorf("kept %v\nwant %v", got, want)
	}
	if _, err := jobEnvOn("linux", []string{"PATH=/bin\nExecStart=/evil"}); err == nil {
		t.Error("a value with a newline was kept")
	}
	if err := checkJobEnv([]string{"PATH=/bin", "GITHUB_TOKEN=x"}); err == nil {
		t.Error("a job file carrying GITHUB_TOKEN passed")
	}
}

// writeTestRun writes a finished run's record.
func writeTestRun(t *testing.T, name string, at time.Time, state string, res *headlessResult) jobRun {
	t.Helper()
	end := at.Add(time.Minute)
	r := jobRun{Schema: jobRunSchema, Job: name, Stamp: runStamp(at), By: jobByTimer, Started: at, Ended: &end,
		State: state, Result: res}
	if err := writeRun(name, r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A JOB KEEPS ITS NEWEST 50 RECORDS.
func TestRunRecordsArePrunedToTheNewest50(t *testing.T) {
	jobsTestHome(t)
	if _, err := saveJob(aJob("nightly", "/srv/proj")); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range jobRunsKept + 3 {
		writeTestRun(t, "nightly", start.Add(time.Duration(i)*time.Hour), runDone, nil)
	}
	if err := pruneRuns("nightly"); err != nil {
		t.Fatal(err)
	}
	stamps, err := runStamps("nightly")
	if err != nil || len(stamps) != jobRunsKept {
		t.Fatalf("%d records left (%v), want %d", len(stamps), err, jobRunsKept)
	}
	if stamps[0] != runStamp(start.Add(3*time.Hour)) {
		t.Errorf("the oldest kept is %s: the three oldest should be gone", stamps[0])
	}
	if r, ok, err := latestRun("nightly"); !ok || err != nil || r.Stamp != runStamp(start.Add(52*time.Hour)) {
		t.Errorf("the latest is %+v (%v)", r, err)
	}
}

// A RECORD STILL "RUNNING" WHOSE JOB LOCK IS FREE WAS KILLED: it reads as
// interrupted. While the lock is held it is running.
//
// Neuter check: drop the jobLockHeld test from readRun.
func TestARunningRecordWithItsLockFreeReadsAsInterrupted(t *testing.T) {
	jobsTestHome(t)
	dir, err := saveJob(aJob("nightly", "/srv/proj"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	if err := writeRun("nightly", jobRun{Schema: jobRunSchema, Job: "nightly", Stamp: runStamp(at), By: jobByTimer,
		Started: at, State: runRunning, PID: 4242}); err != nil {
		t.Fatal(err)
	}
	lock, ok, err := takeJobLock(filepath.Join(dir, "lock"))
	if !ok || err != nil {
		t.Fatalf("lock: %v %v", ok, err)
	}
	if r, _, _ := latestRun("nightly"); r.State != runRunning {
		t.Errorf("with its lock held the run reads as %q", r.State)
	}
	lock.release()
	if r, _, _ := latestRun("nightly"); r.State != runInterrupted || r.Why == "" {
		t.Errorf("with its lock free the run reads as %q (%q)", r.State, r.Why)
	}
}

// THE SEEN MARK holds a stamp and nothing else.
func TestTheSeenMarkHoldsAStamp(t *testing.T) {
	jobsTestHome(t)
	dir, err := saveJob(aJob("nightly", "/srv/proj"))
	if err != nil {
		t.Fatal(err)
	}
	if seenStamp("nightly") != "" {
		t.Error("a new job has seen a run")
	}
	stamp := runStamp(time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC))
	if err := markSeen("nightly", stamp); err != nil || seenStamp("nightly") != stamp {
		t.Errorf("seen %q (%v)", seenStamp("nightly"), err)
	}
	if err := markSeen("nightly", "../x"); err == nil {
		t.Error("a mark that is not a stamp was written")
	}
	_ = os.WriteFile(filepath.Join(dir, "seen"), []byte("not a stamp\n"), 0o600)
	if s := seenStamp("nightly"); s != "" {
		t.Errorf("a mangled mark reads as %q", s)
	}
}
