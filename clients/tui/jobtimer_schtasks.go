package tui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

// A JOB ON WINDOWS: a Task Scheduler task, mochiii-job-<name>, registered from
// a task file written in the job's own folder (`schtasks /Create /XML`) and
// deleted with `schtasks /Delete`.
//
//   - A calendar trigger: the schedule. hourly and every N hours are a daily
//     trigger at the first of its times that repeats every N hours for a day.
//   - StartWhenAvailable: a run missed while the computer was off or asleep
//     happens once when it is back, never as a backlog.
//   - MultipleInstancesPolicy IgnoreNew: a run is not started while the run
//     before is still going (the runner's own lock also says "skipped").
//   - ExecutionTimeLimit: a run that hangs is stopped (jobStartTimeout).
//   - InteractiveToken: the task runs as this user while they are logged in,
//     as a systemd user timer and a launchd agent do, and Windows keeps no
//     password for it.
//   - The run starts through conhost --headless: a console program a task
//     starts otherwise opens a window for as long as it runs, and closing that
//     window would end the run.
//   - A task carries no environment: the runner replaces its whole
//     environment with the job's recorded one (applyJobEnv), as on the others.
//
// The battery settings are off, so a laptop on battery runs its jobs as a
// plugged-in one does, as on Linux and macOS.

// schtasksTimer is the Task Scheduler implementation of jobTimer. It is built
// on every system so its task file can be tested anywhere;
// jobtimer_windows.go uses it.
type schtasksTimer struct {
	run commandRunner
	// system is Windows' own folder (%SystemRoot%), where schtasks.exe and
	// conhost.exe are.
	system string
	// now is when a new task's schedule starts counting from.
	now func() time.Time
}

// taskName is a job's task name, in the root folder of the Task Scheduler
// Library: a user who is not an administrator may not make a folder there.
func taskName(name string) string { return "mochiii-job-" + name }

func (t schtasksTimer) schtasks() string { return filepath.Join(t.system, "System32", "schtasks.exe") }
func (t schtasksTimer) conhost() string  { return filepath.Join(t.system, "System32", "conhost.exe") }

func (t schtasksTimer) available() error {
	if !filepath.IsAbs(t.system) {
		return fmt.Errorf("jobs are started by Task Scheduler, and Windows' folder is not known here (SystemRoot is not set)")
	}
	if out, err := t.run(t.schtasks(), "/Query", "/FO", "CSV", "/NH"); err != nil {
		return fmt.Errorf("jobs are started by Task Scheduler, and it does not answer here (schtasks: %s)", commandProblem(out, err))
	}
	return nil
}

func (t schtasksTimer) describe(name string) string {
	return "Task Scheduler's task " + taskName(name)
}

func (t schtasksTimer) install(j job, s schedule, dir string) error {
	if !filepath.IsAbs(t.system) {
		return t.available()
	}
	task, err := schtasksXML(j, s, t.conhost(), t.now())
	if err != nil {
		return err
	}
	if ok, _ := t.installed(j.Name); ok {
		return fmt.Errorf("Task Scheduler already has a task named %s", taskName(j.Name))
	}
	path := filepath.Join(dir, taskName(j.Name)+".xml")
	if err := writePrivate(path, utf16File(task)); err != nil {
		return err
	}
	if out, err := t.run(t.schtasks(), "/Create", "/TN", taskName(j.Name), "/XML", path); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("schtasks /Create: %s", commandProblem(out, err))
	}
	return nil
}

func (t schtasksTimer) remove(name string) error {
	// /End stops a run that is going; it fails when none is, which is fine.
	// Whether the task is there is asked rather than read from an error,
	// whose words are in the language Windows speaks.
	_, _ = t.run(t.schtasks(), "/End", "/TN", taskName(name))
	if ok, _ := t.installed(name); !ok {
		return nil
	}
	if out, err := t.run(t.schtasks(), "/Delete", "/TN", taskName(name), "/F"); err != nil {
		return fmt.Errorf("schtasks /Delete: %s", commandProblem(out, err))
	}
	return nil
}

func (t schtasksTimer) installed(name string) (bool, error) {
	_, err := t.run(t.schtasks(), "/Query", "/TN", taskName(name))
	return err == nil, nil
}

