package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// UNDOING WHAT A COMMAND CHANGED OUTSIDE REVIEW (outsideundo.go).

// gitProject is a real project under git, with a.go committed as v1 and then
// changed by hand to v2: the user's uncommitted work.
func outsideGitProject(t *testing.T) (*Server, string, *proposalSink) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	s, real, sink := posixRunPlace(t, map[string]string{"a.go": "package a // v1\n", "b.go": "package a // b\n"})
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = real
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	oWrite(t, real, "a.go", "package a // v2, not committed\n")
	return s, real, sink
}

func oWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func oRead(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(data)
}

// undoSince is what /undo asks the daemon for: the chat's files since then.
func undoSince(s *Server, real string, since time.Time) *protocol.RewindResult {
	result := &protocol.RewindResult{}
	s.rewindFiles(real, s.scope(context.Background()), since, nil, result)
	return result
}

// The agent runs `git checkout -- a.go` in the real project and the user's
// uncommitted work in a.go is gone. /undo puts it back.
func TestAGitCheckoutInPlaceIsUndone(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	since := time.Now().Add(-time.Second)
	res := runIn(t, s, sink, map[string]any{"command": "git checkout -- a.go"})
	if !strings.Contains(res.Content, "a.go") || !strings.Contains(res.Content, "outside review") {
		t.Fatalf("the change was not named: %q", res.Content)
	}
	if got := oRead(t, real, "a.go"); !strings.Contains(got, "v1") {
		t.Fatalf("git checkout did not run in the real project: %q", got)
	}
	said := sink.outsideUndoSaid()
	if !strings.Contains(said, "/undo or /rewind puts them back") || !strings.Contains(said, "git reflog") {
		t.Errorf("the turn's record does not say /undo puts it back: %q", said)
	}
	r := undoSince(s, real, since)
	if got := oRead(t, real, "a.go"); !strings.Contains(got, "v2, not committed") {
		t.Errorf("/undo did not put back the user's work: %q (result %+v)", got, r)
	}
	if r.Restored != 1 || len(r.Kept) != 0 || r.Stopped != "" {
		t.Errorf("result %+v, want 1 restored", r)
	}
	if got := oRead(t, real, "b.go"); got != "package a // b\n" {
		t.Errorf("an unchanged file was touched: %q", got)
	}
}

// An installer's changes: a file it created is removed, one it deleted comes
// back, one it changed is put back -- and the copy keeps only those three.
func TestAnInstallersChangesAreUndone(t *testing.T) {
	s, real, sink := posixRunPlace(t, map[string]string{"package.json": "{}\n", "old.txt": "old\n", "same.txt": "same\n"})
	bin := t.TempDir()
	script := "#!/bin/sh\necho '{\"dependencies\":{}}' > package.json\necho made > made.txt\nrm old.txt\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	since := time.Now().Add(-time.Second)
	runIn(t, s, sink, map[string]any{"command": "npm install lodash"})
	if pathExists(filepath.Join(real, "old.txt")) || !pathExists(filepath.Join(real, "made.txt")) {
		t.Fatal("the stand-in installer did not run in the real project")
	}

	// What was kept: the session holds only the changed and the created file,
	// the trash the deleted one, and no copy is left.
	sessions := outsideSessions(real, s.scope(context.Background()), since)
	if len(sessions) != 1 {
		t.Fatalf("%d sessions for the command, want 1", len(sessions))
	}
	var kept []string
	_ = filepath.WalkDir(filepath.Join(sessions[0].session, "before"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(filepath.Join(sessions[0].session, "before"), path)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return nil
	})
	if strings.Join(kept, ",") != "made.txt,package.json" {
		t.Errorf("the session keeps %v, want only made.txt and package.json", kept)
	}
	if left, _ := os.ReadDir(filepath.Join(real, ".mochiii", outsideSnapDirName)); len(left) != 0 {
		t.Errorf("the copy was left behind: %d entries", len(left))
	}

	r := undoSince(s, real, since)
	if got := oRead(t, real, "package.json"); got != "{}\n" {
		t.Errorf("package.json not put back: %q", got)
	}
	if pathExists(filepath.Join(real, "made.txt")) {
		t.Error("the file the installer created was not removed")
	}
	if got := oRead(t, real, "old.txt"); got != "old\n" {
		t.Errorf("the file the installer deleted was not put back: %q", got)
	}
	if len(r.Undeleted) != 1 || r.Undeleted[0] != "old.txt" || len(r.Kept) != 0 {
		t.Errorf("result %+v, want old.txt undeleted and nothing kept", r)
	}
}

// A file changed by hand after the command is left as it is, and named.
func TestAFileChangedSinceIsLeft(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	since := time.Now().Add(-time.Second)
	runIn(t, s, sink, map[string]any{"command": "git checkout -- a.go"})
	oWrite(t, real, "a.go", "package a // v3, by hand after\n")
	r := undoSince(s, real, since)
	if got := oRead(t, real, "a.go"); !strings.Contains(got, "v3") {
		t.Errorf("a file changed since was overwritten: %q", got)
	}
	if len(r.Kept) != 1 || !strings.Contains(r.Kept[0], "a.go") {
		t.Errorf("the file left was not named: %+v", r)
	}
}

