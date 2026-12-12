//go:build linux

package mcp

import (
	"os/exec"
	"runtime"
	"sync"
	"syscall"
)

// A SERVER KEPT RUNNING BETWEEN TURNS DIES WITH THE DAEMON, even when the daemon
// is killed with SIGKILL and runs no teardown at all (docs/MCP_KEEP_RUNNING_DESIGN.md,
// row K3). The kernel does it: Pdeathsig sends the server SIGKILL when its
// parent goes.
//
// "Parent" is a THREAD, not the process. The kernel sends the signal when the
// thread that forked the child exits, and Go may end a thread while the process
// lives on (a goroutine that exits while locked to its thread takes the thread
// with it). A server started from such a thread would be killed at a random
// moment mid-chat. So every server that asks for this is started from one
// thread that is locked for good and never exits: its parent thread then ends
// only when the whole daemon does.

func dieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

var keptLauncher struct {
	once sync.Once
	jobs chan func()
}

// startCmd starts cmd, from the locked launcher thread when kept.
func startCmd(cmd *exec.Cmd, kept bool) error {
	if !kept {
		return cmd.Start()
	}
	keptLauncher.once.Do(func() {
		keptLauncher.jobs = make(chan func())
		go func() {
			runtime.LockOSThread() // never unlocked: this thread must outlive every server it starts
			for job := range keptLauncher.jobs {
				job()
			}
		}()
	})
	done := make(chan error, 1)
	keptLauncher.jobs <- func() { done <- cmd.Start() }
	return <-done
}
