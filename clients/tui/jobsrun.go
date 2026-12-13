package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// ONE RUN OF A JOB (docs/SCHEDULER.md): `mochiii jobs run <name>`, from the
// timer (--timer) or from a terminal.
//
//  1. the job file is read and checked again (jobs.go);
//  2. the job's lock: a run of this job still going makes this one "skipped";
//  3. the project's lock: two jobs on one project run one after the other,
//     so one never stops a background service the other is using;
//  4. a "running" record;
//  5. the project must still be the folder the job was added for;
//  6. the project's background service: the one running, or one started
//     for the run (and stopped after it, afterRun);
//  7. the headless run, --output json into the record: the daemon refuses
//     before any model call when today's limit is met, and a run with no key
//     stops before sending (headless.go);
//  8. the final record, and the oldest pruned past 50.
//
// A run stopped at 2, 3, 5, 6 or 7's checks asked the model nothing and spent
// nothing, and its record says so ("stopped").

// The ways a run is started, as its record says.
const (
	jobByTimer = "timer"
	jobByYou   = "you"
)

// jobRunner is what one run uses, passed in so a test runs it against fakes.
type jobRunner struct {
	by     string
	errOut io.Writer // the timer's journal, or the terminal
	// ensure makes sure a background service serves root and reports whether
	// it started one; stop stops the one serving the folder.
	ensure func(root string, status io.Writer) (started bool, err error)
	stop   func(status io.Writer) error
	now    func() time.Time
	// lockRetry is how long a run tries for its job's lock before it decides
	// the run before it is still going: a look at the lock (readRun) holds it
	// for an instant.
	lockRetry time.Duration
	// projectWait is how long a run waits for another job on its project.
	projectWait func(job) time.Duration
}

// newJobRunner is the real one.
func newJobRunner(by string, errOut io.Writer) jobRunner {
	return jobRunner{by: by, errOut: errOut, ensure: ensureInstalledDaemon, stop: stopDaemon, now: time.Now,
		lockRetry: 2 * time.Second, projectWait: jobProjectWait}
}

// ensureInstalledDaemon is ensureDaemon for the daemon installed beside this
// program; a build with none installed does nothing, as prepareDaemon does.
func ensureInstalledDaemon(root string, status io.Writer) (bool, error) {
	daemon, config, ok := installedDaemon()
	if !ok {
		return false, nil
	}
	return ensureDaemon(daemon, config, root, status)
}

// run runs the job once and returns the exit code: the headless run's, 0 for
// a skipped run, 1 when the job could not run.
func (r jobRunner) run(name string) (int, jobRun) {
	j, err := loadJob(name)
	if err != nil {
		say(r.errOut, "error: %v\n", err)
		return exitError, jobRun{}
	}
	o, _, err := j.check()
	if err != nil { // loadJob checked it; kept for the options
		say(r.errOut, "error: %v\n", err)
		return exitError, jobRun{}
	}
	dir, err := jobDir(name)
	if err != nil {
		say(r.errOut, "error: %v\n", err)
		return exitError, jobRun{}
	}
	started := r.now()
	rec := jobRun{Schema: jobRunSchema, Job: name, Stamp: runStamp(started), By: r.by, Started: started,
		State: runRunning, PID: os.Getpid()}
	finish := func(state, why string, code int, res *headlessResult) (int, jobRun) {
		ended := r.now()
		rec.Ended, rec.State, rec.Why, rec.Exit, rec.Result = &ended, state, why, code, res
		if err := writeRun(name, rec); err != nil {
			say(r.errOut, "error: the run's record was not written: %v\n", err)
		}
		if err := pruneRuns(name); err != nil {
			say(r.errOut, "warning: old records were not pruned: %v\n", err)
		}
		return code, rec
	}

	lock, err := r.lockJob(filepath.Join(dir, "lock"))
	if err != nil {
		return finish(runStopped, "its lock could not be taken: "+err.Error(), exitError, nil)
	}
	if lock == nil {
		return finish(runSkipped, "the run before it was still going", exitDone, nil)
	}
	defer lock.release()

	wait := r.projectWait(j)
	plock, err := r.takeProjectLock(j.Root, wait)
	if err != nil {
		return finish(runStopped, "the project's lock could not be taken: "+err.Error(), exitError, nil)
	}
	if plock == nil {
		return finish(runSkipped, "another job on this project was still running after "+waitText(wait),
			exitDone, nil)
	}
	defer plock.release()
	if err := writeRun(name, rec); err != nil {
		say(r.errOut, "warning: the running record was not written: %v\n", err)
	}

	if root, err := editapply.ResolveRealWorkspaceRoot(j.Root); err != nil || root != j.Root {
		return finish(runStopped, "the project folder "+j.Root+" is gone or has moved", exitError, nil)
	}
	setDaemonWorkspaceRoot(j.Root)
	startedService, err := r.ensure(j.Root, r.errOut)
	if err != nil {
		return finish(runStopped, "Mochiii's background service did not start: "+recordLine(err.Error()), exitError, nil)
	}
	var out bytes.Buffer
	o.proposals = &rec.Proposals
	code := runHeadless(j.Prompt, o, j.Root, oneShotIO{out: &out, err: io.Discard})
	afterRun(startedService, false, r.stop, r.errOut)

	var res headlessResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return finish(runFailed, "the run's result did not read: "+err.Error(), code, nil)
	}
	state, why := runOutcome(res)
	return finish(state, why, code, &res)
}

