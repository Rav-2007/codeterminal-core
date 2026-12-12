//go:build !linux

package mcp

import "os/exec"

// Only Linux can tie a child's life to its parent's (keptstart_linux.go).
// Elsewhere a kept server is stopped by the daemon's own teardown, by the idle
// stop, or at worst lives on after a crashed daemon until reboot, as a server
// started for one turn can today.
func dieWithParent(*exec.Cmd) {}

func startCmd(cmd *exec.Cmd, _ bool) error { return cmd.Start() }
