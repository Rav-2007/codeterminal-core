//go:build !unix && !windows

package tui

import "os"

// Jobs run on Linux, macOS and Windows (jobtimer_other.go says so before
// anything is written), so on other systems a lock is never taken.

type jobLock struct{}

func takeJobLock(string) (*jobLock, bool, error) { return nil, false, errJobsNotHere }

func (*jobLock) release() {}

func jobLockHeld(string) bool { return false }

func ownedByMe(string, os.FileInfo) bool { return true }

func writableByOthers(string, os.FileInfo) string { return "" }
