package editapply

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// THE REWRITE TOUCHES ONLY MOCHIII'S OWN LINE, keeps the file's line endings,
// and changes nothing the second time.
//
// Neuter check: drop the `.mochiii/` case from allowCommandsIn.
func TestAllowCommandsRewritesOnlyItsOwnLine(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"own line", "node_modules\n.mochiii/\ndist/\n", "node_modules\n.mochiii/*\n!.mochiii/commands/\ndist/\n"},
		{"crlf", "a\r\n.mochiii/\r\n", "a\r\n.mochiii/*\r\n!.mochiii/commands/\r\n"},
		{"no newline at the end", "a\n.mochiii/", "a\n.mochiii/*\n!.mochiii/commands/\n"},
		{"absent", "node_modules\n", "node_modules\n.mochiii/*\n!.mochiii/commands/\n"},
		{"empty", "", ".mochiii/*\n!.mochiii/commands/\n"},
		{"contents without the exception", ".mochiii/*\nx\n", ".mochiii/*\n!.mochiii/commands/\nx\n"},
		{"the user's own spelling stays", "/.mochiii\n", "/.mochiii\n.mochiii/*\n!.mochiii/commands/\n"},
	} {
		got, changed := allowCommandsIn(c.in)
		if got != c.want || !changed {
			t.Errorf("%s: %q -> %q (changed %v), want %q", c.name, c.in, got, changed, c.want)
		}
		if again, changed := allowCommandsIn(got); changed || again != got {
			t.Errorf("%s: a second run changed %q to %q", c.name, got, again)
		}
	}
}

// THE FILE ITSELF: created when absent, rewritten in place when not, never
// through a symlink.
func TestAllowCommandsInGitignoreWritesTheFile(t *testing.T) {
	root := t.TempDir()
	if changed, err := AllowCommandsInGitignore(root); err != nil || !changed {
		t.Fatalf("absent: changed %v, err %v", changed, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".gitignore")); string(data) != ".mochiii/*\n!.mochiii/commands/\n" {
		t.Errorf("created %q", data)
	}
	if changed, err := AllowCommandsInGitignore(root); err != nil || changed {
		t.Errorf("second run: changed %v, err %v", changed, err)
	}

	if runtime.GOOS == "windows" {
		return // symlinks need privileges there
	}
	linked := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte(".mochiii/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(linked, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	if _, err := AllowCommandsInGitignore(linked); err == nil {
		t.Error("a symlinked .gitignore was written through")
	}
	if data, _ := os.ReadFile(victim); string(data) != ".mochiii/\n" {
		t.Errorf("the file behind the link changed: %q", data)
	}
}

// AND GIT AGREES: a command file is seen, the rest of .mochiii/ is not.
func TestGitSeesTheCommandsAndNothingElse(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".mochiii/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AllowCommandsInGitignore(root); err != nil {
		t.Fatal(err)
	}
	ignored := func(p string) bool { return exec.Command("git", "-C", root, "check-ignore", "-q", p).Run() == nil }
	if ignored(".mochiii/commands/fix.md") || ignored(".mochiii/commands/db/migrate.md") {
		t.Error("git still ignores a command file")
	}
	for _, p := range []string{".mochiii/index/vectors.db", ".mochiii/backups/1/before/x", ".mochiii/daemon.log"} {
		if !ignored(p) {
			t.Errorf("git no longer ignores %s", p)
		}
	}
}

// THE SKILLS FOLDER IS SHARED THE SAME WAY, beside the commands' exception.
//
// Neuter check: make AllowSkillsInGitignore pass mochiiiCommandsLine.
func TestSkillsAreSharedBesideCommands(t *testing.T) {
	out, changed := allowIn(".mochiii/*\n!.mochiii/commands/\n", mochiiiSkillsLine)
	if !changed || out != ".mochiii/*\n!.mochiii/skills/\n!.mochiii/commands/\n" {
		t.Errorf("got %q (changed %v)", out, changed)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".mochiii/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := AllowSkillsInGitignore(dir); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(data) != ".mochiii/*\n!.mochiii/skills/\n" {
		t.Errorf(".gitignore is %q", data)
	}
}
