package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// THE TIMERS (jobtimer_*.go), with a fake command runner: no test touches the
// real systemd or launchd (jobtimer_darwin_test.go does, on CI's Mac only).

// fakeCommands records every command and answers from fail.
type fakeCommands struct {
	calls []string
	fail  map[string]string // a call's prefix -> the output it fails with
}

func (f *fakeCommands) run(name string, args ...string) ([]byte, error) {
	call := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, call)
	for prefix, out := range f.fail {
		if strings.HasPrefix(call, prefix) {
			return []byte(out), errors.New("exit status 1")
		}
	}
	if strings.Contains(call, "is-enabled") {
		return []byte("enabled\n"), nil
	}
	return nil, nil
}

// A JOB'S SYSTEMD UNITS, EXACTLY: a oneshot service that runs `jobs run
// <name> --timer` with the recorded environment and a start timeout, and a
// persistent timer on the schedule.
func TestTheSystemdUnitsAreExactlyThese(t *testing.T) {
	j := aJob("morning-tests", "/srv/proj")
	j.Program = "/opt/my apps/mochiii"
	j.Env = []string{"HOME=/home/u", "PATH=/usr/bin:/bin", `LANG=a"b\c%d$e`}
	service, timer, err := systemdUnits(j, mustSchedule(t, "weekdays 09:00"))
	if err != nil {
		t.Fatal(err)
	}
	wantService := "# Mochiii's job morning-tests, written by `mochiii jobs add`; `mochiii jobs remove morning-tests` removes it.\n" +
		"[Unit]\nDescription=Mochiii job morning-tests\n\n[Service]\nType=oneshot\n" +
		`ExecStart="/opt/my apps/mochiii" jobs run morning-tests --timer` + "\n" +
		`Environment="HOME=/home/u"` + "\n" +
		`Environment="PATH=/usr/bin:/bin"` + "\n" +
		`Environment="LANG=a\"b\\c%%d$e"` + "\n" +
		"TimeoutStartSec=4200\n"
	if service != wantService {
		t.Errorf("the service is\n%s\nwant\n%s", service, wantService)
	}
	wantTimer := "# Mochiii's job morning-tests, written by `mochiii jobs add`; `mochiii jobs remove morning-tests` removes it.\n" +
		"[Unit]\nDescription=Mochiii job morning-tests, weekdays at 09:00\n\n" +
		"[Timer]\nOnCalendar=Mon..Fri *-*-* 09:00:00\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n"
	if timer != wantTimer {
		t.Errorf("the timer is\n%s\nwant\n%s", timer, wantTimer)
	}
}

// ESCAPING: % is a specifier and $ a variable on an Exec line, so both are
// doubled there; \ and " are escaped inside the quotes; a newline, which
// would start a directive of its own, is refused.
//
// Neuter check: drop the "$$" replacement from systemdWord.
func TestASystemdWordIsEscapedAndANewlineRefused(t *testing.T) {
	for in, want := range map[string]string{
		`/opt/a b/mochiii`: `"/opt/a b/mochiii"`,
		`/x/100%/m`:        `"/x/100%%/m"`,
		`/x/$HOME/m`:       `"/x/$$HOME/m"`,
		`/x/"q"\m`:         `"/x/\"q\"\\m"`,
	} {
		if got, err := systemdWord(in, true); err != nil || got != want {
			t.Errorf("%s: %s (%v), want %s", in, got, err, want)
		}
	}
	if got, _ := systemdWord("PATH=$PATH", false); got != `"PATH=$PATH"` {
		t.Errorf("Environment= does not expand $, so it is kept: %s", got)
	}
	for _, bad := range []string{"/x\nExecStartPost=/evil", "/x\rm", "/x\x00m", "/x\tm"} {
		if got, err := systemdWord(bad, true); err == nil {
			t.Errorf("%q was written as %s", bad, got)
		}
	}
	j := aJob("nightly", "/srv/proj")
	j.Program = "/opt/m\nExecStartPre=/bin/evil"
	if _, _, err := systemdUnits(j, mustSchedule(t, "hourly")); err == nil {
		t.Error("a program path with a newline made a unit")
	}
}

