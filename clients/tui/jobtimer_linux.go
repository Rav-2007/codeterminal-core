package tui

// jobsOnThisSystem: jobs run here.
const jobsOnThisSystem = true

// systemJobTimer is this system's timer: systemd's user timers
// (jobtimer_systemd.go).
func systemJobTimer(run commandRunner) jobTimer { return systemdTimer{run: run} }
