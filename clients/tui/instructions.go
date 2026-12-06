package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"mochiii/clients/tui/tuitrace"
	"mochiii/editapply"
	"mochiii/protocol"
)

// THIS PROJECT'S INSTRUCTIONS: MOCHIII.md (owner, 2026-11-27).
//
// A project can carry standing instructions for Mochiii in MOCHIII.md at its
// root, which the team commits with the code. The daemon reads, bounds, scrubs
// and fences the file, and keeps outside the project whether the user said to
// use it (daemon/projectinstructions.go). This client only asks and shows:
//
//   - THE QUESTION, ONCE PER PROJECT, AT THE MOMENT OF NEED. A project with a
//     file nobody has answered for holds the first question back and asks, as
//     a missing key is asked for (beginConnectForPrompt): y uses the file from
//     now on, v shows it first, n does not use it here. A letter answers only
//     as promptguard.go allows, held to a standing grant's times: a yes lasts
//     for the project.
//   - A CHANGE, SAID ONCE. After a yes, a file changed outside Mochiii (a pull,
//     an editor) is used, and the question that first uses it says so.
//   - /instructions shows the file, or with none offers to write it, to draft
//     it from the code, or to start from another tool's file; then add, draft,
//     on and off.
//
// THE AGENT CANNOT REWRITE ITS OWN INSTRUCTIONS BEHIND THE USER: auto-approve
// never applies an edit to MOCHIII.md nor answers a call that names it, and the
// review says what such an edit is.
//
// chat.go does not grow for any of this (statusline.go's chatExtras): the lines
// it needed were changed one for one.

// errDaemonPredatesInstructions is a daemon started before it knew the file.
var errDaemonPredatesInstructions = errors.New("the running daemon is older than this client and cannot use " +
	protocol.InstructionsFile + " -- restart it: ./run-tui.sh --stop && ./run-tui.sh")

const (
	// instructionsEditorMax is the most the write box takes, in characters: the
	// daemon's bound on the file is 32 KB, and it says so when a text is over.
	instructionsEditorMax = 32 << 10

	instructionsQuestionHelp = "y uses it in this project from now on · v shows it first · n not here " +
		"(/instructions on changes that) · esc puts your question back"

	instructionsUsage = "/instructions            this project's " + protocol.InstructionsFile + ", or a way to write one\n" +
		"/instructions add <text> add a line to it\n" +
		"/instructions draft      Mochiii reads the project and proposes it, as a diff you review\n" +
		"/instructions view       all of it, as the model gets it\n" +
		"/instructions on | off   use it in this project, or not"

	// instructionsShareHint says who each kind of instruction is for.
	instructionsShareHint = "/remember keeps a rule for you alone, on this machine. " + protocol.InstructionsFile +
		" is for everyone who clones the repository: commit it to share it."

	// instructionsDraftPrompt is the draft turn's question; its mode's
	// directive says the rest (daemon/projectinstructions.go).
	instructionsDraftPrompt = "Draft this project's " + protocol.InstructionsFile + " from its code, and propose it as one edit."
)

// instructionsUI is this client's part in a project's MOCHIII.md.
type instructionsUI struct {
	// supported says the daemon understands an InstructionsRequest.
	supported bool
	// skills says it reads skills (protocol.FeatureSkills; skills.go).
	skills bool
	// state is the daemon's last word on the file: from the launch handshake,
	// each question's, and every answer since. nil when it had none to give.
	state *protocol.InstructionsState
	// asked is a question held back for the answer to "use it?".
	asked *instructionsQuestion
	// skip: an answer could not be recorded, so no question is held for one
	// again in this session (the file stays unused, as it is undecided).
	skip bool
	// menu is /instructions in a project with no file; editor, the box that
	// writes one. At most one of the two is open.
	menu   *instructionsMenu
	editor *instructionsEditor
	// adding is /skills add: a skill being fetched, or fetched and asked about
	// (skills.go).
	adding *skillAdd
	// review follows an edit to MOCHIII.md through a review
	// (watchInstructionsReview).
	review instructionsReviewWatch
}

// instructionsQuestion is a question waiting for the answer about the file.
type instructionsQuestion struct {
	raw  string    // a typed question, sent again through startTurn
	turn *heldTurn // or a command's turn, begun again as it was
	busy bool      // an answer is on its way to the daemon
}

// heldTurn is beginTurnWith's arguments, kept while the question is asked.
type heldTurn struct {
	shown, prompt, promptKind, mode string
	pipeline                        []string
	task                            taskFields
	trace                           *tuitrace.Turn
}

// instructionsMenu is the panel for a project with no MOCHIII.md.
type instructionsMenu struct {
	importable string // another tool's file to start from, "" for none
	notice     string
}

// instructionsEditor is the box a MOCHIII.md is written in.
type instructionsEditor struct {
	box    textarea.Model
	from   string // the file its text came from, "" for a blank box
	notice string
	busy   bool
}

// instructionsReviewWatch is an edit to MOCHIII.md on screen in a review:
// which block it is, and how many edits had been applied when it came up.
type instructionsReviewWatch struct {
	on        bool
	index, at int
	path      string
}

