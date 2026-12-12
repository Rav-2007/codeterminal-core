//go:build linux

package mcp

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A KEPT SERVER DIES WITH A DAEMON KILLED OUTRIGHT (keptstart_linux.go; threat
// row K3 of docs/MCP_KEEP_RUNNING_DESIGN.md). The "daemon" is this test binary
// run again as TestKeptServerHelperProcess: it starts a server that ignores a
// closed stdin (so only a signal can end it) from a thread that then ends, and
// is then killed with SIGKILL.
//
// The control runs the same without DieWithParent and finds the server still
// running, which is what shows the test can tell the two apart.
//
// Neuter check: drop the Pdeathsig line in dieWithParent -- "kept" finds the
// server alive after the SIGKILL.
//
// The helper starts the server from a thread that then ends, the case the
// launcher thread (keptstart_linux.go) is for. prctl(2) says the signal is
// sent when the creating THREAD ends; on the 7.0 kernel this was written on it
// was not, so starting kept servers with a plain cmd.Start passed here too
// (2026-12-12). On a kernel that behaves as documented, that neuter fails
// "kept" with "died while its daemon was still running".
func TestAKeptServerDiesWithAKilledDaemon(t *testing.T) {
	server := buildBadServer(t)
	run := func(t *testing.T, die bool) (*exec.Cmd, int) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestKeptServerHelperProcess$", "-test.count=1")
		cmd.Env = append(os.Environ(), "MCP_KEPT_HELPER=1", "MCP_KEPT_SERVER="+server, "BADSERVER_IGNORE_EOF=1",
			"MCP_KEPT_DIE="+strconv.FormatBool(die))
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := 0
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			line := lines.Text()
			if n, ok := strings.CutPrefix(line, "PID "); ok {
				pid, _ = strconv.Atoi(n)
			}
			if strings.HasPrefix(line, "ERR ") {
				t.Fatalf("the helper could not start the server: %s", line)
			}
			if line == "CHURNED" {
				break
			}
		}
		if pid == 0 {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal("the helper never said which process the server is")
		}
		go func() { _, _ = bufioDrain(out) }()
		return cmd, pid
	}

	t.Run("kept", func(t *testing.T) {
		helper, pid := run(t, true)
		if !processAlive(pid) {
			_ = helper.Process.Kill()
			_ = helper.Wait()
			t.Fatal("the kept server died while its daemon was still running (a thread of the daemon ending killed it)")
		}
		_ = helper.Process.Signal(syscall.SIGKILL)
		_ = helper.Wait()
		deadline := time.Now().Add(5 * time.Second)
		for processAlive(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if processAlive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Error("the kept server outlived its daemon's SIGKILL")
		}
	})
	t.Run("control: not kept", func(t *testing.T) {
		helper, pid := run(t, false)
		_ = helper.Process.Signal(syscall.SIGKILL)
		_ = helper.Wait()
		time.Sleep(300 * time.Millisecond)
		if !processAlive(pid) {
			t.Error("without DieWithParent the server died too: this test cannot tell the two apart")
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	})
}

// onAThreadThatEnds runs f on a thread Go then ends, and says which thread it
// was. A goroutine that exits locked to its thread ends the thread -- except the
// process's main thread, which Go never ends; so a goroutine that finds itself
// there holds it and tries again from a new goroutine, which must run elsewhere.
func onAThreadThatEnds(f func()) int {
	done := make(chan int)
	go func() {
		runtime.LockOSThread() // never unlocked
		if syscall.Gettid() == syscall.Getpid() {
			done <- onAThreadThatEnds(f)
			return
		}
		f()
		done <- syscall.Gettid()
	}()
	return <-done
}

func bufioDrain(r interface{ Read([]byte) (int, error) }) (int, error) {
	buf := make([]byte, 4096)
	n := 0
	for {
		m, err := r.Read(buf)
		n += m
		if err != nil {
			return n, err
		}
	}
}

// TestKeptServerHelperProcess is the "daemon" of the test above; it does
// nothing in a normal run.
func TestKeptServerHelperProcess(t *testing.T) {
	if os.Getenv("MCP_KEPT_HELPER") == "" {
		t.Skip("run by TestAKeptServerDiesWithAKilledDaemon")
	}
	die, _ := strconv.ParseBool(os.Getenv("MCP_KEPT_DIE"))
	// Connect is called from a goroutine locked to its thread that then exits
	// locked, so Go ends that thread: the worst case for Pdeathsig, whose
	// "parent" is the thread that forked. A kept server must survive it, which
	// is what starting it from the launcher thread is for.
	var (
		c   *StdioClient
		err error
	)
	tid := onAThreadThatEnds(func() {
		c, err = Connect(context.Background(), LaunchConfig{
			Name: "kept", Command: os.Getenv("MCP_KEPT_SERVER"), Args: []string{"scripted"},
			EnvAllow: []string{"BADSERVER_IGNORE_EOF"}, DieWithParent: die,
		})
	})
	if err != nil {
		fmt.Println("ERR", err)
		os.Exit(2)
	}
	fmt.Printf("PID %d\n", c.Pid())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(fmt.Sprintf("/proc/self/task/%d", tid)); os.IsNotExist(statErr) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, statErr := os.Stat(fmt.Sprintf("/proc/self/task/%d", tid)); !os.IsNotExist(statErr) {
		fmt.Println("ERR the thread that called Connect did not end, so this proves nothing")
		os.Exit(2)
	}
	time.Sleep(200 * time.Millisecond) // for a signal its ending sent to land
	fmt.Println("CHURNED")
	time.Sleep(time.Hour)
}
