//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"

	"mochiii/protocol"
)

// startupLockWait is the longest a starting daemon waits for another one to
// finish probing and binding its address. That takes a stale-socket probe
// (staleSocketProbeTimeout) and a bind, so this is generous.
const startupLockWait = 10 * time.Second

// startupLockPath is the file a starting daemon locks while it probes and binds
// addr: daemon-<tag>.start beside daemon-<tag>.sock, in the per-user 0700
// runtime directory.
func startupLockPath(addr protocol.Address) string {
	return strings.TrimSuffix(addr.Address, ".sock") + ".start"
}

// acquireStartupLock makes the stale-socket probe and the bind one step among
// daemons starting for the same address (2026-12-09).
//
// reclaimStaleSocket decides a socket file is stale, then removes whatever is
// at the path: two steps, not one. Two daemons starting together could
// interleave so that one removed the OTHER's new socket, judged stale from the
// file it had probed a moment before. Seen on CI (#165, race 2/2): the daemon
// that had bound found its socket gone at the chmod and exited 1, the code for
// a broken daemon. Without that chmod it would have run on with a socket nobody
// could reach, and at its shutdown removed the other daemon's. With this lock
// held across reclaimStaleSocket and Listen, one daemon at a time probes and
// binds; the next probes a socket that answers and leaves as a loser does.
//
// flock is held on the open file, so the kernel drops it when the daemon exits,
// however it exits: a killed daemon does not wedge the next start. The file is
// never removed; removing a lock file is a race of its own.
//
// Bounded: past startupLockWait it returns an error, and the caller starts
// without the lock, as every daemon did before it, rather than wait on a
// process that will not let go.
func acquireStartupLock(addr protocol.Address) (release func(), err error) {
	if addr.Transport != "" && addr.Transport != protocol.TransportUnix {
		return func() {}, nil // TCP: no socket file to remove, nothing to order
	}
	f, err := os.OpenFile(startupLockPath(addr), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the startup lock: %w", err)
	}
	deadline := time.Now().Add(startupLockWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("taking the startup lock: %w", err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("another daemon held the startup lock for %s", startupLockWait)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