// open reports whether something of this file holds the keys.
func (u instructionsUI) open() bool {
	return u.asked != nil || u.menu != nil || u.editor != nil || u.adding.asking()
}

// editorRoom is how much of one paste the write box can take: 0 when closed.
func (u instructionsUI) editorRoom() int {
	if u.editor == nil {
		return 0
	}
	return instructionsEditorMax
}

// panelOpen reports whether a panel takes the transcript's place.
func (u instructionsUI) panelOpen() bool { return u.menu != nil || u.editor != nil }

// instructionsUIFrom is what the launch handshake says about the file.
func instructionsUIFrom(hs protocol.HandshakeResponse) instructionsUI {
	return instructionsUI{supported: hasFeature(hs, protocol.FeatureProjectInstructions),
		skills: hasFeature(hs, protocol.FeatureSkills), state: hs.Instructions}
}

// withInstructionsCap adds CapInstructions to what a question declares: its
// handshake then carries the file's state (handleInstructionsTurn).
func withInstructionsCap(caps []string) []string {
	return append(append([]string(nil), caps...), protocol.CapInstructions)
}

// THE REQUESTS.

// instructionsWhy is what a request was for, which decides what its answer does.
type instructionsWhy int

const (
	whyCommand  instructionsWhy = iota // /instructions and its words: say the answer
	whyQuestion                        // y, v or n to the held question
	whyQuiet                           // seen, after a change was shown: say nothing unless it failed
	whyEditor                          // the write box's ctrl+s
	whyImport                          // the panel's i: the text goes into the box
	whyDraft                           // a reviewed draft was applied: use it
	whySkills                          // /skills: the list (skills.go)
	whySkillAdd                        // /skills add: a fetched skill to show (skills.go)
)

// instructionsResultMsg is the daemon's answer, with what it answers.
type instructionsResultMsg struct {
	req  protocol.InstructionsRequest
	resp protocol.InstructionsResponse
	err  error
	why  instructionsWhy
}

// instructionsTurnMsg is the file's state as a question's handshake found it.
type instructionsTurnMsg struct{ state protocol.InstructionsState }

// sendInstructions hands the daemon an InstructionsRequest and returns its answer.
func sendInstructions(clientName string, req protocol.InstructionsRequest) (protocol.InstructionsResponse, error) {
	sess, err := connectToDaemon(clientName)
	if err != nil {
		return protocol.InstructionsResponse{}, err
	}
	defer func() { _ = sess.Close() }()
	if !hasFeature(sess.handshake, protocol.FeatureProjectInstructions) {
		return protocol.InstructionsResponse{}, errDaemonPredatesInstructions
	}
	req.ProtocolVersion = protocol.ProtocolVersion
	req.Instructions = true
	if err := sess.enc.Encode(req); err != nil {
		return protocol.InstructionsResponse{}, fmt.Errorf("sending the request: %w", err)
	}
	var resp protocol.InstructionsResponse
	if err := sess.dec.Decode(&resp); err != nil {
		return protocol.InstructionsResponse{}, fmt.Errorf("reading the answer: %w", err)
	}
	return resp, nil
}

// submitInstructions makes the round trip off the UI thread.
func submitInstructions(clientName string, action, text string, why instructionsWhy) tea.Cmd {
	req := protocol.InstructionsRequest{Action: action, Text: text}
	return func() tea.Msg {
		resp, err := sendInstructions(clientName, req)
		return instructionsResultMsg{req: req, resp: resp, err: err, why: why}
	}
}

// failure is why a request was not done, in words for the user, "" when it was.
func (msg instructionsResultMsg) failure() string {
	switch {
	case msg.err != nil:
		return sanitizeText(msg.err.Error())
	case msg.resp.Error != "":
		return sanitizeText(msg.resp.Error)
	}
	return ""
}

// THE QUESTION.

// instructionsToAsk reports whether a question must wait for the answer about
// this project's text: a usable MOCHIII.md, or commands in .mochiii/commands
// (usercommands.go), and nobody has answered for the project.
func (m chatModel) instructionsToAsk() bool {
	if !m.instr.supported || m.instr.skip {
		return false
	}
	st := m.instr.state
	if st != nil && st.Decided {
		return false
	}
	return m.instructionsFileUsable() || projectCommandCount() > 0 || m.projectSkillCount() > 0
}

// instructionsFileUsable reports whether there is a MOCHIII.md the answer is to.
func (m chatModel) instructionsFileUsable() bool {
	st := m.instr.state
	return st != nil && st.Exists && st.Unreadable == ""
}

// askedAbout names what the question is about: "MOCHIII.md", "3 commands in
// .mochiii/commands", or both.
func (m chatModel) askedAbout() (lead, short string) {
	if m.projectSkillCount() > 0 {
		return m.askedAboutWithSkills() // skills.go
	}
	n := projectCommandCount()
	cmds := fmt.Sprintf("%d commands in %s", n, protocol.ProjectCommandsDir)
	if n == 1 {
		cmds = "a command in " + protocol.ProjectCommandsDir
	}
	switch {
	case m.instructionsFileUsable() && n > 0:
		return "instructions for Mochiii in " + protocol.InstructionsFile + " (" + sizeAndLines(m.instr.state.Bytes,
			m.instr.state.Lines) + ") and " + cmds, protocol.InstructionsFile + " and commands"
	case n > 0:
		return cmds + " for Mochiii", "commands"
	}
	return "instructions for Mochiii in " + protocol.InstructionsFile + " (" + sizeAndLines(m.instr.state.Bytes,
		m.instr.state.Lines) + ")", protocol.InstructionsFile
}