// lockJob takes the job's own lock, trying for lockRetry; nil with no
// error means the run before still holds it.
func (r jobRunner) lockJob(path string) (*jobLock, error) {
	deadline := r.now().Add(r.lockRetry)
	for {
		l, ok, err := takeJobLock(path)
		if err != nil || ok {
			return l, err
		}
		if !r.now().Before(deadline) {
			return nil, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// jobLockPoll is how often a run waiting for its project looks again.
const jobLockPoll = 200 * time.Millisecond

// takeProjectLock takes the lock of the job's project, waiting up to wait for
// another job on it to end; nil with no error means it waited that long.
func (r jobRunner) takeProjectLock(root string, wait time.Duration) (*jobLock, error) {
	base, err := jobsDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, projectLocks)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := checkPrivate(dir, true); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, protocol.WorkspaceTag(root)+".lock")
	if l, ok, err := takeJobLock(path); err != nil || ok {
		return l, err
	}
	say(r.errOut, "Another job on this project is running; this one waits for it, for up to %s.\n", waitText(wait))
	for deadline := r.now().Add(wait); r.now().Before(deadline); {
		time.Sleep(jobLockPoll)
		if l, ok, err := takeJobLock(path); err != nil || ok {
			return l, err
		}
	}
	return nil, nil
}

// runOutcome is a finished run's state, and why when it is not done.
//
// "stopped" is kept for the ends that come before the question reaches the
// model: no key (headless.go stops before sending), today's limit (the
// daemon refuses before any model call), and a service that could not be
// reached or asked. A run's record must never say "nothing was spent" when
// something was, so every other error is "failed".
func runOutcome(res headlessResult) (state, why string) {
	switch stop := res.Stop; {
	case stop == "done":
		return runDone, ""
	case strings.HasPrefix(stop, "incomplete:"):
		return runIncomplete, incompleteWhy(strings.TrimPrefix(stop, "incomplete:"))
	case stop == "error:no_key":
		return runStopped, "no API key is stored"
	case stop == "error:spend_limit", stop == "error:connect", stop == "error:daemon", stop == "error:send":
		return runStopped, recordLine(res.Error)
	}
	return runFailed, recordLine(res.Error)
}

// incompleteWhy is why a run ended before it finished, in words.
func incompleteWhy(reason string) string {
	switch reason {
	case protocol.IncompleteTimeout:
		return "it reached its time limit"
	case protocol.IncompleteMaxCalls:
		return "it reached its tool-call limit"
	case protocol.IncompleteMaxTokens:
		return "it reached its token cap"
	case protocol.IncompleteMaxUSD:
		return "it reached its dollar cap"
	case "interrupted":
		return "it was interrupted"
	}
	if state, ok := strings.CutPrefix(reason, "task_"); ok {
		return "the task did not finish (" + state + ")"
	}
	return "it stopped early (" + reason + ")"
}

// recordLine is text from a run's record as one line: sanitised, its
// whitespace run together, and bounded.
func recordLine(s string) string {
	s = strings.Join(strings.Fields(sanitizeText(s)), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:299]) + "…"
	}
	return s
}

// applyJobEnv makes env this process's whole environment, so the run and a
// background service it starts see the job's recorded variables and nothing
// that the user manager or launchd carries.
func applyJobEnv(env []string) error {
	os.Clearenv()
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("%q is not a variable", kv)
		}
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}
