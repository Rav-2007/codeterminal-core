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
	"sync"
	"testing"
	"time"

	"mochiii/protocol"
)

// ONE RUN OF A JOB (jobsrun.go), against the fake daemon headless_test.go
// has, and a fake background service.

// serviceFake stands in for the background service a run makes sure of.
type serviceFake struct {
	mu      sync.Mutex
	events  []string
	started bool  // ensure reports that it started one
	err     error // ensure fails with this
}

func (f *serviceFake) ensure(root string, _ io.Writer) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "ensure")
	return f.started, f.err
}

func (f *serviceFake) stop(io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "stop")
	return nil
}

func (f *serviceFake) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

// jobRunTest is a job saved in a scratch state folder for a scratch project,
// and a runner for it.
func jobRunTest(t *testing.T, edit func(*job)) (root string, service *serviceFake, runner jobRunner, errOut *bytes.Buffer) {
	t.Helper()
	jobsTestHome(t)
	root = realTempDir(t)
	writeTempFile(t, root, "a.txt", "helo\n")
	j := aJob("nightly", root)
	if edit != nil {
		edit(&j)
	}
	if _, err := saveJob(j); err != nil {
		t.Fatal(err)
	}
	old := daemonWorkspaceRoot
	t.Cleanup(func() { setDaemonWorkspaceRoot(old) })
	service = &serviceFake{}
	errOut = &bytes.Buffer{}
	runner = jobRunner{by: jobByYou, errOut: errOut, ensure: service.ensure, stop: service.stop, now: time.Now,
		lockRetry: 100 * time.Millisecond, projectWait: jobProjectWait}
	return root, service, runner, errOut
}

// jobFeatures are what a current daemon says it can do for a job's run.
var jobFeatures = []string{protocol.FeatureUnattended, protocol.FeatureUnattendedLimits, protocol.FeatureUnattendedSpend}

// A JOB RUNS AND IS RECORDED: the question asked with the job's limits, the
// build it may run approved, its proposed change kept as a diff and never
// written, and the record saying all of it.
func TestAJobRunsAndIsRecorded(t *testing.T) {
	root, service, runner, _ := jobRunTest(t, nil)
	answers := make(chan protocol.ToolApprovalResponse, 1)
	running := make(chan string, 1)
	build := aRunThatAsksToBuildThenProposesAnEdit(answers)
	hs, req := headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		r, _, _ := latestRun("nightly") // while the run goes, its record says so
		running <- r.State
		build(t, dec, enc)
	})
	code, rec := runner.run("nightly")

	if h := <-hs; !slices.Contains(h.Capabilities, protocol.CapProposeOnly) ||
		!slices.Contains(h.Capabilities, protocol.CapMaxTokensPrefix+"500000") ||
		!slices.Contains(h.Capabilities, protocol.CapTimeoutMSPrefix+"1800000") {
		t.Errorf("the run declared %v", h.Capabilities)
	}
	if p := <-req; p.Prompt != "run the tests" {
		t.Errorf("the question was %q", p.Prompt)
	}
	if a := <-answers; !a.Approval {
		t.Error("the build --allow run gives was refused")
	}
	if s := <-running; s != runRunning {
		t.Errorf("while it ran, its record said %q", s)
	}
	if code != exitDone || rec.State != runDone || rec.By != jobByYou || rec.Ended == nil || rec.Result == nil ||
		rec.Result.Result != "Fixed the typo." {
		t.Fatalf("exit %d, record %+v", code, rec)
	}
	if len(rec.Result.Edits) != 1 || rec.Result.Edits[0].Applied || !strings.Contains(rec.Result.Edits[0].Diff, "+ hello") {
		t.Errorf("the proposed change: %+v", rec.Result.Edits)
	}
	if got := readFileString(t, filepath.Join(root, "a.txt")); got != "helo\n" {
		t.Errorf("a job wrote the checkout: a.txt is %q", got)
	}
	if stored, ok, err := latestRun("nightly"); !ok || err != nil || stored.State != runDone || stored.Result.Usage.PromptTokens != 900 {
		t.Errorf("the stored record: %+v (%v)", stored, err)
	}
	if got := service.seen(); !slices.Equal(got, []string{"ensure"}) {
		t.Errorf("the service: %v (it was running, so it is left running)", got)
	}
}