// holdQuestion holds a typed question back for what it is waiting on: a key
// (connect.go), or the answer about this project's instructions.
func (m chatModel) holdQuestion(raw string) (tea.Model, tea.Cmd) {
	if m.needsAPIKey {
		return m.beginConnectForPrompt(raw)
	}
	return m.askInstructions(instructionsQuestion{raw: raw})
}

// beginTurnWith begins a turn a command started (beginTurnNow, chat.go), or
// holds it back for the answer about this project's instructions, as startTurn
// holds a typed question.
func (m chatModel) beginTurnWith(shown, prompt, promptKind, mode string, pipeline []string, task taskFields) (tea.Model, tea.Cmd) {
	if m.instructionsToAsk() {
		held := &heldTurn{shown: shown, prompt: prompt, promptKind: promptKind, mode: mode, pipeline: pipeline,
			task: task, trace: m.turnTrace}
		m.turnTrace = nil
		return m.askInstructions(instructionsQuestion{turn: held})
	}
	return m.beginTurnNow(shown, prompt, promptKind, mode, pipeline, task)
}

// askInstructions puts the question: one message in the chat, and the question
// itself where the prompt was.
func (m chatModel) askInstructions(q instructionsQuestion) (tea.Model, tea.Cmd) {
	m.instr.asked = &q
	m.appendTurn(turn{role: roleAssistant, local: true, text: m.questionText()})
	m.input.Blur()
	m.noteQuestionShown()
	m.resizeViewport()
	m.refreshViewport()
	return m, nil
}

// questionText is what the question says, in the chat, of what it is about.
func (m chatModel) questionText() string {
	lead, about := m.askedAbout()
	if m.projectSkillCount() > 0 {
		return skillsQuestionText(lead, m.instructionsFileUsable(), projectCommandCount() > 0, // skills.go
			m.projectSkillCount() == 1 && !m.instructionsFileUsable() && projectCommandCount() == 0)
	}
	switch {
	case about == "commands" && projectCommandCount() == 1:
		return "This project has " + lead + ". It came with the repository: whoever can change the repository " +
			"wrote it. Once you say yes, it is offered beside your own commands; until then it is not used, and " +
			"your question waits for your answer."
	case about == "commands":
		return "This project has " + lead + ". They came with the repository: whoever can change it wrote them. " +
			"Once you say yes, they are offered beside your own commands; until then they are not used, and your " +
			"question waits for your answer."
	case projectCommandCount() > 0:
		return "This project has " + lead + ". They came with the repository: whoever can change it wrote them. " +
			"Once you say yes, every question in this project is answered with the file, and the commands are " +
			"offered beside your own; until then they are not used, and your question waits for your answer."
	}
	return "This project has " + lead + ". They came with the repository: whoever can change it wrote them. " +
		"Once you say yes, every question in this project is answered with them; until then they are not used, " +
		"and your question waits for your answer."
}

// answerInstructionsQuestion takes a key while the question is up. Esc always
// works, even with an answer on its way, so a daemon that never answers cannot
// hold the user here; that late answer is still said (answeredQuestion).
func (m chatModel) answerInstructionsQuestion(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	q := *m.instr.asked
	if msg.String() == "esc" {
		return m.releaseQuestion(false)
	}
	if q.busy || !m.mayAnswer(msg, true) {
		return m, nil
	}
	var action string
	switch msg.String() {
	case "y", "Y":
		action = protocol.InstructionsActionTrust
	case "n", "N":
		action = protocol.InstructionsActionDistrust
	case "v", "V":
		if !m.instructionsFileUsable() { // commands or skills only: they are read here, not by the daemon
			m.appendTurn(turn{role: roleAssistant, local: true, verbatim: true, text: m.commandsAndSkillsShown()})
			m.noteQuestionShown()
			m.resizeViewport()
			m.refreshViewport()
			return m, nil
		}
		action = protocol.InstructionsActionView
	default:
		return m, nil
	}
	q.busy = true
	m.instr.asked = &q
	return m, submitInstructions(m.clientName, action, "", whyQuestion)
}

