package tui

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// @FILE MENTIONS (protocol/attached.go, 2026-12-11).
//
// "why does @app/retry.go:40-90 give up" sends those lines with the question,
// once. Typing @ opens a list of the project's files to pick from; tab or
// enter takes the highlighted one, a folder opens the list inside it, esc
// closes the list. On send, each @name goes to the daemon as a NAME
// (protocol.AttachedOutput, Kind file): the daemon reads it through read_file's
// gate, bounds, scrubs and fences it, and says what it did with each one. The
// line under the question is drawn from that answer and from nothing else.
//
// WHAT IS STORED IS WHAT WAS TYPED. The question keeps "@app/retry.go"; the
// file's lines are not in the transcript, the saved chat or the history a
// later question carries.
//
// WHY THESE FILES ARE SHAPED THIS WAY. The list is drawn through
// renderSlashPopup's empty case, its keys come through copyview.go's
// keyOrCopyView, and its state is a field of chatExtras: chat.go must not grow
// (statusline.go's chatExtras says why).

// mentionDebounce is how long typing must pause before the list is asked for.
const mentionDebounce = 120 * time.Millisecond

// mentionLimit is how many names the list asks for.
const mentionLimit = 30

// maxMentionsSent bounds the names one question sends; the daemon attaches at
// most protocol's eight and says so for the rest.
const maxMentionsSent = 16

// mentionState is the @ list and what it is for.
type mentionState struct {
	// active says the cursor is in an @word, and query is what follows the @.
	active bool
	query  string
	// seq numbers the lookups; an answer to an older one is dropped.
	seq int
	// paths are the daemon's names for query, best first; idx is highlighted,
	// and picked says the arrow keys moved it.
	paths  []string
	idx    int
	picked bool
	// closed is esc's: the list stays shut until the word changes.
	closed bool
	// unsupported says the daemon answering here predates @files.
	unsupported bool
}

// mentionLookupMsg is the pause after typing: ask for the list if seq is
// still the latest.
type mentionLookupMsg struct{ seq int }

// mentionFilesMsg is the daemon's list for one lookup.
type mentionFilesMsg struct {
	seq   int
	paths []string
	err   error
}

// attachedReportMsg is what the daemon did with the question's @files, ahead
// of its answer (protocol.TokenExtras.Attached).
type attachedReportMsg struct{ files []protocol.AttachedFile }

// mentionsNotSentMsg says the daemon taking the question predates @files, so
// the names went only as the text they are.
type mentionsNotSentMsg struct {
	names string
	count int
}

var errDaemonPredatesFiles = errors.New("the Mochiii service answering here predates @files")

// mentionPattern is an @name in a question: at the start or after a space or
// an opening bracket or quote (so me@example.com is not one), then a quoted
// path or a run of path characters, then optionally :40 or :40-90.
var mentionPattern = regexp.MustCompile("(?:^|[\\s(\\[{'\"`])@(?:\"([^\"\\n]+)\"|([^\\s\"'()\\[\\]{}<>,;:!?`]+))(?::([0-9]+(?:-[0-9]+)?))?")

// parseMentions finds the @names in text, each once, in order.
func parseMentions(text string) []protocol.AttachedOutput {
	var out []protocol.AttachedOutput
	seen := make(map[string]bool)
	for _, m := range mentionPattern.FindAllStringSubmatch(text, -1) {
		path := m[1]
		if path == "" {
			path = m[2]
			// A sentence's full stop is not part of the name: "see @app/main.go."
			if trimmed := strings.TrimRight(path, "."); trimmed != "" && trimmed != path && !strings.HasSuffix(trimmed, "/") {
				path = trimmed
			}
		}
		if path == "" || seen[path+":"+m[3]] {
			continue
		}
		seen[path+":"+m[3]] = true
		out = append(out, protocol.AttachedOutput{Kind: protocol.AttachedKindFile, Path: path, Lines: m[3]})
		if len(out) == maxMentionsSent {
			break
		}
	}
	return out
}

