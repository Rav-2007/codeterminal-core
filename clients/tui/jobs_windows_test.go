//go:build windows

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// THE JOB STORE ON WINDOWS: its privacy is the file's owner and its access
// control, and its locks are LockFileEx (jobslock_windows.go).

// othersWhoMayWrite are the ways a file is written by others on Windows: an
// allow entry for the machine's Users, or for Everyone.
var othersWhoMayWrite = []string{"Users", "Everyone"}

// letOthersWrite adds an entry to path's access control that lets who write
// it, keeping the entries it had.
func letOthersWrite(t *testing.T, path, who string) {
	t.Helper()
	kind := windows.WELL_KNOWN_SID_TYPE(windows.WinBuiltinUsersSid)
	if who == "Everyone" {
		kind = windows.WinWorldSid
	}
	sid, err := windows.CreateWellKnownSid(kind)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	old, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_WRITE_DATA,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

// WHAT MOCHIII MAKES IN ITS STATE FOLDER IS PRIVATE AS IT IS, and a file
// others may write is named with who they are.
//
// Neuter check: make writableByOthers return "".
func TestAWindowsJobFileOthersMayWriteSaysWho(t *testing.T) {
	jobsTestHome(t)
	dir, err := saveJob(aJob("nightly", "/srv/proj"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "job.json")
	fi, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !ownedByMe(file, fi) {
		t.Error("a file this test wrote is not its own")
	}
	if who := writableByOthers(file, fi); who != "" {
		t.Errorf("a new job file may be written by %s", who)
	}
	letOthersWrite(t, file, "Everyone")
	if who := writableByOthers(file, fi); who == "" || !strings.Contains(who, "Everyone") {
		t.Errorf("a file Everyone may write: %q", who)
	}
}

// A LOCK IS HELD UNTIL IT IS LET GO: a second take fails at once, a look sees
// it held, and after release it is free and can be taken again.
//
// Neuter check: drop LOCKFILE_EXCLUSIVE_LOCK from takeJobLock.
func TestAWindowsJobLockIsHeldUntilReleased(t *testing.T) {
	path := filepath.Join(realTempDir(t), "lock")
	if jobLockHeld(path) {
		t.Error("a lock file that is not there is held")
	}
	l, ok, err := takeJobLock(path)
	if err != nil || !ok {
		t.Fatalf("the first take: %v %v", ok, err)
	}
	if _, ok, err := takeJobLock(path); err != nil || ok {
		t.Errorf("a second take while held: ok %v, %v", ok, err)
	}
	if !jobLockHeld(path) {
		t.Error("a held lock looks free")
	}
	l.release()
	if jobLockHeld(path) {
		t.Error("a released lock looks held")
	}
	again, ok, err := takeJobLock(path)
	if err != nil || !ok {
		t.Fatalf("the take after release: %v %v", ok, err)
	}
	again.release()
}

// A LOCK FILE THAT IS A LINK IS NOT USED: the lock is opened without following
// a reparse point, as O_NOFOLLOW does on Unix.
//
// Neuter check: drop FILE_ATTRIBUTE_REPARSE_POINT from openLockFile's check.
func TestAWindowsJobLockThatIsALinkIsRefused(t *testing.T) {
	dir := realTempDir(t)
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "lock")
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("NOT RUN: this Windows user may not make a symlink: %v", err)
	}
	if l, ok, err := takeJobLock(path); err == nil || ok {
		l.release()
		t.Errorf("a lock that is a link was taken: ok %v, %v", ok, err)
	}
}
