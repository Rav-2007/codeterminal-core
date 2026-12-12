package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// THE WINDOWS TIMER (jobtimer_schtasks.go), with a fake command runner, on
// every system: the task file's text and the commands' arguments.
// jobtimer_windows_test.go hands a task to Task Scheduler itself, on CI's
// Windows runner.

// schtasksNow is a Thursday morning, 2026-12-10 08:00.
var schtasksNow = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

// A JOB'S TASK, EXACTLY: a weekly calendar trigger from its next time, the
// run started through a hidden console, one at a time, caught up once, as
// this user while they are logged in, stopped when it hangs.
func TestTheTaskSchedulerTaskIsExactlyThis(t *testing.T) {
	j := aJob("morning-tests", "/srv/proj")
	j.Program = `C:\Program Files\A & B\mochiii.exe`
	task, err := schtasksXML(j, mustSchedule(t, "weekly mon 09:30"), `C:\Windows\System32\conhost.exe`, schtasksNow)
	if err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0" encoding="UTF-16"?>
<!-- Mochiii's job morning-tests, written by mochiii jobs add; mochiii jobs remove morning-tests removes it. -->
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
	<RegistrationInfo>
		<Description>Mochiii job morning-tests, Mondays at 09:30</Description>
	</RegistrationInfo>
	<Triggers>
		<CalendarTrigger>
			<StartBoundary>2026-12-14T09:30:00</StartBoundary>
			<Enabled>true</Enabled>
			<ScheduleByWeek>
				<DaysOfWeek>
					<Monday />
				</DaysOfWeek>
				<WeeksInterval>1</WeeksInterval>
			</ScheduleByWeek>
		</CalendarTrigger>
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
		<ExecutionTimeLimit>PT4200S</ExecutionTimeLimit>
		<Priority>7</Priority>
	</Settings>
	<Actions Context="Author">
		<Exec>
			<Command>C:\Windows\System32\conhost.exe</Command>
			<Arguments>--headless &quot;C:\Program Files\A &amp; B\mochiii.exe&quot; jobs run morning-tests --timer</Arguments>
		</Exec>
	</Actions>
</Task>
`
	if task != want {
		t.Errorf("the task is\n%s\nwant\n%s", task, want)
	}
	if got := jobStartTimeout(j); got != 4200*time.Second {
		t.Errorf("the start timeout is %s, which the task should say", got)
	}
}

// EACH SCHEDULE AS A TRIGGER: every N hours repeats from its first time on
// the hours from midnight; weekdays are Monday to Friday; a daily one is
// every day. Each starts at its next time, never one already past.
//
// Neuter check: drop the Repetition from schtasksXML.
func TestEachScheduleIsItsTrigger(t *testing.T) {
	j := aJob("nightly", "/srv/proj")
	for sched, want := range map[string][]string{
		"hourly":         {"<StartBoundary>2026-12-10T09:00:00</StartBoundary>", "<Interval>PT1H</Interval>", "<Duration>P1D</Duration>", "<DaysInterval>1</DaysInterval>"},
		"every 6h":       {"<StartBoundary>2026-12-10T12:00:00</StartBoundary>", "<Interval>PT6H</Interval>", "<DaysInterval>1</DaysInterval>"},
		"daily 07:15":    {"<StartBoundary>2026-12-11T07:15:00</StartBoundary>", "<DaysInterval>1</DaysInterval>"},
		"weekdays 09:00": {"<StartBoundary>2026-12-10T09:00:00</StartBoundary>", "<Monday />\n", "<Friday />\n"},
	} {
		task, err := schtasksXML(j, mustSchedule(t, sched), `C:\Windows\System32\conhost.exe`, schtasksNow)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(task, w) {
				t.Errorf("%s: no %s in\n%s", sched, w, task)
			}
		}
		repeats := strings.Contains(task, "<Repetition>")
		if hourly := strings.HasPrefix(sched, "hourly") || strings.HasPrefix(sched, "every"); repeats != hourly {
			t.Errorf("%s: repeats %v", sched, repeats)
		}
		if sched == "weekdays 09:00" && (strings.Contains(task, "<Saturday />") || strings.Contains(task, "<Sunday />")) {
			t.Errorf("weekdays runs at the weekend:\n%s", task)
		}
	}
}

// WHAT A TASK'S COMMAND LINE CANNOT CARRY IS REFUSED, not written: a line
// break would end the element's text where it is shown, and a " would end
// the program's quoted path and start arguments of its own.
func TestATaskRefusesWhatItCannotCarry(t *testing.T) {
	for _, program := range []string{"C:\\m\r\nX", `C:\a" --evil "b\mochiii.exe`} {
		j := aJob("nightly", "/srv/proj")
		j.Program = program
		if _, err := schtasksXML(j, mustSchedule(t, "hourly"), `C:\Windows\System32\conhost.exe`, schtasksNow); err == nil {
			t.Errorf("a program path %q made a task", program)
		}
	}
}

// ON WINDOWS THE TASK FILE IS WRITTEN IN THE JOB'S FOLDER AND REGISTERED;
// remove stops a run, then deletes the task; a refused registration leaves no
// file, and a task by that name already there is not replaced.
//
// Neuter check: drop the /End call from schtasksTimer.remove.
func TestTheTaskSchedulerTimerRunsTheseCommands(t *testing.T) {
	dir := realTempDir(t)
	system := filepath.Join(dir, "Windows")
	schtasks := filepath.Join(system, "System32", "schtasks.exe")
	f := &fakeCommands{fail: map[string]string{schtasks + " /Query /TN": "ERROR: The system cannot find the file specified."}}
	timer := schtasksTimer{run: f.run, system: system, now: func() time.Time { return schtasksNow }}
	j := aJob("nightly", "/srv/proj")
	if err := timer.install(j, mustSchedule(t, "daily 02:00"), dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "mochiii-job-nightly.xml")
	want := schtasks + " /Query /TN mochiii-job-nightly\n" + schtasks + " /Create /TN mochiii-job-nightly /XML " + file
	if got := strings.Join(f.calls, "\n"); got != want {
		t.Errorf("install ran\n%s\nwant\n%s", got, want)
	}
	data, err := os.ReadFile(file)
	if err != nil || !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		t.Errorf("the task file: %v, starts % x", err, data[:min(len(data), 4)])
	}

	there := &fakeCommands{}
	present := schtasksTimer{run: there.run, system: system, now: timer.now}
	if err := present.install(aJob("other", "/srv/proj"), mustSchedule(t, "daily 02:00"), dir); err == nil ||
		!strings.Contains(err.Error(), "already has a task") {
		t.Errorf("a task by that name already there: %v", err)
	}
	if err := present.remove("nightly"); err != nil {
		t.Fatal(err)
	}
	want = schtasks + " /Query /TN mochiii-job-other\n" + schtasks + " /End /TN mochiii-job-nightly\n" +
		schtasks + " /Query /TN mochiii-job-nightly\n" + schtasks + " /Delete /TN mochiii-job-nightly /F"
	if got := strings.Join(there.calls, "\n"); got != want {
		t.Errorf("remove ran\n%s\nwant\n%s", got, want)
	}

	f.calls = nil
	if err := timer.remove("nightly"); err != nil {
		t.Errorf("removing a task that is not there: %v", err)
	}
	if strings.Contains(strings.Join(f.calls, "\n"), "/Delete") {
		t.Errorf("a task that is not there was deleted: %v", f.calls)
	}

	_ = os.Remove(file)
	refused := &fakeCommands{fail: map[string]string{
		schtasks + " /Query /TN": "ERROR: The system cannot find the file specified.",
		schtasks + " /Create":    "ERROR: Access is denied.",
	}}
	err = schtasksTimer{run: refused.run, system: system, now: timer.now}.install(j, mustSchedule(t, "daily 02:00"), dir)
	if err == nil || !strings.Contains(err.Error(), "Access is denied") {
		t.Errorf("a refused registration: %v", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a refused registration left its file: %v", err)
	}
}

// WITHOUT WINDOWS' FOLDER THERE IS NO schtasks TO RUN, and nothing is run
// from wherever the command was typed.
func TestNoSystemRootNoTask(t *testing.T) {
	f := &fakeCommands{}
	timer := schtasksTimer{run: f.run, system: "", now: time.Now}
	if err := timer.available(); err == nil || !strings.Contains(err.Error(), "SystemRoot") {
		t.Errorf("available: %v", err)
	}
	if err := timer.install(aJob("nightly", "/srv/proj"), mustSchedule(t, "hourly"), realTempDir(t)); err == nil {
		t.Error("install without SystemRoot")
	}
	if len(f.calls) > 0 {
		t.Errorf("schtasks was run: %v", f.calls)
	}
}

// A TASK FILE IS UTF-16, little endian, after a byte-order mark, with
// Windows' line ends: what schtasks /XML reads.
func TestATaskFileIsUTF16(t *testing.T) {
	data := utf16File("<a>é\n</a>")
	if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || len(data)%2 != 0 {
		t.Fatalf("% x", data)
	}
	units := make([]uint16, (len(data)-2)/2)
	for i := range units {
		units[i] = uint16(data[2+2*i]) | uint16(data[3+2*i])<<8
	}
	if got := string(utf16.Decode(units)); got != "<a>é\r\n</a>" {
		t.Errorf("%q", got)
	}
}

// WINDOWS' VARIABLES ARE KEPT WHATEVER THEIR CASE, and its list is its own: a
// Windows job keeps Path, SystemRoot and LOCALAPPDATA, never a key, and a
// Linux job keeps none of Windows' names.
//
// Neuter check: compare with == in jobEnvKeyOn's Windows case.
func TestAWindowsJobKeepsItsOwnEnvironment(t *testing.T) {
	environ := []string{`Path=C:\Windows\system32`, `SystemRoot=C:\Windows`, `LOCALAPPDATA=C:\Users\u\AppData\Local`,
		`USERPROFILE=C:\Users\u`, `https_proxy=http://p:3128`, `=C:=C:\work`, "MOCHIII_API_KEY=sk-secret",
		"OPENAI_API_KEY=sk-other", "GITHUB_TOKEN=ghp_x", "XDG_STATE_HOME=/s", "LC_ALL=C"}
	got, err := jobEnvOn("windows", environ)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`LOCALAPPDATA=C:\Users\u\AppData\Local`, `Path=C:\Windows\system32`, `SystemRoot=C:\Windows`,
		`USERPROFILE=C:\Users\u`, `https_proxy=http://p:3128`}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Windows kept %v\nwant %v", got, want)
	}
	if got, _ := jobEnvOn("linux", environ); strings.Join(got, "|") != "LC_ALL=C|XDG_STATE_HOME=/s|https_proxy=http://p:3128" {
		t.Errorf("Linux kept %v", got)
	}
}
