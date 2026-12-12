package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A REAL LAUNCHD AGENT (docs/SCHEDULER.md). The other timer tests check the
// plist's text and the commands' arguments against a fake; this one hands
// that plist to launchd itself: bootstrapped into the login session, started,
// run with the job's environment, booted out, and gone.
//
// It loads an agent into the session it runs in, so it runs only on CI's
// macOS runner (GITHUB_ACTIONS=true), whose session is thrown away. The
// workflow runs it again with -v, so a skip there reads as a skip.
func TestARealLaunchdAgentStartsTheJobsCommand(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("NOT RUN: it loads a launchd agent into this login session; it runs on CI's macOS runner")
	}
	dir := realTempDir(t)
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// The program the agent starts: a stand-in for mochiii that writes down
	// what it was started with, and where its home is.
	program := filepath.Join(dir, "mochiii")
	script := "#!/bin/sh\nprintf '%s|%s\\n' \"$HOME\" \"$*\" > \"$HOME/ran.tmp\" && mv \"$HOME/ran.tmp\" \"$HOME/ran\"\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	timer := launchdTimer{run: runCommand, agents: filepath.Join(dir, "LaunchAgents"), uid: os.Getuid()}
	if err := timer.available(); err != nil {
		t.Skipf("NOT RUN: no login session for launchd here, so the macOS timer is proven by its text only: %v", err)
	}
	name := fmt.Sprintf("ci-%d", os.Getpid())
	j := aJob(name, dir)
	j.Program = program
	j.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	t.Cleanup(func() { _ = timer.remove(name) })
	if err := timer.install(j, mustSchedule(t, "daily 03:00"), ""); err != nil {
		t.Fatal(err)
	}
	if ok, _ := timer.installed(name); !ok {
		t.Fatal("launchd does not have the agent it was given")
	}
	if out, err := runCommand(launchctl, "kickstart", timer.domain()+"/"+launchdLabel(name)); err != nil {
		t.Fatalf("launchctl kickstart: %s", commandProblem(out, err))
	}
	var ran []byte
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline) && len(ran) == 0; {
		time.Sleep(200 * time.Millisecond)
		ran, _ = os.ReadFile(filepath.Join(home, "ran"))
	}
	if want := home + "|jobs run " + name + " --timer\n"; string(ran) != want {
		t.Errorf("the agent ran as %q, want %q", ran, want)
	}
	if err := timer.remove(name); err != nil {
		t.Fatal(err)
	}
	if ok, _ := timer.installed(name); ok {
		t.Error("the agent is still loaded after remove")
	}
	if _, err := os.Lstat(timer.plistPath(name)); !os.IsNotExist(err) {
		t.Errorf("the agent's file is still there: %v", err)
	}
	t.Logf("launchd loaded, started, ran and unloaded %s", launchdLabel(name))
}