// NO KEY: THE RUN STOPS BEFORE ANY MODEL CALL, and its record says nothing
// was asked -- the roadmap's measure for the scheduler.
func TestAJobWithNoKeyStopsBeforeAskingTheModel(t *testing.T) {
	_, _, runner, _ := jobRunTest(t, nil)
	_, req := headlessDaemonAnswering(t, protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true,
		NeedsAPIKey: true, Features: jobFeatures}, func(*testing.T, *json.Decoder, *json.Encoder) {})
	code, rec := runner.run("nightly")
	if code != exitError || rec.State != runStopped || rec.Why != "no API key is stored" || rec.Result == nil ||
		rec.Result.Stop != "error:no_key" {
		t.Errorf("exit %d, record %+v", code, rec)
	}
	select {
	case p := <-req:
		t.Errorf("the question went out: %+v", p)
	case <-time.After(200 * time.Millisecond):
	}
}

// TODAY'S LIMIT MET: the daemon refuses before any model call, and the record
// says the run stopped before asking.
func TestAJobPastTodaysLimitStopsBeforeAskingTheModel(t *testing.T) {
	_, _, runner, _ := jobRunTest(t, nil)
	headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Done: true, Error: "today's spending limit of $5.00 is reached",
			ErrorClass: "spend_limit"})
	})
	code, rec := runner.run("nightly")
	if code != exitError || rec.State != runStopped || !strings.Contains(rec.Why, "today's spending limit") {
		t.Errorf("exit %d, record %+v", code, rec)
	}
}

// A RUN OF THE JOB STILL GOING MAKES THIS ONE "SKIPPED", with nothing sent.
//
// Neuter check: make lockJob wait for the lock.
func TestAJobThatIsStillRunningIsSkipped(t *testing.T) {
	_, service, runner, _ := jobRunTest(t, nil)
	hs, _ := headlessDaemon(t, jobFeatures, func(*testing.T, *json.Decoder, *json.Encoder) {})
	dir, _ := jobDir("nightly")
	held, ok, err := takeJobLock(filepath.Join(dir, "lock"))
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	defer held.release()
	code, rec := runner.run("nightly")
	if code != exitDone || rec.State != runSkipped || !strings.Contains(rec.Why, "still going") {
		t.Errorf("exit %d, record %+v", code, rec)
	}
	select {
	case h := <-hs:
		t.Errorf("a skipped run connected: %+v", h)
	case <-time.After(100 * time.Millisecond):
	}
	if got := service.seen(); len(got) != 0 {
		t.Errorf("a skipped run touched the service: %v", got)
	}
}

// TWO JOBS ON ONE PROJECT RUN ONE AFTER THE OTHER: while another job holds
// the project, this one waits, and does not touch the background service the
// other may have started -- so it can never stop it under it.
//
// Neuter check: make takeProjectLock not wait.
func TestTwoJobsOnOneProjectRunOneAfterTheOther(t *testing.T) {
	root, service, runner, errOut := jobRunTest(t, nil)
	headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Token: "ok"})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	})
	base, _ := jobsDir()
	_ = os.MkdirAll(filepath.Join(base, projectLocks), 0o700)
	other, ok, err := takeJobLock(filepath.Join(base, projectLocks, protocol.WorkspaceTag(root)+".lock"))
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	done := make(chan jobRun, 1)
	go func() { _, rec := runner.run("nightly"); done <- rec }()
	time.Sleep(300 * time.Millisecond)
	select {
	case rec := <-done:
		t.Fatalf("it ran beside the other job: %+v", rec)
	default:
	}
	if got := service.seen(); len(got) != 0 {
		t.Errorf("while the other job ran, this one touched the service: %v", got)
	}
	other.release()
	select {
	case rec := <-done:
		if rec.State != runDone {
			t.Errorf("after the wait: %+v", rec)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it never ran after the other job ended")
	}
	if !strings.Contains(errOut.String(), "waits for it") {
		t.Errorf("the wait was not said: %q", errOut.String())
	}
}

