package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// A PICTURE ON THE CLIPBOARD (images.go). ctrl+v still pastes text, as it
// always has; beside that, this asks the system whether the clipboard holds a
// picture and, when it does, writes it to a private file that becomes a chip.
//
// ONLY WITH WHAT THE SYSTEM HAS. macOS: osascript, always there. Windows:
// PowerShell, always there. Linux: wl-paste or xclip, only when installed --
// and with neither, nothing happens and nothing is said (the owner's rule of
// 2026-10-25: no note, no new clipboard programs).
//
// The file goes in the user's own cache folder, made 0700, never a shared
// /tmp name another user could have put a link at; files there older than a
// day are removed when a new one is written.

// clipImageTimeout bounds one probe: a clipboard owner that does not answer
// must not leave a process behind.
const clipImageTimeout = 3 * time.Second

// maxClipImageBytes is the most read from a clipboard: the daemon's bound.
const maxClipImageBytes = 20 << 20

// clipImageDir is where clipboard pictures are written. A var so tests can
// point it at a temporary folder.
var clipImageDir = func() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "mochiii", "clipboard"), nil
}

// clipImageReader runs the system's way of reading a clipboard picture into
// path, or reports that there is none. A var so tests can stand in for it.
var clipImageReader = readClipImage

// probeClipImage is the command ctrl+v starts beside its text paste.
func (m *chatModel) probeClipImage() tea.Cmd {
	if !m.mentionOpen() {
		return nil
	}
	m.images.clipSeq++
	seq := m.images.clipSeq
	return func() tea.Msg {
		path, err := saveClipImage()
		if err != nil {
			return clipImageMsg{seq: seq}
		}
		return clipImageMsg{seq: seq, path: path}
	}
}

// saveClipImage writes the clipboard's picture to a new private file and
// returns its path; an error when there is none, or no way to read one.
func saveClipImage() (string, error) {
	dir, err := clipImageDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	pruneClipImages(dir)
	path := filepath.Join(dir, fmt.Sprintf("clipboard-%s.png", time.Now().Format("20060102-150405.000")))
	ctx, cancel := context.WithTimeout(context.Background(), clipImageTimeout)
	defer cancel()
	if err := clipImageReader(ctx, path); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		_ = os.Remove(path)
		return "", fmt.Errorf("no picture on the clipboard")
	}
	return path, nil
}

// pruneClipImages removes clipboard pictures older than a day.
func pruneClipImages(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "clipboard-") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// readClipImage asks the system for the clipboard's picture as PNG.
func readClipImage(ctx context.Context, path string) error {
	switch runtime.GOOS {
	case "darwin":
		// The path goes as an argument, never inside the script.
		return exec.CommandContext(ctx, "osascript",
			"-e", "on run argv",
			"-e", "set png to (the clipboard as «class PNGf»)",
			"-e", "set f to open for access (POSIX file (item 1 of argv)) with write permission",
			"-e", "set eof f to 0",
			"-e", "write png to f",
			"-e", "close access f",
			"-e", "end run", path).Run()
	case "windows":
		// The path goes in the environment, never inside the command.
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command",
			"Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; "+
				"$i = [System.Windows.Forms.Clipboard]::GetImage(); if ($i -eq $null) { exit 1 }; "+
				"$i.Save($env:MOCHIII_CLIP_PATH, [System.Drawing.Imaging.ImageFormat]::Png)")
		cmd.Env = append(os.Environ(), "MOCHIII_CLIP_PATH="+path)
		return cmd.Run()
	}
	// Linux and the rest: an installed program, or nothing.
	var list, read []string
	if _, err := exec.LookPath("wl-paste"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		list, read = []string{"wl-paste", "--list-types"}, []string{"wl-paste", "--no-newline", "--type", "image/png"}
	} else if _, err := exec.LookPath("xclip"); err == nil {
		list = []string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}
		read = []string{"xclip", "-selection", "clipboard", "-t", "image/png", "-o"}
	} else {
		return fmt.Errorf("no clipboard program")
	}
	types, err := exec.CommandContext(ctx, list[0], list[1:]...).Output()
	if err != nil || !bytes.Contains(types, []byte("image/png")) {
		return fmt.Errorf("no picture on the clipboard")
	}
	return copyCommandOutput(ctx, read, path)
}

// copyCommandOutput writes a command's output to a new 0600 file, bounded.
func copyCommandOutput(ctx context.Context, argv []string, path string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(out, maxClipImageBytes+1))
	closeErr := f.Close()
	if n > maxClipImageBytes {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	switch {
	case n > maxClipImageBytes:
		return fmt.Errorf("the clipboard's picture is over %d MB", maxClipImageBytes>>20)
	case copyErr != nil:
		return copyErr
	case closeErr != nil:
		return closeErr
	}
	return waitErr
}