// ON LINUX THE JOB'S UNITS ARE LINKED FROM ITS OWN FOLDER, THEN THE TIMER IS
// ENABLED; remove undoes it in the order that never leaves a timer pointing
// at nothing; a failed enable takes the link away again.
func TestTheSystemdTimerRunsTheseCommands(t *testing.T) {
	skipJobFilesOnWindows(t)
	dir := realTempDir(t)
	j := aJob("nightly", "/srv/proj")
	f := &fakeCommands{}
	timer := systemdTimer{run: f.run}
	if err := timer.install(j, mustSchedule(t, "daily 02:00"), dir); err != nil {
		t.Fatal(err)
	}
	service, timerFile := filepath.Join(dir, "mochiii-job-nightly.service"), filepath.Join(dir, "mochiii-job-nightly.timer")
	want := []string{
		"systemctl --user link " + service + " " + timerFile,
		"systemctl --user enable --now mochiii-job-nightly.timer",
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("install ran\n%s\nwant\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
	for _, p := range []string{service, timerFile} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", p, err)
		}
	}

	f.calls = nil
	if err := timer.remove("nightly"); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"systemctl --user stop mochiii-job-nightly.timer mochiii-job-nightly.service",
		"systemctl --user clean --what=state mochiii-job-nightly.timer",
		"systemctl --user reset-failed mochiii-job-nightly.timer mochiii-job-nightly.service",
		"systemctl --user disable mochiii-job-nightly.timer mochiii-job-nightly.service",
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("remove ran\n%s\nwant\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}

	// Removing what is not there is not an error; a real failure is.
	absent := &fakeCommands{fail: map[string]string{"systemctl --user disable": "Failed to disable unit: Unit file mochiii-job-nightly.timer does not exist."}}
	if err := (systemdTimer{run: absent.run}).remove("nightly"); err != nil {
		t.Errorf("removing an absent timer: %v", err)
	}
	broken := &fakeCommands{fail: map[string]string{"systemctl --user disable": "Failed to connect to bus: No medium found"}}
	if err := (systemdTimer{run: broken.run}).remove("nightly"); err == nil {
		t.Error("a disable that failed was reported as done")
	}

	refused := &fakeCommands{fail: map[string]string{"systemctl --user enable": "Failed to enable unit: Access denied"}}
	if err := (systemdTimer{run: refused.run}).install(j, mustSchedule(t, "daily 02:00"), realTempDir(t)); err == nil ||
		!strings.Contains(err.Error(), "Access denied") {
		t.Errorf("a refused enable: %v", err)
	}
	if !strings.Contains(strings.Join(refused.calls, "\n"), "systemctl --user disable mochiii-job-nightly.timer") {
		t.Errorf("a refused enable left its link: %v", refused.calls)
	}
}

// WITH NO SYSTEMD USER MANAGER (WSL1, a container) a job is refused, saying why.
func TestNoSystemdUserManagerRefusesCleanly(t *testing.T) {
	f := &fakeCommands{fail: map[string]string{"systemctl --user show": "Failed to connect to bus: No medium found"}}
	err := systemdTimer{run: f.run}.available()
	if err == nil || !strings.Contains(err.Error(), "No medium found") || !strings.Contains(err.Error(), "user manager") {
		t.Errorf("available: %v", err)
	}
	if err := (systemdTimer{run: (&fakeCommands{}).run}).available(); err != nil {
		t.Errorf("a manager that answers: %v", err)
	}
}

// A JOB'S LAUNCHD AGENT, EXACTLY, with every string escaped for XML.
func TestTheLaunchdAgentIsExactlyThis(t *testing.T) {
	j := aJob("morning-tests", "/srv/proj")
	j.Program = "/Applications/A & B/mochiii"
	j.Env = []string{"HOME=/Users/u", "PATH=/usr/bin:/bin", "TZ=<local>"}
	plist, err := launchdPlist(j, mustSchedule(t, "weekly mon 09:30"))
	if err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Mochiii's job morning-tests, written by mochiii jobs add; mochiii jobs remove morning-tests removes it. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>mochiii.job.morning-tests</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Applications/A &amp; B/mochiii</string>
		<string>jobs</string>
		<string>run</string>
		<string>morning-tests</string>
		<string>--timer</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HOME</key>
		<string>/Users/u</string>
		<key>PATH</key>
		<string>/usr/bin:/bin</string>
		<key>TZ</key>
		<string>&lt;local&gt;</string>
	</dict>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Weekday</key>
		<integer>1</integer>
		<key>Hour</key>
		<integer>9</integer>
		<key>Minute</key>
		<integer>30</integer>
	</dict>
</dict>
</plist>
`
	if plist != want {
		t.Errorf("the agent is\n%s\nwant\n%s", plist, want)
	}
	several, _ := launchdPlist(j, mustSchedule(t, "every 12h"))
	if !strings.Contains(several, "\t<key>StartCalendarInterval</key>\n\t<array>\n\t\t<dict>\n\t\t\t<key>Hour</key>\n\t\t\t<integer>0</integer>") ||
		strings.Count(several, "<key>Hour</key>") != 2 {
		t.Errorf("every 12h:\n%s", several)
	}
	j.Program = "/x\n</string><string>/bin/evil"
	if _, err := launchdPlist(j, mustSchedule(t, "hourly")); err == nil {
		t.Error("a program path with a newline made an agent")
	}
}

// ON MACOS THE AGENT IS WRITTEN, THEN BOOTSTRAPPED INTO THE LOGIN SESSION;
// remove boots it out and deletes it; a refused bootstrap leaves no file.
func TestTheLaunchdTimerRunsTheseCommands(t *testing.T) {
	skipJobFilesOnWindows(t)
	agents := filepath.Join(realTempDir(t), "LaunchAgents")
	f := &fakeCommands{}
	timer := launchdTimer{run: f.run, agents: agents, uid: 501}
	j := aJob("nightly", "/srv/proj")
	if err := timer.install(j, mustSchedule(t, "daily 02:00"), ""); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(agents, "mochiii.job.nightly.plist")
	if got := strings.Join(f.calls, "\n"); got != "/bin/launchctl bootstrap gui/501 "+plist {
		t.Errorf("install ran %s", got)
	}
	if _, err := os.Stat(plist); err != nil {
		t.Errorf("no agent file: %v", err)
	}
	if err := timer.install(j, mustSchedule(t, "daily 02:00"), ""); err == nil {
		t.Error("a second install over the agent file was not refused")
	}

	f.calls = nil
	if err := timer.remove("nightly"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, "\n"); got != "/bin/launchctl bootout gui/501/mochiii.job.nightly" {
		t.Errorf("remove ran %s", got)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Errorf("the agent file is still there: %v", err)
	}
	absent := &fakeCommands{fail: map[string]string{"/bin/launchctl bootout": "Boot-out failed: 3: No such process"}}
	if err := (launchdTimer{run: absent.run, agents: agents, uid: 501}).remove("nightly"); err != nil {
		t.Errorf("removing an absent agent: %v", err)
	}

	refused := &fakeCommands{fail: map[string]string{"/bin/launchctl bootstrap": "Bootstrap failed: 5: Input/output error"}}
	if err := (launchdTimer{run: refused.run, agents: agents, uid: 501}).install(j, mustSchedule(t, "daily 02:00"), ""); err == nil {
		t.Error("a refused bootstrap was reported as done")
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Errorf("a refused bootstrap left its file: %v", err)
	}
}

// WITH NO HOME THERE IS NO AGENTS FOLDER, and nothing is written relative to
// wherever the command was typed.
func TestNoHomeNoLaunchdAgent(t *testing.T) {
	f := &fakeCommands{}
	timer := launchdTimer{run: f.run, agents: filepath.Join("", "Library", "LaunchAgents"), uid: 501}
	if err := timer.available(); !errors.Is(err, errNoAgentsFolder) {
		t.Errorf("available: %v", err)
	}
	if err := timer.install(aJob("nightly", "/srv/proj"), mustSchedule(t, "daily 02:00"), ""); !errors.Is(err, errNoAgentsFolder) {
		t.Errorf("install: %v", err)
	}
	if len(f.calls) > 0 {
		t.Errorf("launchctl was run: %v", f.calls)
	}
}

// A RUN THAT HANGS IS STOPPED BY THE SYSTEM: twice the run's limit (a wait on
// another job of the project, then the run) and ten minutes.
func TestTheTimerStopsARunThatHangs(t *testing.T) {
	j := aJob("nightly", "/srv/proj")
	j.TimeoutSec = int64((45 * time.Minute).Seconds())
	if got := jobStartTimeout(j); got != 100*time.Minute {
		t.Errorf("the start timeout is %s", got)
	}
}

// skipJobFilesOnWindows skips a test of the files the systemd and launchd
// timers write, which checks their Unix modes: Windows reports none.
func skipJobFilesOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the systemd and launchd timers' files have Unix modes, which Windows does not report")
	}
}
