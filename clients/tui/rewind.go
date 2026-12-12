package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"mochiii/editapply"
	"mochiii/protocol"
)

// REWIND: BACK TO BEFORE AN EARLIER QUESTION (docs/REWIND.md).
//
// /rewind, or esc twice with nothing running and nothing typed, lists the chat's
// stored questions, newest first. Choosing one offers c (the conversation and
// the files, the default), o (the conversation only) or f (the files only). The
// daemon does the work (daemon/rewind.go); this side knows only what the daemon
// cannot: which backup sessions this window's reviews made for which question.
// /undo is the files of the last question, with the conversation kept.
//
// EACH QUESTION CARRIES ITS REVIEWS' BACKUP SESSIONS (turn.mark), pinned so the
// backups' pruning keeps them while this window is open (editapply's
// PinBackupSession). A question from before this window opened -- a resumed
// chat -- has none: its conversation can be rewound, its edits cannot.
//
// THE QUESTION IS NAMED BY ITS PLACE FROM THE END, with its text and the chat's
// revision, never by an id: a fold renumbers the chat's front, never its end.

// rewindMark is what a question's reviews changed: the sessions to undo.
type rewindMark struct {
	sessions []string // oldest first
	files    int
}

// rewindUI is the picker's state; open is false when it is closed.
type rewindUI struct {
	open, loading, sending bool
	// undo is /undo: the list is fetched only to name the last question.
	undo      bool
	questions []protocol.RewindQuestion
	rev       string
	idx       int
	// chosen: the question is picked, and c, o or f says what goes.
	chosen bool
	// lastEsc is when esc was pressed with the picker closed: a second one
	// within rewindEscGap opens it.
	lastEsc time.Time
}

const rewindEscGap = 800 * time.Millisecond

type rewindListMsg struct {
	resp protocol.HistoryResponse
	err  error
}

type rewindDoneMsg struct {
	resp   protocol.HistoryResponse
	err    error
	req    protocol.RewindRequest
	anchor int // the question's place in m.turns, -1 when it has none
	undo   bool
}

// pinnedRoot is the project this window pinned backup sessions in, so they can
// be unpinned on the way out without the model in hand.
var pinnedRoot string

// withReviewMark records a finished review's backup session on the question it
// answered, and pins it. It returns t, the review's own line, unchanged.
func (m *chatModel) withReviewMark(t turn) turn {
	if m.reviewApplied == 0 || m.reviewBackupDir == "" {
		return t
	}
	for i := len(m.turns) - 1; i >= 0; i-- {
		if m.turns[i].role != roleUser {
			continue
		}
		mark := &rewindMark{}
		if m.turns[i].mark != nil {
			*mark = *m.turns[i].mark
		}
		mark.sessions = append(append([]string(nil), mark.sessions...), m.reviewBackupDir)
		mark.files += m.reviewApplied
		m.turns[i].mark = mark
		if editapply.PinBackupSession(m.reviewBackupDir, daemonWindowID) == nil {
			pinnedRoot = m.workspaceRoot
		}
		break
	}
	return t
}

// unpinRewind takes this window's pins off: its chat was cleared, or it is
// closing. A pin left behind expires on its own.
func unpinRewind() {
	if pinnedRoot != "" {
		editapply.UnpinBackupSessions(pinnedRoot, daemonWindowID)
	}
}

// rewindIdle reports whether the chat is still: no turn, no review, no panel,
// no question waiting.
func (m chatModel) rewindIdle() bool {
	return m.promptLive() && !m.compacting && !m.quitChatArmed && !m.newChatArmed && m.mcpPanel == nil &&
		!m.instr.open() && m.pendingMCPAdd == nil && m.copyView == copyViewOff
}