// mentionedFiles is the @names of the question just put in the transcript.
func (m chatModel) mentionedFiles() []protocol.AttachedOutput {
	for i := len(m.turns) - 1; i >= 0; i-- {
		if m.turns[i].role == roleUser {
			return parseMentions(m.turns[i].text)
		}
	}
	return nil
}

// mentionWord finds the @word the cursor is in: its first rune (the @), the
// rune after its end, and what follows the @ as far as the cursor. A quoted
// word ("@\"my dir/x") may hold spaces until its closing quote.
func mentionWord(value string, cursor int) (start, end int, query string, ok bool) {
	runes := []rune(value)
	cursor = min(max(cursor, 0), len(runes))
	for at := cursor - 1; at >= 0; at-- {
		if runes[at] == '\n' {
			return 0, 0, "", false
		}
		if runes[at] != '@' {
			continue
		}
		if at > 0 && !strings.ContainsRune(" \t\r\n([{'\"`", runes[at-1]) {
			continue // inside a word: me@example.com
		}
		seg := string(runes[at+1 : cursor])
		if strings.HasPrefix(seg, "\"") {
			if strings.Contains(seg[1:], "\"") {
				return 0, 0, "", false // the quoted name is closed
			}
			end = cursor
			for i := cursor; i < len(runes) && runes[i] != '\n'; i++ {
				if runes[i] == '"' {
					end = i + 1 // through the closing quote
					break
				}
			}
			return at, end, seg[1:], true
		}
		if strings.ContainsAny(seg, " \t\"':") {
			return 0, 0, "", false // past the name: a space, or a line range
		}
		end = cursor
		for end < len(runes) && !strings.ContainsRune(" \t\n", runes[end]) {
			end++
		}
		return at, end, seg, true
	}
	return 0, 0, "", false
}

// mentionOpen reports whether keys may go to the list: the prompt is taking a
// question and nothing else is asking.
func (m chatModel) mentionOpen() bool {
	return m.promptLive() && !m.compacting && !m.quitChatArmed && !m.newChatArmed &&
		m.mcpPanel == nil && !m.instr.open() && m.pendingMCPAdd == nil
}

// mentionShowing reports whether the list is on screen.
func (m chatModel) mentionShowing() bool {
	return m.mention.active && !m.mention.closed && len(m.mention.paths) > 0 && m.mentionOpen()
}

// mentionKey answers the list's keys while it shows: up and down move, tab
// takes the highlighted name, enter takes it unless the word already is it,
// esc closes the list. done is false for every other key. By the key's TYPE,
// never msg.String(): a paste arrives as one key (keyOrCopyView says why).
func (m chatModel) mentionKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if msg.Alt || !m.mentionShowing() {
		return m, nil, false
	}
	n := len(m.mention.paths)
	switch msg.Type {
	case tea.KeyUp:
		m.mention.idx = (m.mention.idx - 1 + n) % n
		m.mention.picked = true
		return m, nil, true
	case tea.KeyDown:
		m.mention.idx = (m.mention.idx + 1) % n
		m.mention.picked = true
		return m, nil, true
	case tea.KeyTab:
		next, cmd := m.completeMention()
		return next, cmd, true
	case tea.KeyEnter:
		if m.keyIsTypedPaste() {
			return m, nil, false // a newline inside a paste: handleKey makes it a space (typedpaste.go)
		}
		if h := m.mentionHighlighted(); !m.mention.picked && (m.mention.query == h || m.mention.query == strings.TrimSuffix(h, "/")) {
			return m, nil, false // the name is typed out: enter sends
		}
		next, cmd := m.completeMention()
		return next, cmd, true
	case tea.KeyEsc:
		m.mention.closed = true
		m.resizeViewport()
		return m, nil, true
	}
	return m, nil, false
}

// keyIsTypedPaste is typedpaste.go's rule for the key now arriving, which
// handleKey has not yet noted: it came too close behind the one before it to
// have been pressed.
func (m chatModel) keyIsTypedPaste() bool {
	last := m.typedKeys.keyAt
	return typedPasteGap > 0 && !last.IsZero() && m.now().Sub(last) < typedPasteGap
}

// mentionHighlighted is the highlighted name.
func (m chatModel) mentionHighlighted() string {
	if len(m.mention.paths) == 0 {
		return ""
	}
	return m.mention.paths[min(max(m.mention.idx, 0), len(m.mention.paths)-1)]
}

