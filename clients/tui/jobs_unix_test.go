//go:build !windows

package tui

import (
	"os"
	"testing"
)

// othersWhoMayWrite are the ways a file is written by others: its group, and
// everyone.
var othersWhoMayWrite = []string{"its group", "everyone"}

// letOthersWrite gives who write access to path.
func letOthersWrite(t *testing.T, path, who string) {
	t.Helper()
	mode := os.FileMode(0o620)
	if who == "everyone" {
		mode = 0o602
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
