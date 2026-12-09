package editapply

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// LETTING GIT SEE .mochiii/commands/ AND NOTHING ELSE OF .mochiii/.
//
// `index` ignores Mochiii's own folder with one line, `.mochiii/`
// (daemon/index_cmd.go). That folder holds the index, backups, logs and trash,
// and since 2026-12-01 also the project's own commands (.mochiii/commands/*.md),
// which a team commits. Git cannot re-include a file under a directory that is
// itself ignored, so `!.mochiii/commands/` after `.mochiii/` does nothing; the
// folder's CONTENTS must be what is ignored: `.mochiii/*`, then the exception.
//
// ONLY MOCHIII'S OWN LINE IS TOUCHED: a line that is exactly `.mochiii/`.
// Anything else the user wrote is left as it is (a client says when one of
// those lines still hides a command, from `git check-ignore`). The rewrite keeps
// the file's line endings, refuses a .gitignore that is a symbolic link (the
// writer escape ensureGitignoreEntry was fixed for), and is done through an
// os.Root, so nothing outside the project is reached.

const (
	gitignoreFile       = ".gitignore"
	mochiiiIgnoreLine   = ".mochiii/"
	mochiiiContentsLine = ".mochiii/*"
	mochiiiCommandsLine = "!.mochiii/commands/"
	mochiiiSkillsLine   = "!.mochiii/skills/"
)

// AllowCommandsInGitignore rewrites the project's .gitignore so that the
// contents of .mochiii/ stay ignored and .mochiii/commands/ does not. It
// reports whether it changed the file. Running it again changes nothing.
func AllowCommandsInGitignore(projectRoot string) (bool, error) {
	return allowInGitignore(projectRoot, mochiiiCommandsLine)
}

// AllowSkillsInGitignore is AllowCommandsInGitignore for .mochiii/skills/
// (daemon/skills.go): the same one line rewritten, the same exception added.
func AllowSkillsInGitignore(projectRoot string) (bool, error) {
	return allowInGitignore(projectRoot, mochiiiSkillsLine)
}

// allowInGitignore rewrites projectRoot's .gitignore so git sees what the
// exception line names inside .mochiii/ and nothing else there.
func allowInGitignore(projectRoot, exception string) (bool, error) {
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }()

	mode := fs.FileMode(0o644)
	var data []byte
	switch fi, err := root.Lstat(gitignoreFile); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return false, fmt.Errorf("%s is a symlink; refusing to write through it", gitignoreFile)
	case !fi.Mode().IsRegular():
		return false, fmt.Errorf("%s is not a regular file", gitignoreFile)
	default:
		mode = fi.Mode().Perm()
		f, err := root.Open(gitignoreFile)
		if err != nil {
			return false, err
		}
		data, err = readAllBounded(f)
		_ = f.Close() // read-only
		if err != nil {
			return false, fmt.Errorf("%s: %w", gitignoreFile, err)
		}
	}

	out, changed := allowIn(string(data), exception)
	if !changed {
		return false, nil
	}
	if err := writeInRoot(root, gitignoreFile, []byte(out), mode); err != nil {
		return false, err
	}
	return true, nil
}

// allowCommandsIn is the rewrite itself, on the text of a .gitignore.
func allowCommandsIn(text string) (string, bool) { return allowIn(text, mochiiiCommandsLine) }

// allowIn is allowCommandsIn for any one exception line.
func allowIn(text, exception string) (string, bool) {
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	// A file ending in a newline splits into a last empty element: not a line.
	last := len(lines)
	if last > 0 && lines[last-1] == "" {
		last--
	}

	var out []string
	sawContents, sawException, changed := false, false, false
	for _, line := range lines[:last] {
		switch strings.TrimSpace(line) {
		case mochiiiIgnoreLine:
			out = append(out, mochiiiContentsLine, exception)
			sawContents, sawException, changed = true, true, true
			continue
		case mochiiiContentsLine:
			sawContents = true
		case exception:
			sawException = true
		}
		out = append(out, line)
	}
	switch {
	case !sawContents:
		out = append(out, mochiiiContentsLine, exception)
		changed = true
	case !sawException:
		// `.mochiii/*` without the exception: add it after the last such line.
		for i := len(out) - 1; i >= 0; i-- {
			if strings.TrimSpace(out[i]) == mochiiiContentsLine {
				out = append(out[:i+1], append([]string{exception}, out[i+1:]...)...)
				break
			}
		}
		changed = true
	}
	if !changed {
		return text, false
	}
	return strings.Join(out, eol) + eol, true
}

// writeInRoot replaces name inside root with data, by way of a temporary file
// renamed over it, so a reader never sees half a file.
func writeInRoot(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	tmp := name + ".mochiii-tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = root.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}