// answeredQuestion is the daemon's answer to y, v or n.
func (m chatModel) answeredQuestion(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if m.instr.asked == nil {
		// Esc put the question back before this came: say what was kept, and
		// leave the question in the box for the user to send.
		if msg.failure() != "" || msg.req.Action == protocol.InstructionsActionView {
			return m, nil
		}
		return m.sayLocally(m.answeredLine(msg.req.Action))
	}
	q := *m.instr.asked
	q.busy = false
	m.instr.asked = &q
	if why := msg.failure(); why != "" {
		if msg.req.Action == protocol.InstructionsActionView {
			m.appendTurn(turn{role: roleSystem, text: "⚠ " + why})
			m.noteQuestionShown()
			m.refreshViewport()
			return m, nil
		}
		// The answer could not be kept. The question goes ahead without the
		// file, which is what an undecided project gets, and is not held for
		// it again in this session.
		m.instr.skip = true
		m.appendTurn(turn{role: roleSystem, text: "⚠ " + why + "\nYour question goes ahead without " +
			protocol.InstructionsFile + "."})
		return m.releaseQuestion(true)
	}
	switch msg.req.Action {
	case protocol.InstructionsActionView:
		shown := viewedInstructions(msg.resp)
		if projectCommandCount() > 0 {
			shown += "\n\n" + projectCommandsShown()
		}
		if m.projectSkillCount() > 0 {
			shown += "\n\n" + projectSkillsShown(m.workspaceRoot)
		}
		m.appendTurn(turn{role: roleAssistant, local: true, verbatim: true, text: shown})
		m.noteQuestionShown()
		m.resizeViewport()
		m.refreshViewport()
		return m, nil
	}
	m.appendTurn(turn{role: roleAssistant, local: true, text: m.answeredLine(msg.req.Action)})
	return m.releaseQuestion(true)
}

// answeredLine says what a y or an n kept, of what the question was about.
func (m chatModel) answeredLine(action string) string {
	_, about := m.askedAbout()
	yes := action == protocol.InstructionsActionTrust
	if m.projectSkillCount() > 0 {
		return skillsAnsweredLine(about, yes) // skills.go
	}
	switch {
	case about == "commands" && yes:
		return "Using this project's commands from now on. /commands lists them; /instructions off stops using them."
	case about == "commands":
		return "This project's commands are not used here. /instructions on uses them."
	case about != protocol.InstructionsFile && yes:
		return "Using " + protocol.InstructionsFile + " and this project's commands from now on. /instructions shows " +
			"the file and /commands the commands; /instructions off stops using them."
	case about != protocol.InstructionsFile:
		return protocol.InstructionsFile + " and this project's commands are not used here. /instructions on uses them."
	case yes:
		return "Using " + protocol.InstructionsFile + " in this project from now on. /instructions shows it; " +
			"/instructions off stops using it."
	}
	return protocol.InstructionsFile + " is not used in this project. /instructions on uses it."
}

// releaseQuestion ends the question: the held question is sent, or put back in
// the box for the user to send again.
func (m chatModel) releaseQuestion(send bool) (tea.Model, tea.Cmd) {
	q := m.instr.asked
	m.instr.asked = nil
	if q == nil {
		return m, nil
	}
	if q.turn != nil && send {
		m.turnTrace = q.turn.trace
		return m.beginTurnNow(q.turn.shown, q.turn.prompt, q.turn.promptKind, q.turn.mode, q.turn.pipeline, q.turn.task)
	}
	text := q.raw
	if q.turn != nil {
		text = q.turn.shown
	}
	m.input.SetValue(text)
	m.input.SetCursor(len(text))
	if send {
		return m.startTurn()
	}
	m.resizeViewport()
	m.refreshViewport()
	return m, m.input.Focus()
}

// viewedInstructions is the file as v and /instructions view show it.
func viewedInstructions(resp protocol.InstructionsResponse) string {
	text := strings.TrimRight(sanitizeText(resp.Text), "\n")
	lead := protocol.InstructionsFile + ", as the model gets it"
	if resp.Truncated {
		lead += " (only its first 32 KB is used)"
	}
	return "── " + lead + " ──\n" + text + "\n── end of " + protocol.InstructionsFile + " ──"
}

// sizeAndLines is "2.1 KB, 54 lines".
func sizeAndLines(bytes int64, lines int) string {
	size := fmt.Sprintf("%d bytes", bytes)
	if bytes >= 1024 {
		size = fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	}
	if lines == 1 {
		return size + ", 1 line"
	}
	return fmt.Sprintf("%s, %d lines", size, lines)
}

// A CHANGE, SAID ONCE.

// handleInstructionsTurn takes the file's state from a question's handshake.
// It arrives on the turn's stream, so every way out asks for the stream's next
// message (fold.go's lesson).
func (m chatModel) handleInstructionsTurn(msg instructionsTurnMsg) (tea.Model, tea.Cmd) {
	if m.streamCh == nil {
		return m, nil // a stray message from an already-abandoned stream
	}
	next := waitForNext(m.streamCh)
	st := msg.state
	m.instr.state = &st
	if !st.Changed && len(st.SkillsChanged) == 0 {
		return m, next
	}
	if st.Changed {
		m.appendTurn(turn{role: roleSystem, text: changedInstructionsLine(st)})
	}
	if len(st.SkillsChanged) > 0 {
		m.appendTurn(turn{role: roleSystem, text: changedSkillsLine(st.SkillsChanged)}) // skills.go
	}
	m.resizeViewport()
	m.refreshViewport()
	return m, tea.Batch(next, submitInstructions(m.clientName, protocol.InstructionsActionSeen, "", whyQuiet))
}

