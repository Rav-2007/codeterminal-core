//go:build !linux && !darwin

package tui

// jobsOnThisSystem is false: jobs run on Linux and macOS, and Windows' Task
// Scheduler is next. `mochiii jobs` and /jobs say so (errJobsNotHere) and do
// nothing else.
const jobsOnThisSystem = false

// systemJobTimer is a timer that is not there.
func systemJobTimer(commandRunner) jobTimer { return noJobTimer{} }

type noJobTimer struct{}

func (noJobTimer) available() error                    { return errJobsNotHere }
func (noJobTimer) install(job, schedule, string) error { return errJobsNotHere }
func (noJobTimer) remove(string) error                 { return nil }
func (noJobTimer) installed(string) (bool, error)      { return false, nil }
func (noJobTimer) describe(string) string              { return "nothing on this system" }
