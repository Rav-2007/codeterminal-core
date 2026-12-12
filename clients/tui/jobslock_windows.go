//go:build windows

package tui

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// THE LOCKS A JOB'S RUN HOLDS, ON WINDOWS (jobslock_unix.go has the reasons):
// LockFileEx on the first byte of the lock file, in place of flock(2). Windows
// drops it when the handle closes, and closes every handle of a process that
// ends, however it ends: TerminateProcess, which is how Task Scheduler stops a
// run that went past its limit, leaves the lock free and the record saying
// "running", which is how readRun tells that it was interrupted.
//
// The file is opened without following a reparse point, as O_NOFOLLOW does on
// Unix: a junction or a symlink there is refused, not used.

// jobLock is a held lock.
type jobLock struct{ h windows.Handle }

// openLockFile opens path for its lock, creating it when create is set, and
// refuses a reparse point.
func openLockFile(path string, create bool) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	access, disposition := uint32(windows.GENERIC_READ), uint32(windows.OPEN_EXISTING)
	if create {
		access, disposition = windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_ALWAYS
	}
	h, err := windows.CreateFile(p, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, disposition,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return windows.InvalidHandle, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, &os.PathError{Op: "open", Path: path,
			Err: errors.New("it is a link or a folder, which Mochiii does not follow here")}
	}
	return h, nil
}

// lockByte locks or tests the file's first byte without waiting.
func lockByte(h windows.Handle, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	var ol windows.Overlapped
	return windows.LockFileEx(h, flags, 0, 1, 0, &ol)
}

func unlockByte(h windows.Handle) {
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(h, 0, 1, 0, &ol)
}

// takeJobLock takes the exclusive lock on path, creating the file if needed,
// or returns ok false at once when another process holds it. It never waits.
func takeJobLock(path string) (l *jobLock, ok bool, err error) {
	h, err := openLockFile(path, true)
	if err != nil {
		return nil, false, err
	}
	if err := lockByte(h, true); err != nil {
		_ = windows.CloseHandle(h)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &jobLock{h: h}, true, nil
}

// release lets the lock go.
func (l *jobLock) release() {
	if l == nil {
		return
	}
	unlockByte(l.h)
	_ = windows.CloseHandle(l.h)
}

// jobLockHeld reports whether some process holds the lock on path right now.
// It looks with a shared lock, held for no longer than the look. A missing
// file is a lock nobody holds.
func jobLockHeld(path string) bool {
	h, err := openLockFile(path, false)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }() // read-only
	if err := lockByte(h, false); err != nil {
		return errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING)
	}
	unlockByte(h)
	return false
}

// ownedByMe reports whether path's owner is the owner this process stamps on
// what it creates: its token's OWNER, not its USER. On an elevated token the
// two differ (Administrators owns what it makes), and protocol's
// socketdir_windows.go found that comparing the user refused every
// administrator's own folder.
func ownedByMe(path string, _ os.FileInfo) bool {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return false
	}
	me, err := tokenOwnerSID()
	return err == nil && owner.String() == me
}

// tokenOwner is Win32's TOKEN_OWNER: one pointer to a SID.
type tokenOwner struct{ Owner *windows.SID }

// tokenOwnerSID is the SID this process's token puts as owner on what it
// creates.
func tokenOwnerSID() (string, error) {
	token := windows.GetCurrentProcessToken()
	n := uint32(64)
	for {
		b := make([]byte, n)
		err := windows.GetTokenInformation(token, windows.TokenOwner, &b[0], uint32(len(b)), &n)
		if err == nil {
			s := (*tokenOwner)(unsafe.Pointer(&b[0])).Owner.String()
			runtime.KeepAlive(b)
			return s, nil
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || n <= uint32(len(b)) {
			return "", err
		}
	}
}

// fileDeleteChild is FILE_DELETE_CHILD, which x/sys/windows does not name:
// the right to delete what a folder holds.
const fileDeleteChild = 0x40

// writeRights are the rights that change a file or a folder: its data, what
// a folder holds, its deletion, and who may do any of it.
const writeRights = windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | fileDeleteChild |
	windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.GENERIC_WRITE | windows.GENERIC_ALL

// writableByOthers says who besides this user may change path, in words, or
// "" when nobody may: Windows' answer to a mode's group and world write bits.
// It reads the DACL, Windows' access control, since a mode on Windows is only
// the read-only attribute.
//
// Trusted, as root is on Unix: this user, the owner this process stamps,
// SYSTEM and Administrators, who can take any file whatever its DACL says.
// Anyone else an allow entry gives a write right to is someone else. A NULL
// DACL lets everyone in. The usual folder, under %LOCALAPPDATA%, inherits
// exactly SYSTEM, Administrators and the user.
func writableByOthers(path string, _ os.FileInfo) string {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "its access control could not be read: " + err.Error()
	}
	dacl, _, err := sd.DACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return "its access control could not be read: " + err.Error()
	}
	if dacl == nil {
		return "it has no access control, so everyone may"
	}
	trusted := map[string]bool{"S-1-5-18": true, "S-1-5-32-544": true}
	if owner, _, err := sd.Owner(); err == nil && owner != nil {
		trusted[owner.String()] = true
	}
	if me, err := tokenOwnerSID(); err == nil {
		trusted[me] = true
	}
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		trusted[u.User.Sid.String()] = true
	}
	var others []string
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil {
			return "its access control could not be read"
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 ||
			ace.Mask&writeRights == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if s := sid.String(); !trusted[s] {
			others = append(others, accountName(sid, s))
		}
	}
	runtime.KeepAlive(sd)
	return strings.Join(others, ", ")
}

// accountName is a SID as DOMAIN\name when Windows knows it, else the SID.
func accountName(sid *windows.SID, s string) string {
	account, domain, _, err := sid.LookupAccount("")
	switch {
	case err != nil || account == "":
		return s
	case domain == "":
		return account
	}
	return domain + `\` + account
}