// completeMention writes the highlighted name over the @word: a file with a
// space after it, a folder with its slash and the list inside it.
func (m chatModel) completeMention() (tea.Model, tea.Cmd) {
	path := m.mentionHighlighted()
	start, end, _, ok := mentionWord(m.input.Value(), m.input.Position())
	if path == "" || !ok {
		return m, nil
	}
	folder := strings.HasSuffix(path, "/")
	insert := "@" + path
	if strings.ContainsAny(path, " \t") {
		insert = "@\"" + path
		if !folder {
			insert += "\""
		}
	}
	runes := []rune(m.input.Value())
	rest := string(runes[end:])
	if !folder && !strings.HasPrefix(rest, " ") {
		insert += " "
	}
	m.input.SetValue(string(runes[:start]) + insert + rest)
	cursor := start + len([]rune(insert))
	if !folder && strings.HasPrefix(rest, " ") {
		cursor++
	}
	m.input.SetCursor(cursor)
	m.mention.idx, m.mention.picked = 0, false
	cmd := m.followMention()
	m.resizeViewport()
	return m, cmd
}

// mentionFollow is keyOrCopyView's: after a key has changed the prompt, the
// list follows the @word under the cursor.
func mentionFollow(next tea.Model, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	m, ok := next.(chatModel)
	if !ok {
		return next, cmd
	}
	if follow := m.followMention(); follow != nil {
		return m, tea.Batch(cmd, follow)
	}
	return m, cmd
}

// followMention starts a lookup when the @word under the cursor changed, and
// shuts the list when there is none.
func (m *chatModel) followMention() tea.Cmd {
	_, _, query, ok := mentionWord(m.input.Value(), m.input.Position())
	if !ok || !m.mentionOpen() {
		if m.mention.active {
			m.mention = mentionState{unsupported: m.mention.unsupported, seq: m.mention.seq + 1}
			m.resizeViewport()
		}
		return nil
	}
	if m.mention.active && query == m.mention.query {
		return nil
	}
	m.mention.active, m.mention.query, m.mention.closed = true, query, false
	m.mention.seq++
	if m.mention.unsupported {
		return nil
	}
	seq := m.mention.seq
	return tea.Tick(mentionDebounce, func(time.Time) tea.Msg { return mentionLookupMsg{seq: seq} })
}

// handleMentionLookup asks the daemon for the names, if the word is the same.
func (m chatModel) handleMentionLookup(msg mentionLookupMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.mention.seq || !m.mention.active {
		return m, nil
	}
	clientName, query, seq := m.clientName, m.mention.query, msg.seq
	return m, func() tea.Msg {
		paths, err := fetchMentionFiles(clientName, query)
		return mentionFilesMsg{seq: seq, paths: paths, err: err}
	}
}

// fetchMentionFiles is one FilesRequest.
func fetchMentionFiles(clientName, query string) ([]string, error) {
	sess, err := connectToDaemon(clientName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close() }()
	if !hasFeature(sess.handshake, protocol.FeatureAttachedFiles) {
		return nil, errDaemonPredatesFiles
	}
	if err := sess.enc.Encode(protocol.FilesRequest{ProtocolVersion: protocol.ProtocolVersion,
		Files: true, Query: query, Limit: mentionLimit}); err != nil {
		return nil, fmt.Errorf("sending the request: %w", err)
	}
	var resp protocol.FilesResponse
	if err := sess.dec.Decode(&resp); err != nil {
		return nil, fmt.Errorf("reading the answer: %w", err)
	}
	return resp.Paths, nil
}

// handleMentionFiles takes the list, if it answers the latest lookup. A
// failure shows no list: the name typed still goes, and the daemon says what
// it made of it.
func (m chatModel) handleMentionFiles(msg mentionFilesMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.mention.seq || !m.mention.active {
		return m, nil
	}
	if errors.Is(msg.err, errDaemonPredatesFiles) {
		m.mention.unsupported = true
	}
	m.mention.paths, m.mention.idx, m.mention.picked = msg.paths, 0, false
	m.resizeViewport()
	return m, nil
}