// schtasksXML is a job's task, in Task Scheduler's XML. The schedule starts
// counting from its first time after now, so registering the task never
// counts as a run that was missed.
func schtasksXML(j job, s schedule, conhost string, now time.Time) (string, error) {
	if err := noControl("the program's path", j.Program); err != nil {
		return "", err
	}
	if strings.Contains(j.Program, `"`) {
		return "", fmt.Errorf("the program's path has a \" in it, which a task's command line cannot carry")
	}
	first := s.next(now)
	trigger := "\t\t\t<ScheduleByDay>\n\t\t\t\t<DaysInterval>1</DaysInterval>\n\t\t\t</ScheduleByDay>\n"
	repeat := ""
	switch s.kind {
	case scheduleHourly, scheduleEvery:
		// first is on the hours from midnight already (schedule.next), so
		// repeating from it every N hours for a day keeps to them.
		every := max(s.every, 1)
		repeat = fmt.Sprintf("\t\t\t<Repetition>\n\t\t\t\t<Interval>PT%dH</Interval>\n\t\t\t\t<Duration>P1D</Duration>\n"+
			"\t\t\t\t<StopAtDurationEnd>false</StopAtDurationEnd>\n\t\t\t</Repetition>\n", every)
	case scheduleWeekdays, scheduleWeekly:
		days := []time.Weekday{s.weekday}
		if s.kind == scheduleWeekdays {
			days = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}
		}
		var b strings.Builder
		b.WriteString("\t\t\t<ScheduleByWeek>\n\t\t\t\t<DaysOfWeek>\n")
		for _, d := range days {
			b.WriteString("\t\t\t\t\t<" + d.String() + " />\n")
		}
		b.WriteString("\t\t\t\t</DaysOfWeek>\n\t\t\t\t<WeeksInterval>1</WeeksInterval>\n\t\t\t</ScheduleByWeek>\n")
		trigger = b.String()
	}
	args := fmt.Sprintf(`--headless "%s" jobs run %s --timer`, j.Program, j.Name)
	return `<?xml version="1.0" encoding="UTF-16"?>
<!-- Mochiii's job ` + j.Name + `, written by mochiii jobs add; mochiii jobs remove ` + j.Name + ` removes it. -->
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
	<RegistrationInfo>
		<Description>Mochiii job ` + j.Name + `, ` + xmlText(s.describe()) + `</Description>
	</RegistrationInfo>
	<Triggers>
		<CalendarTrigger>
			<StartBoundary>` + first.Format("2006-01-02T15:04:05") + `</StartBoundary>
` + repeat + `			<Enabled>true</Enabled>
` + trigger + `		</CalendarTrigger>
	</Triggers>
	<Principals>
		<Principal id="Author">
			<LogonType>InteractiveToken</LogonType>
			<RunLevel>LeastPrivilege</RunLevel>
		</Principal>
	</Principals>
	<Settings>
		<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
		<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
		<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
		<StartWhenAvailable>true</StartWhenAvailable>
		<RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
		<IdleSettings>
			<StopOnIdleEnd>false</StopOnIdleEnd>
			<RestartOnIdle>false</RestartOnIdle>
		</IdleSettings>
		<AllowStartOnDemand>true</AllowStartOnDemand>
		<Enabled>true</Enabled>
		<Hidden>false</Hidden>
		<RunOnlyIfIdle>false</RunOnlyIfIdle>
		<WakeToRun>false</WakeToRun>
		<ExecutionTimeLimit>PT` + fmt.Sprint(int64(jobStartTimeout(j).Seconds())) + `S</ExecutionTimeLimit>
		<Priority>7</Priority>
	</Settings>
	<Actions Context="Author">
		<Exec>
			<Command>` + xmlText(conhost) + `</Command>
			<Arguments>` + xmlText(args) + `</Arguments>
		</Exec>
	</Actions>
</Task>
`, nil
}

// utf16File is text as Task Scheduler reads a task file: UTF-16, little
// endian, after a byte-order mark, with Windows' line ends.
func utf16File(s string) []byte {
	units := utf16.Encode([]rune(strings.ReplaceAll(s, "\n", "\r\n")))
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xFE})
	_ = binary.Write(&b, binary.LittleEndian, units)
	return b.Bytes()
}
