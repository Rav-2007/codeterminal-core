//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mochiii/protocol"
)

// A STARTING DAEMON WAITS FOR THE STARTUP LOCK BEFORE IT PROBES OR BINDS
// (startlock_unix.go, 2026-12-09). The lock is what keeps one daemon from
// removing a socket another has just bound: CI on #165 caught the daemon that
// won a startup race exiting 1, because a loser removed its socket between its
// bind and its chmod.
//
// Held here, the daemon must not bind and must not leave; released, it binds.
//
// Neuter check: drop acquireStartupLock from main, and the socket appears while
// the lock is held.
func TestStartupLock_ADaemonWaitsForItBeforeItBinds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the daemon binary")
	}
	bin := buildDaemonBinary(t)
	runtimeDir := shortRuntimeDir(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n")
	if _, err := protocol.SocketDir(); err != nil {
		t.Fatal(err)
	}
	sock := addressOf(t, repo)
	release, err := acquireStartupLock(protocol.Address{Transport: protocol.TransportUnix, Address: sock})
	if err != nil {
		t.Fatal(err)
	}
	held := true
	defer func() {
		if held {
			release()
		}
	}()

	gate := make(chan struct{})
	r := startRacer(bin, runtimeDir, repo, gate)
	running := true
	defer func() {
		if running {
			r.shutdown()
		}
	}()
	close(gate)

	// Fails the test if the daemon left; its exit code is then already read.
	stillRunning := func(when string) {
		select {
		case code := <-r.exited:
			running = false
			t.Fatalf("the daemon exited %d %s:\n%s", code, when, r.log.String())
		default:
		}
	}

	// Held: long past the time a daemon takes to bind once nothing stops it.
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if _, err := os.Stat(sock); err == nil {
			t.Fatalf("the daemon bound %s while the startup lock was held", sock)
		}
		stillRunning("while it waited for the startup lock")
		time.Sleep(20 * time.Millisecond)
	}

	release()
	held = false
	released := time.Now()
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Since(released) > startupLockWait {
			t.Fatalf("the daemon did not bind %s within %s of the lock's release:\n%s",
				sock, startupLockWait, r.log.String())
		}
		stillRunning("after the startup lock was released")
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("bound %s after the startup lock was released", time.Since(released).Round(time.Millisecond))
}

// A SOCKET TAKEN BACK AS IT WAS BOUND IS A LOST RACE (protocol.ErrSocketLost):
// the daemon exits 3, as for EADDRINUSE, never 1.
func TestIsAddrInUse_TrueForASocketLostAsItWasBound(t *testing.T) {
	err := fmt.Errorf("listening on x: %w", fmt.Errorf("%w: chmod x: no such file or directory", protocol.ErrSocketLost))
	if !isAddrInUse(err) {
		t.Errorf("isAddrInUse(%v) = false: a daemon whose socket another daemon removed would exit %d, not %d",
			err, exitFailure, exitAlreadyRunning)
	}
}