// rewindCommand is /rewind, and /undo with undo set.
func (m chatModel) rewindCommand(undo bool) (tea.Model, tea.Cmd) {
	if !m.rewindIdle() {
		m.appendTurn(turn{role: roleSystem, text: "⟲ not while a turn or a review is running"})
		m.refreshViewport()
		return m, nil
	}
	m.rewind = rewindUI{open: true, loading: true, undo: undo}
	m.resizeViewport()
	clientName, root := m.clientName, m.workspaceRoot
	return m, func() tea.Msg {
		resp, err := sendHistory(clientName, protocol.HistoryRequest{Action: protocol.HistoryRewind, Workspace: root,
			HistoryRequestExtras: protocol.HistoryRequestExtras{Rewind: &protocol.RewindRequest{List: true}}})
		return rewindListMsg{resp: resp, err: err}
	}
}

// rewindRefusal is what a failed request says, in the chat.
func rewindRefusal(err error, resp protocol.HistoryResponse) string {
	why := resp.Error
	if err != nil {
		why = err.Error()
	}
	if strings.Contains(why, "unknown history action") {
		return "⟲ the Mochiii service answering here predates /rewind. Run mochiii --stop, then mochiii."
	}
	return "⟲ not rewound: " + why
}

func (m chatModel) handleRewindList(msg rewindListMsg) (tea.Model, tea.Cmd) {
	if !m.rewind.open || !m.rewind.loading {
		return m, nil // closed while the list was on its way
	}
	m.rewind.loading = false
	var qs []protocol.RewindQuestion
	if msg.resp.Rewind != nil {
		qs = msg.resp.Rewind.Questions
	}
	switch {
	case msg.err != nil || msg.resp.Error != "":
		return m.closeRewind(rewindRefusal(msg.err, msg.resp)), nil
	case len(qs) == 0 && m.rewind.undo:
		return m.closeRewind("↶ nothing to undo: no question of this chat is stored yet"), nil
	case len(qs) == 0:
		return m.closeRewind("⟲ nothing to go back to: no question of this chat is stored yet"), nil
	}
	m.rewind.questions, m.rewind.rev, m.rewind.idx = qs, msg.resp.ChatRevision, 0
	if m.rewind.undo {
		return m.sendRewind(false, true)
	}
	m.resizeViewport()
	return m, nil
}

// closeRewind closes the picker, with a line in the chat when there is one.
func (m chatModel) closeRewind(note string) chatModel {
	m.rewind = rewindUI{}
	if note != "" {
		m.appendTurn(turn{role: roleSystem, text: note})
	}
	m.resizeViewport()
	m.refreshViewport()
	return m
}

// rewindKey takes the picker's keys, and counts esc presses while it is
// closed. done is false for a key it leaves to the chat.
func (m *chatModel) rewindKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if !m.rewind.open {
		if msg.Type != tea.KeyEsc || !m.rewindIdle() || m.input.Value() != "" {
			m.rewind.lastEsc = time.Time{}
			return *m, nil, false
		}
		now := m.now()
		if !m.rewind.lastEsc.IsZero() && now.Sub(m.rewind.lastEsc) <= rewindEscGap {
			m.rewind.lastEsc = time.Time{}
			next, cmd := m.rewindCommand(false)
			return next, cmd, true
		}
		m.rewind.lastEsc = now
		return *m, nil, false // the chat's own esc still runs: it stops nothing, as nothing runs
	}
	if msg.Type == tea.KeyCtrlC {
		return m.closeRewind(""), nil, false
	}
	if m.rewind.loading || m.rewind.sending {
		if msg.Type == tea.KeyEsc {
			return m.closeRewind(""), nil, true
		}
		return *m, nil, true
	}
	if m.rewind.chosen {
		switch strings.ToLower(msg.String()) {
		case "c", "enter":
			next, cmd := m.sendRewind(true, true)
			return next, cmd, true
		case "o":
			next, cmd := m.sendRewind(true, false)
			return next, cmd, true
		case "f":
			next, cmd := m.sendRewind(false, true)
			return next, cmd, true
		case "esc":
			m.rewind.chosen = false
		}
		return *m, nil, true
	}
	switch msg.String() {
	case "up", "k":
		m.rewind.idx = max(m.rewind.idx-1, 0)
	case "down", "j":
		m.rewind.idx = min(m.rewind.idx+1, len(m.rewind.questions)-1)
	case "enter":
		m.rewind.chosen = true
	case "esc":
		return m.closeRewind(""), nil, true
	}
	return *m, nil, true
}