// changedInstructionsLine is the one line a change gets.
func changedInstructionsLine(st protocol.InstructionsState) string {
	delta := "edited"
	switch d := st.Lines - st.LinesSeen; {
	case d == 1:
		delta = "+1 line"
	case d > 1:
		delta = fmt.Sprintf("+%d lines", d)
	case d == -1:
		delta = "−1 line"
	case d < -1:
		delta = fmt.Sprintf("−%d lines", -d)
	}
	return protocol.InstructionsFile + " changed since you last saw it (" + delta + ") — /instructions to read it"
}

// /instructions.

// instructionsCommand is /instructions and its words.
func (m chatModel) instructionsCommand(args string) (tea.Model, tea.Cmd) {
	if !m.instr.supported {
		return m.sayLocally("⚠ " + errDaemonPredatesInstructions.Error())
	}
	word, rest, _ := strings.Cut(strings.TrimSpace(args), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "", "write", "import":
		// The state first: with no file, the panel opens on it.
		return m, submitInstructions(m.clientName, protocol.InstructionsActionState, strings.ToLower(word), whyCommand)
	case "on":
		return m, submitInstructions(m.clientName, protocol.InstructionsActionTrust, "", whyCommand)
	case "off":
		return m, submitInstructions(m.clientName, protocol.InstructionsActionDistrust, "", whyCommand)
	case "view":
		return m, submitInstructions(m.clientName, protocol.InstructionsActionView, "", whyCommand)
	case "add":
		if rest == "" {
			return m.sayLocally("usage: /instructions add <text>   adds one line to " + protocol.InstructionsFile)
		}
		return m, submitInstructions(m.clientName, protocol.InstructionsActionAppend, sanitizeText(rest), whyCommand)
	case "draft":
		return m.beginInstructionsDraft()
	}
	return m.sayLocally(instructionsUsage)
}

// beginInstructionsDraft is d and /instructions draft: a turn in the draft mode,
// which reads the project and proposes MOCHIII.md as an edit to review. It is
// not held for the question: it is about the file, and writes nothing unread.
func (m chatModel) beginInstructionsDraft() (tea.Model, tea.Cmd) {
	return m.beginTurnNow("/instructions draft", instructionsDraftPrompt, "", protocol.InstructionsDraftMode, nil, taskFields{})
}

// handleInstructionsResult takes every answer of the daemon's.
func (m chatModel) handleInstructionsResult(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if msg.why == whySkillAdd {
		return m.skillFetched(msg) // skills.go: a fetch carries no state
	}
	if msg.failure() == "" {
		st := msg.resp.InstructionsState
		m.instr.state = &st
	}
	switch msg.why {
	case whyQuestion:
		return m.answeredQuestion(msg)
	case whyEditor:
		return m.savedFromEditor(msg)
	case whyImport:
		return m.importedIntoEditor(msg)
	case whySkills:
		return m.skillsListed(msg) // skills.go
	case whyQuiet, whyDraft:
		if why := msg.failure(); why != "" {
			return m.sayLocally("⚠ " + why)
		}
		if msg.why == whyDraft {
			return m.sayLocally(protocol.InstructionsFile + " is in use in this project from now on. " + instructionsShareHint)
		}
		return m, nil
	}
	return m.commandAnswered(msg)
}

// commandAnswered says what /instructions did.
func (m chatModel) commandAnswered(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if why := msg.failure(); why != "" {
		return m.sayLocally("⚠ " + why)
	}
	resp := msg.resp
	switch msg.req.Action {
	case protocol.InstructionsActionView:
		return m.sayLocally(viewedInstructions(resp))
	case protocol.InstructionsActionTrust:
		return m.sayLocally("Using " + protocol.InstructionsFile + " in this project from now on.\n\n" + instructionsStatus(resp))
	case protocol.InstructionsActionDistrust:
		return m.sayLocally(protocol.InstructionsFile + " is not used in this project. /instructions on uses it.")
	case protocol.InstructionsActionAppend:
		return m.sayLocally("Added to " + protocol.InstructionsFile + ". " + instructionsStatus(resp) +
			backupLine(resp.BackupDir))
	}
	// The state, which /instructions (and its write and import) asked for.
	switch {
	case !resp.Exists:
		return m.openInstructionsMenu(resp.Importable, msg.req.Text)
	case msg.req.Text == "write" || msg.req.Text == "import":
		return m.sayLocally(protocol.InstructionsFile + " already exists. /instructions add <text> adds a line; " +
			"/instructions draft proposes a new version as a diff.\n\n" + instructionsStatus(resp))
	}
	return m.sayLocally(instructionsStatus(resp))
}

// instructionsStatus is what /instructions says of a file that exists.
func instructionsStatus(resp protocol.InstructionsResponse) string {
	var b strings.Builder
	b.WriteString(protocol.InstructionsFile + " — " + sizeAndLines(resp.Bytes, resp.Lines) + " · ")
	switch {
	case resp.Unreadable != "":
		b.WriteString("⚠ cannot be used: " + sanitizeText(resp.Unreadable))
	case resp.Trusted:
		b.WriteString("in use in this project")
	case resp.Decided:
		b.WriteString("not used here (/instructions on uses it)")
	default:
		b.WriteString("not answered yet: your next question asks whether to use it")
	}
	if resp.Truncated {
		b.WriteString("\nOnly its first 32 KB is used.")
	}
	if preview := strings.TrimRight(sanitizeText(resp.Preview), "\n"); preview != "" {
		b.WriteString("\n\n")
		for _, line := range strings.Split(preview, "\n") {
			b.WriteString("  " + line + "\n")
		}
		if resp.Lines > strings.Count(preview, "\n")+1 {
			b.WriteString("  …\n")
		}
	}
	b.WriteString("\n/instructions view shows all of it · add <text> adds a line · draft redrafts it from the code · " +
		"off stops using it here\n" + instructionsShareHint)
	return b.String()
}

