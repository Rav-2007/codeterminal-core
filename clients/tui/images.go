package tui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// IMAGES WITH A QUESTION (docs/IMAGES.md, 2026-12-11).
//
// Three ways in, each with only what the system already has:
//   - drag a picture onto the terminal, or paste its path: a paste that is
//     exactly one existing picture's path becomes a chip above the prompt;
//   - @shot.png names a picture of the project like any other file (mention.go);
//   - ctrl+v with a picture on the clipboard (clipimage.go): macOS's osascript,
//     Windows' PowerShell, and on Linux wl-paste or xclip only when installed.
//     With none, ctrl+v stays quiet, as it always has.
//
// A chip is a PATH. The question that is sent gets "[image 1: error.png]" in
// front -- that is what is shown, sent and stored -- and the paths go as
// protocol.AttachedOutput of Kind image, for the daemon to read, check, scale
// and encode again (daemon/images.go). What it did with each comes back as the
// line under the question, like an @file's.
//
// The chips are drawn through mention.go's popup (renderSlashPopup's empty
// case), their keys come through copyview.go's keyOrCopyView, and their state
// is a field of chatExtras: chat.go must not grow (statusline.go says why).

// maxImageChips is what one question takes; the daemon holds the same bound.
const maxImageChips = 4

// imageExts are the names a pasted path may have to become a chip. WebP is
// among them so the daemon can say why it is not taken, rather than the path
// going as text with no word.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// imageChip is one picture waiting for the next question.
type imageChip struct {
	path  string // absolute
	name  string // as drawn and labelled
	bytes int64
}

// imageState is the chips, and whether the one-time privacy line was said.
type imageState struct {
	chips []imageChip
	noted bool
	// clipSeq numbers the clipboard probes; a stale one's answer is dropped.
	clipSeq int
}

// clipImageMsg is a clipboard probe's answer: the file it wrote, or "".
type clipImageMsg struct {
	seq  int
	path string
}

// imagePrivacyNote is said the first time a picture is attached in a run.
const imagePrivacyNote = "↳ images go to your model provider as they are, with the question: Mochiii's secret scrubber " +
	"reads text, not pictures, so check a screenshot for keys and passwords before you send it."

// imageLabels is what goes in front of the question: "[image 1: a.png] ".
func imageLabels(chips []imageChip) string {
	var b strings.Builder
	for i, c := range chips {
		fmt.Fprintf(&b, "[image %d: %s] ", i+1, c.name)
	}
	return b.String()
}

