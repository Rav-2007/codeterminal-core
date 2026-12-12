package tui

import (
	"os"
	"time"
)

// jobsOnThisSystem: jobs run here.
const jobsOnThisSystem = true

// systemJobTimer is this system's timer: Task Scheduler (jobtimer_schtasks.go).
// Windows' folder comes from SystemRoot, which every Windows process is given;
// without it the timer refuses rather than guess.
func systemJobTimer(run commandRunner) jobTimer {
	return schtasksTimer{run: run, system: os.Getenv("SystemRoot"), now: time.Now}
}