// backupLine says where a write kept what it replaced.
func backupLine(dir string) string {
	if dir == "" {
		return ""
	}
	return "\nbackup: " + sanitizeText(dir) + " (restore with: edits undo)"
}

// THE PANEL AND THE BOX.

// openInstructionsMenu opens the panel for a project with no file, or straight
// on the box when /instructions write or import asked for it.
func (m chatModel) openInstructionsMenu(importable, want string) (tea.Model, tea.Cmd) {
	m.instr.menu = &instructionsMenu{importable: importable}
	switch {
	case want == "write":
		return m.openInstructionsEditor("", "")
	case want == "import" && importable != "":
		return m, submitInstructions(m.clientName, protocol.InstructionsActionImport, "", whyImport)
	case want == "import":
		m.instr.menu.notice = "This project has none of CLAUDE.md, AGENTS.md, .cursorrules or " +
			".github/copilot-instructions.md to start from."
	}
	m.noteQuestionShown()
	m.input.Blur()
	m.fitPanelRows()
	return m, nil
}

// instructionsMenuKey takes a key while the panel is open.
func (m chatModel) instructionsMenuKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		m.instr.menu = nil
		m.fitPanelRows()
		return m, m.input.Focus()
	}
	if !m.mayAnswer(msg, false) {
		return m, nil
	}
	switch msg.String() {
	case "w":
		return m.openInstructionsEditor("", "")
	case "d":
		m.instr.menu = nil
		m.fitPanelRows()
		return m.beginInstructionsDraft()
	case "i":
		if m.instr.menu.importable != "" {
			return m, submitInstructions(m.clientName, protocol.InstructionsActionImport, "", whyImport)
		}
	}
	return m, nil
}

// openInstructionsEditor opens the box, with text in it when it starts from
// another file.
func (m chatModel) openInstructionsEditor(text, from string) (tea.Model, tea.Cmd) {
	box := textarea.New()
	box.ShowLineNumbers = false
	box.MaxHeight = 0 // as long as the file: the daemon bounds it
	box.CharLimit = instructionsEditorMax
	box.Placeholder = "How this project is built and tested, how its code is laid out, what not to change without asking…"
	box.SetValue(text)
	m.instr.menu = nil
	m.instr.editor = &instructionsEditor{box: box, from: from}
	m.sizeInstructionsEditor()
	m.input.Blur()
	m.fitPanelRows()
	return m, m.instr.editor.box.Focus()
}

// sizeInstructionsEditor fits the box to the transcript's place, and reports
// whether it had to (afterUpdate keeps a model only when told it changed).
func (m *chatModel) sizeInstructionsEditor() bool {
	if m.instr.editor == nil {
		return false
	}
	w, h := m.instructionsEditorSize()
	ed := *m.instr.editor
	if ed.box.Width() == w && ed.box.Height() == h {
		return false
	}
	ed.box.SetWidth(w)
	ed.box.SetHeight(h)
	m.instr.editor = &ed
	return true
}

// instructionsEditorSize is the box's size inside the panel.
func (m chatModel) instructionsEditorSize() (w, h int) {
	boxW := min(m.width-2, mcpPanelMaxWidth)
	height := m.viewport.Height
	if m.inline.on {
		height = m.inline.maxHeight
	}
	return max(boxW-6, 20), max(height-2-7, 3) // the border and padding; title, its note, gaps, notice and keys
}

// instructionsEditorKey takes a key while the box is open: ctrl+s saves, esc
// leaves, everything else is the box's.
func (m chatModel) instructionsEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	ed := *m.instr.editor
	if ed.busy {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.instr.editor = nil
		m.fitPanelRows()
		next, _ := m.sayLocally("Nothing was written to " + protocol.InstructionsFile + ".")
		nm := next.(chatModel)
		return nm, nm.input.Focus()
	case "ctrl+s":
		if strings.TrimSpace(ed.box.Value()) == "" {
			ed.notice = "Nothing to save yet."
			m.instr.editor = &ed
			return m, nil
		}
		ed.busy, ed.notice = true, "saving…"
		m.instr.editor = &ed
		return m, submitInstructions(m.clientName, protocol.InstructionsActionWrite, ed.box.Value(), whyEditor)
	}
	var cmd tea.Cmd
	ed.box, cmd = ed.box.Update(msg)
	ed.notice = ""
	m.instr.editor = &ed
	return m, cmd
}