// pastedImagePath is the picture a paste names, when the paste is exactly one
// existing picture's path: as a terminal writes a dragged file -- quoted,
// with \-escaped spaces, as a file:// URL, or a Windows path.
func pastedImagePath(text string) (string, bool) {
	p := strings.TrimSpace(text)
	if p == "" || strings.ContainsAny(p, "\r\n") || len(p) > 4096 {
		return "", false
	}
	if q := p[0]; len(p) >= 2 && (q == '\'' || q == '"') && p[len(p)-1] == q {
		if p = p[1 : len(p)-1]; strings.IndexByte(p, q) >= 0 {
			return "", false // 'a.png' 'b.png': two paths
		}
	} else if strings.HasPrefix(p, "file://") {
		u, err := url.Parse(p)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		p = u.Path
		if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
			p = p[1:] // /C:/Users/... -> C:/Users/...
		}
	} else if runtime.GOOS != "windows" && strings.Contains(p, `\`) {
		p = unescapeShell(p)
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		p = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(p) || !imageExts[strings.ToLower(filepath.Ext(p))] {
		return "", false
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return filepath.Clean(p), true
}

// unescapeShell takes out a shell's backslashes: "my\ shot.png" -> "my shot.png".
func unescapeShell(s string) string {
	var b strings.Builder
	escaped := false
	for _, r := range s {
		if r == '\\' && !escaped {
			escaped = true
			continue
		}
		escaped = false
		b.WriteRune(r)
	}
	return b.String()
}

// addImageChip puts a picture above the prompt, once, up to the bound.
func (m *chatModel) addImageChip(path string) {
	for _, c := range m.images.chips {
		if c.path == path {
			return
		}
	}
	if len(m.images.chips) == maxImageChips {
		m.appendTurn(turn{role: roleSystem, text: fmt.Sprintf("↳ %s not added: at most %d images go with one question", sanitizeText(filepath.Base(path)), maxImageChips)})
		m.refreshViewport()
		return
	}
	var size int64
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	name := truncateToWidth(strings.NewReplacer("[", "(", "]", ")").Replace(sanitizeText(filepath.Base(path))), 40)
	m.images.chips = append(m.images.chips, imageChip{path: path, name: name, bytes: size})
	if !m.images.noted {
		m.images.noted = true
		m.appendTurn(turn{role: roleSystem, text: imagePrivacyNote})
		m.refreshViewport()
	}
	m.resizeViewport()
}

// imageKey takes the keys that are about the chips: a paste that is one
// picture's path, and backspace on an empty prompt. done is false for every
// other key.
func (m chatModel) imageKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if !m.mentionOpen() {
		return m, nil, false
	}
	switch {
	case msg.Paste && msg.Type == tea.KeyRunes:
		if path, ok := pastedImagePath(string(msg.Runes)); ok {
			m.addImageChip(path)
			return m, nil, true
		}
	case msg.Type == tea.KeyBackspace && m.input.Value() == "" && len(m.images.chips) > 0:
		m.images.chips = m.images.chips[:len(m.images.chips)-1]
		m.resizeViewport()
		return m, nil, true
	}
	return m, nil, false
}

// labelImages writes the chips' labels in front of a question about to be
// sent: an Enter, pressed, on a prompt that is not a command. A command keeps
// the chips for the next question.
func (m chatModel) labelImages(msg tea.KeyMsg) chatModel {
	if msg.Type != tea.KeyEnter || msg.Alt || len(m.images.chips) == 0 || !m.mentionOpen() || m.keyIsTypedPaste() {
		return m
	}
	value := m.input.Value()
	if strings.HasPrefix(strings.TrimSpace(value), "/") {
		return m
	}
	labels := imageLabels(m.images.chips)
	if !strings.HasPrefix(value, labels) {
		m.input.SetValue(labels + strings.TrimLeft(value, " "))
		m.input.CursorEnd()
	}
	return m
}

// takeImages is the chips the question just put in the transcript carries:
// taken only when that question starts with their labels, so a command
// started in between leaves them for the question they were meant for.
func (m *chatModel) takeImages() []protocol.AttachedOutput {
	if len(m.images.chips) == 0 {
		return nil
	}
	for i := len(m.turns) - 1; i >= 0; i-- {
		if m.turns[i].role != roleUser {
			continue
		}
		if !strings.HasPrefix(m.turns[i].text, imageLabels(m.images.chips)) {
			return nil
		}
		break
	}
	out := make([]protocol.AttachedOutput, len(m.images.chips))
	for i, c := range m.images.chips {
		out[i] = protocol.AttachedOutput{Kind: protocol.AttachedKindImage, Path: c.path}
	}
	m.images.chips = nil
	m.resizeViewport()
	return out
}

// imageChips draws the chips above the prompt, through the popup's place.
func (m chatModel) imageChips() (string, int) {
	if len(m.images.chips) == 0 || !m.mentionOpen() {
		return "", 0
	}
	var parts []string
	for i, c := range m.images.chips {
		parts = append(parts, fmt.Sprintf("[image %d: %s · %s]", i+1, c.name, humanBytes(int(min(c.bytes, 1<<40)))))
	}
	line := truncateToWidth(strings.Join(parts, "  "), max(m.width-4, 10))
	return "  " + accentStyle.Render(line) + "\n" + helpStyle.Render("  backspace on an empty prompt removes the last"), 2
}

// imagesNotSent is the report for pictures a daemon too old to take them
// would have ignored: said, and not sent.
func imagesNotSent(atts []protocol.AttachedOutput) ([]protocol.AttachedOutput, []protocol.AttachedFile) {
	var kept []protocol.AttachedOutput
	var report []protocol.AttachedFile
	for _, a := range atts {
		if a.Kind != protocol.AttachedKindImage {
			kept = append(kept, a)
			continue
		}
		report = append(report, protocol.AttachedFile{Kind: protocol.AttachedKindImage, Path: filepath.Base(a.Path),
			Refused: "the Mochiii service answering here predates images; run mochiii --stop, then mochiii again"})
	}
	return kept, report
}

// imageLine is a picture's line under the question.
func imageLine(f protocol.AttachedFile) string {
	name := "image " + sanitizeText(f.Path)
	if strings.HasPrefix(f.Path, "@") {
		name = sanitizeText(f.Path)
	}
	if f.Refused != "" {
		return "↳ " + name + " not attached: " + sanitizeText(f.Refused)
	}
	return "↳ " + name + " · " + sanitizeText(f.Lines) + " · " + humanBytes(f.Bytes) + " attached"
}

// handleClipImage makes a chip of the picture the clipboard held.
func (m chatModel) handleClipImage(msg clipImageMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.images.clipSeq || msg.path == "" || !m.mentionOpen() {
		return m, nil
	}
	m.addImageChip(msg.path)
	return m, nil
}