// THE PROJECT LOCKS ARE NOT A JOB: a run makes the folder of the project
// locks in the jobs folder, and the list still holds only the jobs. No job
// can be given that folder either. (The timer drill found `mochiii jobs`
// listing the folder, then named projects/, as a broken job.)
//
// Neuter check: name the folder "projects", which a job may be called.
func TestTheProjectLocksAreNotAJob(t *testing.T) {
	_, _, runner, _ := jobRunTest(t, nil)
	headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Token: "ok"})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	})
	if _, rec := runner.run("nightly"); rec.State != runDone {
		t.Fatalf("the run: %+v", rec)
	}
	base, _ := jobsDir()
	if _, err := os.Stat(filepath.Join(base, projectLocks)); err != nil {
		t.Fatalf("the run made no folder of project locks: %v", err)
	}
	jobs, bad, err := listJobs()
	if err != nil || len(jobs) != 1 || jobs[0].Name != "nightly" || len(bad) != 0 {
		t.Errorf("the list after a run: %d jobs, bad %v, err %v", len(jobs), bad, err)
	}
	if jobNamePattern.MatchString(projectLocks) {
		t.Errorf("a job can be called %q, the folder of the project locks", projectLocks)
	}
}

// THE WAIT FOR ANOTHER JOB ENDS: past it the run is skipped, so a launchd
// agent, which nothing times out, never waits for ever.
//
// Neuter check: make takeProjectLock wait without a deadline.
func TestTheWaitForAnotherJobEnds(t *testing.T) {
	root, service, runner, _ := jobRunTest(t, nil)
	hs, _ := headlessDaemon(t, jobFeatures, func(*testing.T, *json.Decoder, *json.Encoder) {})
	runner.projectWait = func(job) time.Duration { return 500 * time.Millisecond }
	base, _ := jobsDir()
	_ = os.MkdirAll(filepath.Join(base, projectLocks), 0o700)
	other, ok, err := takeJobLock(filepath.Join(base, projectLocks, protocol.WorkspaceTag(root)+".lock"))
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	defer other.release()
	done := make(chan jobRun, 1)
	go func() { _, rec := runner.run("nightly"); done <- rec }()
	select {
	case rec := <-done:
		if rec.State != runSkipped || rec.Why != "another job on this project was still running after 1s" || rec.Exit != exitDone {
			t.Errorf("the record: %+v", rec)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it was still waiting after 10s")
	}
	select {
	case h := <-hs:
		t.Errorf("a skipped run connected: %+v", h)
	default:
	}
	if got := service.seen(); len(got) != 0 {
		t.Errorf("a skipped run touched the service: %v", got)
	}
	j := aJob("nightly", root)
	if got := jobStartTimeout(j); got != jobProjectWait(j)+j.timeout()+5*time.Minute || jobProjectWait(j) != 35*time.Minute {
		t.Errorf("the system's limit %s does not leave the wait (%s) and the run (%s) five minutes", got, jobProjectWait(j), j.timeout())
	}
}

// A PROJECT FOLDER THAT IS GONE: recorded, and nothing sent or started.
func TestAJobWhoseProjectIsGoneSendsNothing(t *testing.T) {
	root, service, runner, _ := jobRunTest(t, nil)
	hs, _ := headlessDaemon(t, jobFeatures, func(*testing.T, *json.Decoder, *json.Encoder) {})
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	code, rec := runner.run("nightly")
	if code != exitError || rec.State != runStopped || !strings.Contains(rec.Why, "is gone or has moved") {
		t.Errorf("exit %d, record %+v", code, rec)
	}
	select {
	case h := <-hs:
		t.Errorf("it connected: %+v", h)
	case <-time.After(100 * time.Millisecond):
	}
	if got := service.seen(); len(got) != 0 {
		t.Errorf("it touched the service: %v", got)
	}
}

// THE SERVICE A RUN STARTED IS STOPPED; ONE THAT WAS RUNNING IS LEFT; ONE
// THAT DID NOT START STOPS THE RUN BEFORE ANYTHING IS ASKED.
//
// Neuter check: pass true for keep in run's afterRun.
func TestAJobStopsOnlyTheServiceItStarted(t *testing.T) {
	_, service, runner, _ := jobRunTest(t, nil)
	script := func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	}
	headlessDaemon(t, jobFeatures, script)
	service.started = true
	if _, rec := runner.run("nightly"); rec.State != runDone {
		t.Fatalf("the run: %+v", rec)
	}
	if got := service.seen(); !slices.Equal(got, []string{"ensure", "stop"}) {
		t.Errorf("a service the run started: %v", got)
	}

	service.started, service.events = false, nil
	if _, rec := runner.run("nightly"); rec.State != runDone {
		t.Fatalf("the second run: %+v", rec)
	}
	if got := service.seen(); !slices.Equal(got, []string{"ensure"}) {
		t.Errorf("a service that was running: %v", got)
	}

	service.err = errors.New("Mochiii's background service did not answer within 30s")
	code, rec := runner.run("nightly")
	if code != exitError || rec.State != runStopped || !strings.Contains(rec.Why, "did not start") {
		t.Errorf("a service that did not start: exit %d, %+v", code, rec)
	}
}