// rewindAnchor is the place in turns of the drop-th stored question from the
// end, matched by its text from the end; -1 when this transcript does not hold
// it (a question asked before this window opened, or one the store holds
// differently from how it was shown).
func rewindAnchor(turns []turn, qs []protocol.RewindQuestion, drop int) int {
	j := 0
	for i := len(turns) - 1; i >= 0 && j < len(qs) && j < drop; i-- {
		if turns[i].role != roleUser || turns[i].text != sanitizeText(qs[j].Text) {
			continue
		}
		if j == drop-1 {
			return i
		}
		j++
	}
	return -1
}

// rewindSessions are the sessions of the questions from anchor on, newest first.
func rewindSessions(turns []turn, anchor int) []string {
	if anchor < 0 {
		return nil
	}
	var out []string
	for i := len(turns) - 1; i >= anchor; i-- {
		if turns[i].role != roleUser || turns[i].mark == nil {
			continue
		}
		for k := len(turns[i].mark.sessions) - 1; k >= 0; k-- {
			out = append(out, turns[i].mark.sessions[k])
		}
	}
	return out
}

// sendRewind asks the daemon to go back to the highlighted question.
func (m chatModel) sendRewind(chat, files bool) (tea.Model, tea.Cmd) {
	drop := m.rewind.idx + 1
	anchor := rewindAnchor(m.turns, m.rewind.questions, drop)
	req := protocol.RewindRequest{Drop: drop, Question: m.rewind.questions[m.rewind.idx].Text, Revision: m.rewind.rev,
		Chat: chat, Files: files}
	if files {
		req.Sessions = rewindSessions(m.turns, anchor)
	}
	m.rewind.sending = true
	clientName, root, undo := m.clientName, m.workspaceRoot, m.rewind.undo
	return m, func() tea.Msg {
		resp, err := sendHistory(clientName, protocol.HistoryRequest{Action: protocol.HistoryRewind, Workspace: root,
			HistoryRequestExtras: protocol.HistoryRequestExtras{Rewind: &req}})
		return rewindDoneMsg{resp: resp, err: err, req: req, anchor: anchor, undo: undo}
	}
}

func (m chatModel) handleRewindDone(msg rewindDoneMsg) (tea.Model, tea.Cmd) {
	if !m.rewind.sending {
		return m, nil
	}
	r := msg.resp.Rewind
	if msg.err != nil || msg.resp.Error != "" || r == nil {
		m = m.closeRewind(rewindRefusal(msg.err, msg.resp))
		if msg.err == nil && strings.Contains(msg.resp.Error, "changed since") {
			m.catchUpNow()
		}
		return m, nil
	}
	if r.Stopped != "" {
		return m.closeRewind(fmt.Sprintf("⟲ stopped putting files back (%s); the conversation is as it was. %s",
			r.Stopped, rewindFilesText(r))), nil
	}
	question := sanitizeText(msg.req.Question)
	if msg.req.Chat {
		renewConversation() // what a kept server saw after this point is gone too (conversation.go)
		if msg.anchor >= 0 && msg.anchor <= len(m.turns) {
			m.turns = m.turns[:msg.anchor]
			// Inline mode lines up what it printed with the shorter list now,
			// before the note is added: what was printed stays in the
			// terminal's scrollback, and only the note is printed under it.
			// After the note, the list would not line up and the chat would be
			// printed again, whole, below a rule.
			if m.inline.on && len(m.turns) == 0 {
				m.inline.printed = m.inline.printed[:0]
			} else if m.inline.on {
				m.inlineBase()
			}
		} else {
			m.turns, m.chatIDs, m.fold = turnsFromProtocol(msg.resp.Turns), nil, nil
		}
		if m.fold != nil && m.fold.from >= len(m.turns) {
			m.fold = nil
		}
		m.chatRev, m.chatQuiet = msg.resp.ChatRevision, false
		m.input.SetValue(question)
		m.input.SetCursor(len(m.input.Value()))
	} else if msg.anchor >= 0 {
		for i := msg.anchor; i < len(m.turns); i++ {
			m.turns[i].mark = nil // put back: a second rewind has nothing of theirs to undo
		}
	}
	return m.closeRewind(rewindNote(question, r, msg.req, msg.undo)), nil
}