// mentionPopup draws the list, through renderSlashPopup's empty case, the way
// the slash list is drawn: only the rows round the highlight.
func (m chatModel) mentionPopup() (string, int) {
	if !m.mentionShowing() {
		return m.imageChips() // images.go
	}
	paths := m.mention.paths
	idx := min(max(m.mention.idx, 0), len(paths)-1)
	first, last := slashPopupWindow(idx, len(paths), m.height)
	var lines []string
	for i := first; i < last; i++ {
		row := truncateToWidth(sanitizeText(paths[i]), max(m.width-8, 10))
		if i == idx {
			lines = append(lines, selectedItemStyle.Render("> "+row))
		} else {
			lines = append(lines, unselectedItemStyle.Render("  "+row))
		}
	}
	lines = slashPopupMarked(lines, first, len(paths)-last)
	return popupStyle.Render(strings.Join(lines, "\n")), len(lines) + 2
}

// handleAttachedReport writes, under the question, what the daemon did with
// each @name: attached and how much, or why not.
func (m chatModel) handleAttachedReport(msg attachedReportMsg) (tea.Model, tea.Cmd) {
	if m.streamCh == nil {
		return m, nil // a stray message from an already-abandoned stream
	}
	var lines []string
	for _, f := range msg.files {
		lines = append(lines, attachedLine(f))
	}
	if len(lines) > 0 {
		m.appendTurn(turn{role: roleSystem, text: strings.Join(lines, "\n")})
		m.resizeViewport()
		m.refreshViewport()
	}
	return m, waitForNext(m.streamCh)
}

// attachedLine is one name's line: "↳ @app/retry.go lines 40-90 · 2 KB attached".
func attachedLine(f protocol.AttachedFile) string {
	if f.Kind == protocol.AttachedKindImage {
		return imageLine(f) // images.go
	}
	name := "@" + sanitizeText(f.Path)
	switch {
	case f.Refused != "":
		if f.Lines != "" {
			name += ":" + sanitizeText(f.Lines)
		}
		return "↳ " + name + " not attached: " + sanitizeText(f.Refused)
	case strings.HasSuffix(f.Path, "/"):
		listed := fmt.Sprintf("%d name%s listed", f.Names, plural(f.Names))
		if f.More > 0 {
			listed += fmt.Sprintf(", %d more not", f.More)
		}
		return "↳ " + name + " · " + listed
	}
	line := "↳ " + name
	if f.Lines != "" {
		line += " lines " + sanitizeText(f.Lines)
	}
	line += " · " + humanBytes(f.Bytes) + " attached"
	if f.Cut > 0 {
		line += ", " + humanBytes(int(min(f.Cut, 1<<40))) + " more not sent: ask for the rest by line"
	}
	return line
}

// handleMentionsNotSent says the names went only as text.
func (m chatModel) handleMentionsNotSent(msg mentionsNotSentMsg) (tea.Model, tea.Cmd) {
	if m.streamCh == nil {
		return m, nil
	}
	went := "the name went"
	if msg.count > 1 {
		went = "the names went"
	}
	m.appendTurn(turn{role: roleSystem, text: "⚠ " + msg.names + " not attached: " + errDaemonPredatesFiles.Error() +
		", so " + went + " as text. Run mochiii --stop, then mochiii again."})
	m.resizeViewport()
	m.refreshViewport()
	return m, waitForNext(m.streamCh)
}

// fileMentionNames lists the @names among atts for a sentence, and counts
// them.
func fileMentionNames(atts []protocol.AttachedOutput) (string, int) {
	var names []string
	for _, a := range atts {
		if a.Kind == protocol.AttachedKindFile {
			names = append(names, "@"+sanitizeText(a.Path))
		}
	}
	return strings.Join(names, ", "), len(names)
}

// withoutFileMentions is atts without its @names.
func withoutFileMentions(atts []protocol.AttachedOutput) []protocol.AttachedOutput {
	var kept []protocol.AttachedOutput
	for _, a := range atts {
		if a.Kind != protocol.AttachedKindFile {
			kept = append(kept, a)
		}
	}
	return kept
}
