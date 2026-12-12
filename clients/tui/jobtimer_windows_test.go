//go:build windows

package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A REAL TASK SCHEDULER TASK (docs/SCHEDULER.md). The other timer tests check
// the task file's text and the commands' arguments against a fake; this one
// hands the file to Task Scheduler itself: registered, started, run through
// the hidden console with the job's arguments as this user, deleted, and gone.
//
// It registers a task for the user it runs as, so it runs only on CI's
// Windows runner (GITHUB_ACTIONS=true), which is thrown away.
func TestARealTaskStartsTheJobsCommand(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("NOT RUN: it registers a Task Scheduler task for this user; it runs on CI's Windows runner")
	}
	timer := systemJobTimer(runCommand).(schtasksTimer)
	if err := timer.available(); err != nil {
		t.Skipf("NOT RUN: Task Scheduler does not answer here, so the Windows timer is proven by its text only: %v", err)
	}
	dir := realTempDir(t)
	// The program the task starts: a stand-in for mochiii that writes down
	// what it was started with, as whom, and whether it has a console window.
	src := filepath.Join(dir, "standin.go")
	if err := os.WriteFile(src, []byte(standinSource), 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "mochiii.exe")
	build := exec.Command("go", "build", "-o", program, src)
	build.Dir, build.Env = dir, append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the stand-in: %v\n%s", err, out)
	}
	name := fmt.Sprintf("ci-%d", os.Getpid())
	j := aJob(name, dir)
	j.Program = program
	t.Cleanup(func() { _ = timer.remove(name) })
	if err := timer.install(j, mustSchedule(t, "daily 03:00"), dir); err != nil {
		t.Fatal(err)
	}
	if ok, _ := timer.installed(name); !ok {
		t.Fatal("Task Scheduler does not have the task it was given")
	}
	if out, err := runCommand(timer.schtasks(), "/Query", "/TN", taskName(name), "/XML"); err == nil {
		t.Logf("the task as Task Scheduler keeps it:\n%s", out)
	}
	if out, err := runCommand(timer.schtasks(), "/Run", "/TN", taskName(name)); err != nil {
		t.Fatalf("schtasks /Run: %s", commandProblem(out, err))
	}
	var ran []byte
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline) && len(ran) == 0; {
		time.Sleep(250 * time.Millisecond)
		ran, _ = os.ReadFile(filepath.Join(dir, "ran"))
	}
	if len(ran) == 0 {
		out, _ := runCommand(timer.schtasks(), "/Query", "/TN", taskName(name), "/V", "/FO", "LIST")
		t.Fatalf("the task did not run the program in 60 s; Task Scheduler says:\n%s", out)
	}
	got := strings.Split(strings.TrimSpace(string(ran)), "|")
	t.Logf("the stand-in wrote %q", ran)
	if len(got) != 3 || got[0] != "jobs run "+name+" --timer" {
		t.Errorf("the task ran as %q, want the arguments %q", ran, "jobs run "+name+" --timer")
	}
	if len(got) == 3 && got[2] != "no window" {
		t.Errorf("the run had a console window it could show: %q", got[2])
	}
	if err := timer.remove(name); err != nil {
		t.Fatal(err)
	}
	if ok, _ := timer.installed(name); ok {
		t.Error("the task is still there after remove")
	}
	t.Logf("Task Scheduler registered, started, ran and deleted %s", taskName(name))
}

// standinSource is the stand-in's program: its arguments, the user it runs
// as, and whether its console has a window that can be shown, written beside
// it (to a temporary name, then renamed, so the test never reads half). Its
// lines are indented, so nothing reading this file for Go's own top-level
// declarations takes the stand-in's main for one of this package's.
const standinSource = `	package main

	import (
		"os"
		"os/user"
		"path/filepath"
		"strings"
		"syscall"
	)

	func main() {
		exe, _ := os.Executable()
		dir := filepath.Dir(exe)
		who := "?"
		if u, err := user.Current(); err == nil {
			who = u.Username
		}
		window := "no window"
		kernel := syscall.NewLazyDLL("kernel32.dll")
		userdll := syscall.NewLazyDLL("user32.dll")
		if hwnd, _, _ := kernel.NewProc("GetConsoleWindow").Call(); hwnd != 0 {
			if visible, _, _ := userdll.NewProc("IsWindowVisible").Call(hwnd); visible != 0 {
				window = "a visible window"
			}
		}
		line := strings.Join(os.Args[1:], " ") + "|" + who + "|" + window + "\n"
		tmp := filepath.Join(dir, "ran.tmp")
		if os.WriteFile(tmp, []byte(line), 0o600) == nil {
			_ = os.Rename(tmp, filepath.Join(dir, "ran"))
		}
	}
`
