package tui

import (
	"os"
	"path/filepath"
)

// jobsOnThisSystem: jobs run here.
const jobsOnThisSystem = true

// systemJobTimer is this system's timer: launchd's agents
// (jobtimer_launchd.go), in this user's ~/Library/LaunchAgents. A home that
// is not known leaves a relative folder, which the timer refuses.
func systemJobTimer(run commandRunner) jobTimer {
	home, _ := os.UserHomeDir()
	return launchdTimer{run: run, agents: filepath.Join(home, "Library", "LaunchAgents"), uid: os.Getuid()}
}