// rewindNote is the line a rewind leaves in the chat.
func rewindNote(question string, r *protocol.RewindResult, req protocol.RewindRequest, undo bool) string {
	var parts []string
	if req.Chat {
		parts = append(parts, fmt.Sprintf("%d message%s removed", r.Removed, plural(r.Removed)))
	}
	if req.Files {
		parts = append(parts, rewindFilesText(r))
	}
	lead := fmt.Sprintf("⟲ rewound to before %q", clipQuestion(question, 60))
	if undo {
		lead = "↶ undone: the last answer's changes"
	}
	return lead + ": " + strings.Join(parts, ", ")
}

// rewindFilesText says what happened to the files.
func rewindFilesText(r *protocol.RewindResult) string {
	back := r.Restored + len(r.Undeleted) + len(r.Unmoved)
	text := fmt.Sprintf("%d file%s put back", back, plural(back))
	if back == 0 && len(r.Kept) == 0 {
		text = "no file changes to put back"
	}
	if len(r.Kept) > 0 {
		as := "it is"
		if len(r.Kept) > 1 {
			as = "they are"
		}
		text += fmt.Sprintf(", %d left as %s (%s)", len(r.Kept), as, strings.Join(r.Kept, "; "))
	}
	return sanitizeText(text)
}

func clipQuestion(q string, cols int) string {
	q = strings.Join(strings.Fields(q), " ")
	return ansi.Truncate(q, cols, "…")
}

// rewindAge says how long ago a question was asked.
func rewindAge(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	switch d := now.Sub(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d/time.Hour))
	default:
		return t.Local().Format("Jan 2")
	}
}

// rewindPopup draws the picker above the prompt, where the / list goes.
func (m chatModel) rewindPopup() (string, int) {
	if !m.rewind.open {
		return "", 0
	}
	var lines []string
	switch {
	case m.rewind.loading:
		lines = []string{helpStyle.Render("⟲ looking for this chat's questions…")}
	case m.rewind.sending:
		lines = []string{helpStyle.Render("⟲ going back…")}
	default:
		lines = append(lines, accentStyle.Render("Rewind to before which question?"))
		qs := m.rewind.questions
		first, last := slashPopupWindow(m.rewind.idx, len(qs), m.height-2)
		var rows []string
		now := m.now()
		for i := first; i < last; i++ {
			row := fmt.Sprintf("%q", clipQuestion(sanitizeText(qs[i].Text), 50))
			if age := rewindAge(qs[i].At, now); age != "" {
				row += " · " + age
			}
			if a := rewindAnchor(m.turns, qs, i+1); a >= 0 && m.turns[a].mark != nil && m.turns[a].mark.files > 0 {
				row += fmt.Sprintf(" · %d file%s", m.turns[a].mark.files, plural(m.turns[a].mark.files))
			}
			if i == m.rewind.idx {
				rows = append(rows, selectedItemStyle.Render("> "+row))
			} else {
				rows = append(rows, unselectedItemStyle.Render("  "+row))
			}
		}
		lines = append(lines, slashPopupMarked(rows, first, len(qs)-last)...)
		if m.rewind.chosen {
			lines = append(lines, helpStyle.Render("c conversation and files · o conversation only · f files only · esc back"))
		} else {
			lines = append(lines, helpStyle.Render("enter choose · esc cancel · changes made outside review are not put back"))
		}
	}
	return popupStyle.Render(strings.Join(lines, "\n")), len(lines) + 2
}

// rewindOrMentionPopup is the popup's place under the prompt: /rewind's list
// when it is open, else the @ list of files (mention.go).
func (m chatModel) rewindOrMentionPopup() (string, int) {
	if popup, n := m.rewindPopup(); n > 0 {
		return popup, n
	}
	return m.mentionPopup()
}