// Past the bounds no copy is made, and the record says so.
func TestAProjectPastTheBoundsSaysSo(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	old := outsideSnapMaxFiles
	outsideSnapMaxFiles = 1
	t.Cleanup(func() { outsideSnapMaxFiles = old })
	since := time.Now().Add(-time.Second)
	runIn(t, s, sink, map[string]any{"command": "git checkout -- a.go"})
	said := sink.outsideUndoSaid()
	if !strings.Contains(said, "Not kept for /undo") || !strings.Contains(said, "more than 1 files") || strings.Contains(said, "puts them back") {
		t.Errorf("the record does not say why nothing was kept: %q", said)
	}
	if n := len(outsideSessions(real, s.scope(context.Background()), since)); n != 0 {
		t.Errorf("%d sessions made past the bound", n)
	}
	if _, err := os.Stat(filepath.Join(real, ".mochiii", outsideSnapDirName)); err == nil {
		if left, _ := os.ReadDir(filepath.Join(real, ".mochiii", outsideSnapDirName)); len(left) != 0 {
			t.Errorf("a copy was made past the bound")
		}
	}
}

// A command that changes nothing leaves no session and no copy, so it never
// pushes a review's backup out of the five kept.
func TestACommandThatChangesNothingKeepsNothing(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	since := time.Now().Add(-time.Second)
	runIn(t, s, sink, map[string]any{"command": "git tag v0"})
	if n := len(outsideSessions(real, s.scope(context.Background()), since)); n != 0 {
		t.Errorf("%d sessions for a command that changed no file", n)
	}
	if backups, _ := os.ReadDir(filepath.Join(real, ".mochiii", "backups")); len(backups) != 0 {
		t.Errorf("%d backup sessions made", len(backups))
	}
	if left, _ := os.ReadDir(filepath.Join(real, ".mochiii", outsideSnapDirName)); len(left) != 0 {
		t.Errorf("the copy was left behind: %d entries", len(left))
	}
	if said := sink.outsideUndoSaid(); said != "" {
		t.Errorf("a record for nothing changed: %q", said)
	}
}

// Another chat's command is not undone by this chat's /undo.
func TestAnotherChatsCommandIsNotUndone(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	since := time.Now().Add(-time.Second)
	raw := []byte(`{"command":"git checkout -- a.go"}`)
	if _, err := s.builtinRunCommandIn(withWindow(context.Background(), "0123456789abcdef"), raw, sink); err != nil {
		t.Fatal(err)
	}
	r := undoSince(s, real, since) // the chat with no window
	if got := oRead(t, real, "a.go"); !strings.Contains(got, "v1") || r.Restored != 0 {
		t.Errorf("another chat's command was undone: %q, %+v", got, r)
	}
}

// A command that gets no copy says its changes are not kept.
func TestACommandWithNoCopySaysSo(t *testing.T) {
	s, real, _ := posixRunPlace(t, map[string]string{"a.txt": "old\n"})
	sink := &proposalSink{} // no working copy: every command runs in the project
	runIn(t, s, sink, map[string]any{"command": "echo new > a.txt"})
	if got := oRead(t, real, "a.txt"); got != "new\n" {
		t.Fatalf("the command did not run in the project: %q", got)
	}
	if said := sink.outsideUndoSaid(); !strings.Contains(said, "Not kept for /undo: what echo new > a.txt changed") {
		t.Errorf("the record does not say the change was not kept: %q", said)
	}
}

// A file that became a link between the walk and the copy is not read through:
// the copy holds nothing for it.
func TestTheCopyNeverReadsThroughALink(t *testing.T) {
	_, real, _ := posixRunPlace(t, map[string]string{"a.txt": "a\n"})
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("not the project's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	states, complete := projectStates(real)
	if err := os.Remove(filepath.Join(real, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(real, "a.txt")); err != nil {
		t.Fatal(err)
	}
	snap, why := snapshotOutside(real, states, complete, chatScope{}, "git checkout -- a.txt")
	if snap == nil {
		t.Fatalf("no copy: %s", why)
	}
	defer snap.discard()
	if _, err := os.Lstat(filepath.Join(snap.dir, "a.txt")); err == nil {
		t.Error("the copy read through a link")
	}
}

// /undo takes back only what came after the question: a command from before
// it stays undone by an earlier /undo, not this one.
func TestAnEarlierCommandIsNotUndone(t *testing.T) {
	s, real, sink := outsideGitProject(t)
	runIn(t, s, sink, map[string]any{"command": "git checkout -- a.go"})
	r := undoSince(s, real, time.Now().Add(time.Second))
	if got := oRead(t, real, "a.go"); !strings.Contains(got, "v1") || r.Restored != 0 {
		t.Errorf("a command from before the question was undone: %q, %+v", got, r)
	}
}
