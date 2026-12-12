//go:build unix

package tui

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// THE LOCKS A JOB'S RUN HOLDS (jobsrun.go): flock(2) on a file in the job's
// folder, so a second run of the same job sees the first, and one per
// project, so two jobs on one project run one after the other. The kernel
// drops a lock when its process dies, however it dies: a run killed with
// SIGKILL leaves its record saying "running" and its lock free, which is how
// readRun tells that it was interrupted.

// jobLock is a held lock.
type jobLock struct{ f *os.File }

// takeJobLock takes the exclusive lock on path, creating the file (0600) if
// needed, or returns ok false at once when another process holds it. It never
// waits: a run that waits looks again (jobsrun.go), so its wait has an end.
func takeJobLock(path string) (l *jobLock, ok bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, false, err
	}
	for {
		if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &jobLock{f: f}, true, nil
}

// release lets the lock go.
func (l *jobLock) release() {
	if l == nil {
		return
	}
	_ = unix.Flock(int(l.f.Fd()), unix.LOCK_UN)
	_ = l.f.Close()
}

// jobLockHeld reports whether some process holds the lock on path right now.
// It looks with a shared lock, held for no longer than the look. A missing
// file is a lock nobody holds.
func jobLockHeld(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // read-only
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		return errors.Is(err, unix.EWOULDBLOCK)
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return false
}

// ownedByMe reports whether the file belongs to the user running this.
func ownedByMe(_ string, fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Getuid())
}

// writableByOthers is the file's mode when its group or others may write it,
// or "" when only its owner may.
func writableByOthers(_ string, fi os.FileInfo) string {
	if p := fi.Mode().Perm(); p&0o022 != 0 {
		return p.String()
	}
	return ""
}
