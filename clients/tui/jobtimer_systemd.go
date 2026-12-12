package tui

import (
	"fmt"
	"path/filepath"
	"strings"
)

// A JOB ON LINUX: a systemd user timer and the service it starts, written as
// two unit files in the job's own folder and linked into the user's unit
// search path (`systemctl --user link`), then enabled. `disable` takes the
// links away again, which is all `remove` has to undo outside the job's
// folder.
//
//   - Type=oneshot: the run is the service; systemd starts it only when the
//     run before has ended.
//   - Persistent=true: a run missed while the computer was off or asleep
//     happens once when it is back, never as a backlog.
//   - TimeoutStartSec: a run that hangs is stopped (jobStartTimeout).
//   - The run gets the job's recorded environment through Environment=
//     lines, and jobsrun.go replaces its whole environment with exactly that
//     list, so nothing the user manager carries reaches it.
//
// A user timer runs while its user is logged in (no linger: docs/SCHEDULER.md).

// systemdTimer is the systemd implementation of jobTimer. It is built on
// every system so its files can be tested anywhere; jobtimer_linux.go uses it.
type systemdTimer struct{ run commandRunner }

// unitName is a job's systemd unit name, without the suffix.
func unitName(name string) string { return "mochiii-job-" + name }

func (t systemdTimer) available() error {
	if out, err := t.run("systemctl", "--user", "show", "--property=Version", "--value"); err != nil {
		return fmt.Errorf("jobs are started by your systemd user manager, and this system has none that answers "+
			"(systemctl --user: %s)", commandProblem(out, err))
	}
	return nil
}

func (t systemdTimer) describe(name string) string {
	return "systemd's user timer " + unitName(name) + ".timer"
}

func (t systemdTimer) install(j job, s schedule, dir string) error {
	service, timer, err := systemdUnits(j, s)
	if err != nil {
		return err
	}
	unit := unitName(j.Name)
	servicePath, timerPath := filepath.Join(dir, unit+".service"), filepath.Join(dir, unit+".timer")
	if err := writePrivate(servicePath, []byte(service)); err != nil {
		return err
	}
	if err := writePrivate(timerPath, []byte(timer)); err != nil {
		return err
	}
	if out, err := t.run("systemctl", "--user", "link", servicePath, timerPath); err != nil {
		_ = t.remove(j.Name)
		return fmt.Errorf("systemctl --user link: %s", commandProblem(out, err))
	}
	if out, err := t.run("systemctl", "--user", "enable", "--now", unit+".timer"); err != nil {
		_ = t.remove(j.Name)
		return fmt.Errorf("systemctl --user enable: %s", commandProblem(out, err))
	}
	return nil
}

func (t systemdTimer) remove(name string) error {
	unit := unitName(name)
	// The timer first, then a run that is going; the timer's record of its
	// last run (Persistent=) with them; then the links. disable reloads the
	// manager, which then has no such units.
	_, _ = t.run("systemctl", "--user", "stop", unit+".timer", unit+".service")
	_, _ = t.run("systemctl", "--user", "clean", "--what=state", unit+".timer")
	_, _ = t.run("systemctl", "--user", "reset-failed", unit+".timer", unit+".service")
	if out, err := t.run("systemctl", "--user", "disable", unit+".timer", unit+".service"); err != nil && !unitAbsent(out) {
		return fmt.Errorf("systemctl --user disable: %s", commandProblem(out, err))
	}
	return nil
}

// unitAbsent reports whether systemctl's output says the unit does not exist,
// which for remove means there was nothing to take away.
func unitAbsent(out []byte) bool {
	s := strings.ToLower(string(out))
	return strings.Contains(s, "does not exist") || strings.Contains(s, "not found") || strings.Contains(s, "no such file")
}

func (t systemdTimer) installed(name string) (bool, error) {
	out, err := t.run("systemctl", "--user", "is-enabled", unitName(name)+".timer")
	state := strings.TrimSpace(string(out))
	if err != nil && state == "" {
		return false, err
	}
	return state == "enabled", nil
}

// systemdUnits are a job's two unit files.
func systemdUnits(j job, s schedule) (service, timer string, err error) {
	program, err := systemdWord(j.Program, true)
	if err != nil {
		return "", "", fmt.Errorf("the program's path: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Mochiii's job %s, written by `mochiii jobs add`; `mochiii jobs remove %s` removes it.\n", j.Name, j.Name)
	fmt.Fprintf(&b, "[Unit]\nDescription=Mochiii job %s\n\n[Service]\nType=oneshot\n", j.Name)
	fmt.Fprintf(&b, "ExecStart=%s jobs run %s --timer\n", program, j.Name)
	for _, kv := range j.Env {
		w, err := systemdWord(kv, false)
		if err != nil {
			return "", "", fmt.Errorf("the environment: %w", err)
		}
		fmt.Fprintf(&b, "Environment=%s\n", w)
	}
	fmt.Fprintf(&b, "TimeoutStartSec=%d\n", int64(jobStartTimeout(j).Seconds()))
	service = b.String()
	timer = fmt.Sprintf("# Mochiii's job %s, written by `mochiii jobs add`; `mochiii jobs remove %s` removes it.\n"+
		"[Unit]\nDescription=Mochiii job %s, %s\n\n[Timer]\nOnCalendar=%s\nPersistent=true\n\n"+
		"[Install]\nWantedBy=timers.target\n", j.Name, j.Name, j.Name, s.describe(), s.onCalendar())
	return service, timer, nil
}

// systemdWord is s as one double-quoted word of a unit file: % doubled (a
// specifier otherwise), \ and " escaped, and, on an Exec line, $ doubled (a
// variable otherwise). Environment= does not expand $. A control character
// is refused: a newline would end the line and start another directive.
func systemdWord(s string, execLine bool) (string, error) {
	if err := noControl("it", s); err != nil {
		return "", err
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "%", "%%")
	if execLine {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	return `"` + s + `"`, nil
}
