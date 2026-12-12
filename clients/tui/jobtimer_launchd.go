package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A JOB ON MACOS: a launchd agent, ~/Library/LaunchAgents/mochiii.job.<name>.plist,
// loaded into the login session's domain (`launchctl bootstrap gui/<uid>`) and
// taken out with `bootout`.
//
//   - StartCalendarInterval: the schedule, one entry per time it runs.
//   - A run missed while the Mac was asleep happens once when it wakes
//     (launchd coalesces them); one missed while it was off does not.
//   - EnvironmentVariables: the job's recorded environment, which jobsrun.go
//     also makes the run's whole environment.
//
// An agent runs while its user is logged in at the Mac (docs/SCHEDULER.md).

// launchdTimer is the launchd implementation of jobTimer. It is built on every
// system so its plist can be tested anywhere; jobtimer_darwin.go uses it.
type launchdTimer struct {
	run    commandRunner
	agents string // ~/Library/LaunchAgents
	uid    int
}

// launchctl is where macOS keeps it.
const launchctl = "/bin/launchctl"

// launchdLabel is a job's launchd label.
func launchdLabel(name string) string { return "mochiii.job." + name }

func (t launchdTimer) domain() string { return fmt.Sprintf("gui/%d", t.uid) }

func (t launchdTimer) plistPath(name string) string {
	return filepath.Join(t.agents, launchdLabel(name)+".plist")
}

// errNoAgentsFolder is a home folder that is not known: no LaunchAgents.
var errNoAgentsFolder = errors.New("jobs need your home folder, for ~/Library/LaunchAgents, and it is not known here (HOME is not set)")

func (t launchdTimer) available() error {
	if !filepath.IsAbs(t.agents) {
		return errNoAgentsFolder
	}
	if out, err := t.run(launchctl, "print", t.domain()); err != nil {
		return fmt.Errorf("jobs run as launchd agents in your login session, and launchctl has no %s here "+
			"(log in at the Mac itself; %s)", t.domain(), commandProblem(out, err))
	}
	return nil
}

func (t launchdTimer) describe(name string) string {
	return "launchd's agent " + launchdLabel(name)
}

func (t launchdTimer) install(j job, s schedule, _ string) error {
	plist, err := launchdPlist(j, s)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(t.agents) {
		return errNoAgentsFolder
	}
	if err := os.MkdirAll(t.agents, 0o755); err != nil {
		return err
	}
	path := t.plistPath(j.Name)
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	if err := writePrivate(path, []byte(plist)); err != nil {
		return err
	}
	if out, err := t.run(launchctl, "bootstrap", t.domain(), path); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("launchctl bootstrap: %s", commandProblem(out, err))
	}
	return nil
}

func (t launchdTimer) remove(name string) error {
	// bootout stops a run that is going, and unloads the agent.
	out, err := t.run(launchctl, "bootout", t.domain()+"/"+launchdLabel(name))
	if err != nil && !serviceAbsent(out) {
		return fmt.Errorf("launchctl bootout: %s", commandProblem(out, err))
	}
	if err := os.Remove(t.plistPath(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// serviceAbsent reports whether launchctl's output says nothing by that label
// is loaded.
func serviceAbsent(out []byte) bool {
	s := strings.ToLower(string(out))
	return strings.Contains(s, "no such process") || strings.Contains(s, "could not find service") ||
		strings.Contains(s, "not find")
}

func (t launchdTimer) installed(name string) (bool, error) {
	_, err := t.run(launchctl, "print", t.domain()+"/"+launchdLabel(name))
	return err == nil, nil
}

// launchdPlist is a job's agent, as an XML property list.
func launchdPlist(j job, s schedule) (string, error) {
	if err := noControl("the program's path", j.Program); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Mochiii's job ` + j.Name + `, written by mochiii jobs add; mochiii jobs remove ` + j.Name + ` removes it. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchdLabel(j.Name) + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, arg := range []string{j.Program, "jobs", "run", j.Name, "--timer"} {
		b.WriteString("\t\t<string>" + xmlText(arg) + "</string>\n")
	}
	b.WriteString("\t</array>\n\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	env := slices.Clone(j.Env)
	slices.Sort(env)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if err := noControl(k, v); err != nil {
			return "", err
		}
		b.WriteString("\t\t<key>" + xmlText(k) + "</key>\n\t\t<string>" + xmlText(v) + "</string>\n")
	}
	b.WriteString("\t</dict>\n\t<key>StartCalendarInterval</key>\n")
	intervals := s.calendarIntervals()
	if len(intervals) > 1 {
		b.WriteString("\t<array>\n")
	}
	for _, in := range intervals {
		indent := "\t"
		if len(intervals) > 1 {
			indent = "\t\t"
		}
		b.WriteString(indent + "<dict>\n")
		for _, key := range []string{"Weekday", "Hour", "Minute"} {
			if v, ok := in[key]; ok {
				fmt.Fprintf(&b, "%s\t<key>%s</key>\n%s\t<integer>%d</integer>\n", indent, key, indent, v)
			}
		}
		b.WriteString(indent + "</dict>\n")
	}
	if len(intervals) > 1 {
		b.WriteString("\t</array>\n")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.String(), nil
}

// xmlText is s escaped as XML character data.
func xmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}