// savedFromEditor is the answer to ctrl+s.
func (m chatModel) savedFromEditor(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if m.instr.editor == nil {
		return m, nil
	}
	if why := msg.failure(); why != "" {
		ed := *m.instr.editor
		ed.busy, ed.notice = false, "⚠ "+why
		m.instr.editor = &ed
		return m, nil
	}
	m.instr.editor = nil
	m.fitPanelRows()
	next, _ := m.sayLocally("Saved " + protocol.InstructionsFile + " (" + sizeAndLines(msg.resp.Bytes, msg.resp.Lines) +
		"). It is in use in this project from now on.\n" + instructionsShareHint + backupLine(msg.resp.BackupDir))
	nm := next.(chatModel)
	return nm, nm.input.Focus()
}

// importedIntoEditor is the answer to i: the other file's text, in the box.
func (m chatModel) importedIntoEditor(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if why := msg.failure(); why != "" {
		if m.instr.menu == nil {
			return m.sayLocally("⚠ " + why)
		}
		menu := *m.instr.menu
		menu.notice = "⚠ " + why
		m.instr.menu = &menu
		return m, nil
	}
	return m.openInstructionsEditor(sanitizeText(msg.resp.Text), sanitizeText(msg.resp.Source))
}

// renderPanel draws what has taken the transcript's place or the prompt's: the
// MCP panel (mcppanel.go), or this file's question, panel and box.
func (m chatModel) renderPanel(transcript, bottomLine, help string) (string, string, string) {
	switch {
	case m.instr.asked != nil:
		_, about := m.askedAbout()
		line := "Use this project's " + about + "?  y yes · v view · n no"
		if m.instr.asked.busy {
			line = "Use this project's " + about + "?  …"
		}
		return transcript, m.promptBox(accentStyle.Render(line)), helpStyle.Render(instructionsQuestionHelp)
	case m.instr.adding.asking():
		return transcript, m.promptBox(accentStyle.Render(m.instr.adding.question())), helpStyle.Render("y adds it · n or esc does not")
	case m.instr.editor != nil:
		return m.renderInstructionsEditor(m.viewport.Width, m.viewport.Height),
			m.promptBox(accentStyle.Render("writing " + protocol.InstructionsFile)), helpStyle.Render("ctrl+s saves it · esc cancels")
	case m.instr.menu != nil:
		return m.renderInstructionsMenu(m.viewport.Width, m.viewport.Height),
			m.promptBox(accentStyle.Render(protocol.InstructionsFile + ": choose in the panel above")), helpStyle.Render("esc closes")
	case m.mcpPanel != nil:
		return m.renderMCPPanel(m.viewport.Width, m.viewport.Height), bottomLine, help
	}
	return transcript, bottomLine, help
}

// handlePanelKey gives a key to what holds the keys: this file's question,
// box or panel, or the MCP panel.
func (m chatModel) handlePanelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case m.instr.asked != nil:
		next, cmd := m.answerInstructionsQuestion(msg)
		return next, cmd, true
	case m.instr.adding.asking():
		next, cmd := m.answerSkillAdd(msg)
		return next, cmd, true
	case m.instr.editor != nil:
		next, cmd := m.instructionsEditorKey(msg)
		return next, cmd, true
	case m.instr.menu != nil:
		next, cmd := m.instructionsMenuKey(msg)
		return next, cmd, true
	}
	return m.handleMCPPanelKey(msg)
}