// HOW A RUN'S END IS RECORDED: "stopped" (nothing spent) only where the
// question never reached the model.
//
// Neuter check: map every error:* to runStopped in runOutcome.
func TestARunsEndIsRecordedAsWhatHappened(t *testing.T) {
	for _, c := range []struct {
		stop, err, state, why string
	}{
		{"done", "", runDone, ""},
		{"incomplete:timeout", "", runIncomplete, "time limit"},
		{"incomplete:max-tokens", "", runIncomplete, "token cap"},
		{"incomplete:max-usd", "", runIncomplete, "dollar cap"},
		{"incomplete:max-calls", "", runIncomplete, "tool-call limit"},
		{"incomplete:interrupted", "", runIncomplete, "interrupted"},
		{"incomplete:task_paused", "", runIncomplete, "did not finish (paused)"},
		{"error:no_key", "no API key", runStopped, "no API key is stored"},
		{"error:spend_limit", "today's limit is reached", runStopped, "today's limit"},
		{"error:connect", "daemon not found", runStopped, "daemon not found"},
		{"error:auth", "the provider refused the key", runFailed, "refused the key"},
		{"error:stream", "the daemon closed the connection", runFailed, "closed the connection"},
		{"error:rate_limited", "429\x1b]0;pwned\x07 slow down", runFailed, "429 slow down"},
	} {
		state, why := runOutcome(headlessResult{Stop: c.stop, Error: c.err})
		if state != c.state || !strings.Contains(why, c.why) || strings.Contains(why, "pwned") {
			t.Errorf("%s: %s %q, want %s %q", c.stop, state, why, c.state, c.why)
		}
	}
}

// A RUN SEES THE JOB'S ENVIRONMENT AND NOTHING ELSE: a key in the shell or in
// the user manager's environment does not reach it.
//
// Neuter check: drop os.Clearenv from applyJobEnv.
func TestAJobRunsWithItsEnvironmentAndNothingElse(t *testing.T) {
	saved := os.Environ()
	t.Cleanup(func() {
		os.Clearenv()
		for _, kv := range saved {
			k, v, _ := strings.Cut(kv, "=")
			_ = os.Setenv(k, v)
		}
	})
	_ = os.Setenv("MOCHIII_API_KEY", "sk-from-the-shell")
	if err := applyJobEnv([]string{"HOME=/home/u", "PATH=/usr/bin"}); err != nil {
		t.Fatal(err)
	}
	got := os.Environ()
	slices.Sort(got)
	if !slices.Equal(got, []string{"HOME=/home/u", "PATH=/usr/bin"}) {
		t.Errorf("the run's environment is %v", got)
	}
}
