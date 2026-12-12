package tui

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// THE OPERATING SYSTEM'S TIMER STARTS A JOB (docs/SCHEDULER.md): systemd's
// user timers on Linux (jobtimer_linux.go), launchd's agents on macOS
// (jobtimer_darwin.go), Task Scheduler on Windows (jobtimer_windows.go); other
// systems refuse before anything is written. Mochiii runs no scheduler of its own:
// the system's survives a reboot, catches a run missed while the computer was
// asleep, and shows up in the tools people already use to see what runs.
//
// The timer runs `<program> jobs run <name> --timer` with the job's recorded
// environment and nothing else.

// errJobsNotHere is what `mochiii jobs` and /jobs say on a system without
// jobs (jobsOnThisSystem false, jobtimer_other.go), before anything is read
// or written.
var errJobsNotHere = errors.New("scheduled jobs run on Linux (systemd), macOS (launchd) and Windows (Task Scheduler)")

// jobTimer installs, removes and finds the timer that starts a job.
type jobTimer interface {
	// available reports why this system cannot start jobs; nil when it can.
	available() error
	// install makes the timer start j on s. Its files may go in dir, the job's
	// folder. A failed install leaves nothing behind.
	install(j job, s schedule, dir string) error
	// remove stops the timer, and a run of the job that is going, and takes
	// the timer away. Removing what is not there is not an error.
	remove(name string) error
	// installed reports whether the timer is in place.
	installed(name string) (bool, error)
	// describe says what starts the job, in words.
	describe(name string) string
}

// commandRunner runs a program and returns what it printed. The timers run
// systemctl, launchctl and schtasks through one, so tests never touch the real system.
type commandRunner func(name string, args ...string) ([]byte, error)

// runCommand is the real commandRunner.
func runCommand(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// jobProjectWait is how long a run waits for another job on its project to
// end: its own limit and five minutes. Past it the run is skipped (jobsrun.go),
// on every system, so a launchd agent, which nothing times out, cannot wait
// for ever.
func jobProjectWait(j job) time.Duration { return j.timeout() + 5*time.Minute }

// jobStartTimeout is how long systemd lets one start of a job last: the wait
// on another job of the project, the run's own limit, and five minutes for
// starting and stopping the background service. The runner's own bounds end a
// run first; this stops one that hangs past them.
func jobStartTimeout(j job) time.Duration { return jobProjectWait(j) + j.timeout() + 5*time.Minute }

// commandProblem is a command's failure as one line: its output's first line,
// or the error.
func commandProblem(out []byte, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if line = strings.TrimSpace(line); line != "" {
		return sanitizeText(line)
	}
	if err != nil {
		return err.Error()
	}
	return "it failed"
}

// noControl refuses text a unit file, a plist or a task file cannot carry on one line.
func noControl(what, s string) error {
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s has a control character in it, which a timer cannot carry", what)
	}
	return nil
}
