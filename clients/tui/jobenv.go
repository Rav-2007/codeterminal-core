package tui

import (
	"slices"
	"strings"
)

// jobEnvKeysWindows are the variables a job keeps on Windows, for the same
// reasons as jobEnvKeys: where the home, the state and the settings are
// (USERPROFILE, LOCALAPPDATA, APPDATA, and HOME, which Git for Windows reads), where Windows itself is (SystemRoot,
// windir: programs and DLLs that look for it fail without it), what to run
// programs from (Path, PATHEXT, ComSpec), the temporary folder, who and where
// this is, the time zone and the proxies. Never MOCHIII_* and never a key.
var jobEnvKeysWindows = []string{"PATH", "PATHEXT", "SystemRoot", "SystemDrive", "windir", "ComSpec",
	"USERPROFILE", "HOME", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP",
	"ProgramData", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432",
	"CommonProgramFiles", "CommonProgramFiles(x86)", "CommonProgramW6432",
	"USERNAME", "USERDOMAIN", "COMPUTERNAME", "TZ", "LANG",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY"}

// jobEnvKeyOn reports whether a variable is one a job keeps on goos. Windows'
// names are the same whatever their case ("Path" is PATH), so they are
// compared that way there; elsewhere a name is exact.
func jobEnvKeyOn(goos, k string) bool {
	if goos == "windows" {
		return slices.ContainsFunc(jobEnvKeysWindows, func(w string) bool { return strings.EqualFold(w, k) })
	}
	return slices.Contains(jobEnvKeys, k) || (strings.HasPrefix(k, "LC_") && len(k) > 3)
}