// renderInstructionsMenu draws the panel for a project with no file.
func (m chatModel) renderInstructionsMenu(width, height int) string {
	menu := m.instr.menu
	boxW := min(width-2, mcpPanelMaxWidth)
	inner := max(boxW-6, 20)
	wrap := lipgloss.NewStyle().Width(inner)
	lines := []string{mcpPanelTitle.Render(protocol.InstructionsFile + " — this project's instructions for Mochiii"), "",
		wrap.Render("There is no " + protocol.InstructionsFile + " here yet. It goes at the project root, and once you " +
			"say yes every question in this project is answered with it."), "",
		"  " + accentStyle.Render("w") + "   write it now",
		"  " + accentStyle.Render("d") + "   draft it from the code, as a diff you review"}
	if menu.importable != "" {
		lines = append(lines, "  "+accentStyle.Render("i")+"   start from "+sanitizeText(menu.importable))
	}
	lines = append(lines, "  "+accentStyle.Render("esc")+" close")
	if menu.notice != "" {
		lines = append(lines, "", wrap.Render(menu.notice))
	}
	lines = append(lines, "", helpStyle.Render(wrap.Render(instructionsShareHint)))
	box := mcpPanelBox.Width(boxW - 2).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

// renderInstructionsEditor draws the box.
func (m chatModel) renderInstructionsEditor(width, height int) string {
	ed := m.instr.editor
	boxW := min(width-2, mcpPanelMaxWidth)
	inner := max(boxW-6, 20)
	lines := []string{mcpPanelTitle.Render("Write " + protocol.InstructionsFile)}
	if ed.from != "" {
		lines = append(lines, mcpPanelLabel.Render(lipgloss.NewStyle().Width(inner).Render(
			"Started from "+ed.from+": change what is not true of this project.")))
	}
	notice := ed.notice
	if notice == "" {
		notice = fmt.Sprintf("%d of %d characters", len([]rune(ed.box.Value())), instructionsEditorMax)
	}
	lines = append(lines, "", ed.box.View(), "", mcpPanelLabel.Render(lipgloss.NewStyle().Width(inner).Render(notice)),
		helpStyle.Render("ctrl+s saves it as "+protocol.InstructionsFile+" at the project root · esc cancels"))
	box := mcpPanelBox.Width(boxW - 2).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

// THE AGENT CANNOT REWRITE ITS OWN INSTRUCTIONS BEHIND THE USER.

// editsInstructions reports whether a prepared edit writes this project's
// MOCHIII.md. Compared resolved, as the edit will be written: a link, a "./"
// or an absolute spelling is the same file.
func editsInstructions(root string, p *editapply.PreparedEdit) bool {
	return p != nil && p.OutsideRoot == "" && root != "" &&
		strings.EqualFold(p.TargetPath, filepath.Join(root, protocol.InstructionsFile))
}

// reviewWarning is the line a review shows above an edit that needs one.
func reviewWarning(root string, p *editapply.PreparedEdit) string {
	switch {
	case p.OutsideRoot != "":
		return "WRITES OUTSIDE THIS PROJECT: " + sanitizeText(p.Block.FilePath)
	case editsInstructions(root, p):
		return "CHANGES THIS PROJECT'S INSTRUCTIONS (" + protocol.InstructionsFile + "): every later question here " +
			"is answered with them. Auto-approve never applies this; only y does."
	}
	return ""
}

// namesInstructions reports whether a tool call's arguments name MOCHIII.md
// anywhere: a path, a command, any value. Decoded first, so an escape cannot
// spell it past this.
func namesInstructions(arguments string) bool {
	var v any
	if err := json.Unmarshal([]byte(arguments), &v); err != nil {
		return strings.Contains(strings.ToLower(arguments), strings.ToLower(protocol.InstructionsFile))
	}
	return valueNamesInstructions(v)
}

func valueNamesInstructions(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.Contains(strings.ToLower(t), strings.ToLower(protocol.InstructionsFile))
	case []any:
		for _, x := range t {
			if valueNamesInstructions(x) {
				return true
			}
		}
	case map[string]any:
		for k, x := range t {
			if valueNamesInstructions(k) || valueNamesInstructions(x) {
				return true
			}
		}
	}
	return false
}

// watchInstructionsReview runs after every message (afterUpdate). It follows an
// edit to MOCHIII.md through a review, and once the user has answered it says
// whether it was applied: a draft the user applied is used from then on (the
// user wrote it, through /instructions), and any other applied edit to a file
// in use is marked seen, so the next question does not call the user's own
// change news. It reports whether it changed m (afterUpdate keeps a model only
// when told it changed).
func (m *chatModel) watchInstructionsReview(cmd *tea.Cmd) bool {
	w := m.instr.review
	onIt := m.state == stateEditReview && m.reviewPrepared != nil && editsInstructions(m.workspaceRoot, m.reviewPrepared)
	if !w.on {
		if !onIt {
			return false
		}
		m.instr.review = instructionsReviewWatch{on: true, index: m.reviewIndex, at: len(m.reviewAppliedPaths),
			path: m.reviewPrepared.Block.FilePath}
		return true
	}
	if m.state == stateEditReview && m.reviewIndex == w.index {
		return false // not answered yet
	}
	m.instr.review = instructionsReviewWatch{}
	applied := len(m.reviewAppliedPaths) > w.at && m.reviewAppliedPaths[w.at] == w.path
	switch {
	case !applied || !m.instr.supported:
	case m.turnMode == protocol.InstructionsDraftMode:
		*cmd = tea.Batch(*cmd, submitInstructions(m.clientName, protocol.InstructionsActionTrust, "", whyDraft))
	case m.instr.state != nil && m.instr.state.Trusted:
		*cmd = tea.Batch(*cmd, submitInstructions(m.clientName, protocol.InstructionsActionSeen, "", whyQuiet))
	}
	if onIt { // the next block is MOCHIII.md too
		m.watchInstructionsReview(cmd)
	}
	return true
}

// instructionsContextLine is /context's line for the file.
func (m chatModel) instructionsContextLine() string {
	st := m.instr.state
	if !m.instr.supported || st == nil || !st.Exists {
		return ""
	}
	line := "\ninstructions: " + protocol.InstructionsFile + ", " + sizeAndLines(st.Bytes, st.Lines) + ", "
	switch {
	case st.Unreadable != "":
		return line + "cannot be used: " + sanitizeText(st.Unreadable)
	case st.Trusted:
		return line + "in use with every question"
	case st.Decided:
		return line + "not used here"
	}
	return line + "not answered yet"
}

// instructionsInitLine is /init's line for the file.
func (m chatModel) instructionsInitLine() string {
	st := m.instr.state
	switch {
	case !m.instr.supported:
		return "Project instructions: " + protocol.InstructionsFile + " needs a newer daemon"
	case st == nil || !st.Exists:
		return "Project instructions: none — /instructions writes " + protocol.InstructionsFile
	case st.Trusted:
		return "Project instructions: " + protocol.InstructionsFile + " (in use) — /instructions"
	}
	return "Project instructions: " + protocol.InstructionsFile + " (not in use) — /instructions"
}
