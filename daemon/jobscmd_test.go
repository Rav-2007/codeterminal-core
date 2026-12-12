package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// `mochiii jobs` in the one binary (jobscmd.go, docs/SCHEDULER.md).

// THE TIMER'S COMMAND LINE REACHES THE JOBS ROW: `mochiii jobs run <name>
// --timer` is what every systemd unit and launchd agent starts.
func TestJobsIsARowOfTheOneBinary(t *testing.T) {
	args := []string{"/home/u/.mochiii/bin/mochiii", "jobs", "run", "nightly", "--timer"}
	role, rest := programOf(args)
	if role != programDaemon || !slices.Equal(rest, args[1:]) {
		t.Fatalf("programOf(%q) = %v %q", args, role, rest)
	}
	sc, ok := findSubcommand(rest[0])
	if !ok || sc.name != "jobs" || sc.run == nil || !strings.Contains(sc.summary, "docs/SCHEDULER.md") {
		t.Errorf("the jobs row: %+v %v", sc, ok)
	}
}

// NOT UNDER THE DAEMON'S NAME: the VS Code extension's copy of this binary is
// mochiii-daemon, and jobs belong to the terminal.
//
// Neuter check: drop the name check from runJobsCommand, and this test runs
// the client's jobs command, which exits the test binary.
func TestJobsAreRefusedUnderTheDaemonsName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	for _, name := range []string{"/ext/daemon/mochiii-daemon", `C:\ext\daemon\MOCHIII-DAEMON.EXE`} {
		os.Args = []string{name, "jobs", "frobnicate"}
		if err := runJobsCommand([]string{"frobnicate"}, nil); err == nil || !strings.Contains(err.Error(), "`mochiii jobs`") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// NOTHING THE AGENT RUNS CAN SCHEDULE: no program that makes a timer, and no
// Windows shell or console host that could run one (powershell's
// Register-ScheduledTask, conhost starting schtasks), can be added to
// sandbox_exec's programs, in any case of its name.
func TestNoSchedulerCanBeAnExtraProgram(t *testing.T) {
	for _, name := range []string{"launchctl", "schtasks", "SchTasks", "crontab", "at", "systemctl", "systemd-run",
		"cmd", "powershell", "PowerShell", "pwsh", "conhost", "wscript", "cscript"} {
		if err := validateExtraPrograms([]string{name}); err == nil || !strings.Contains(err.Error(), "is refused") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
