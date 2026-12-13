package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mochiii/protocol"

	tea "github.com/charmbracelet/bubbletea"
)

// /history: THE CHATS THE USER CHOSE TO SAVE, so work left half done can be
// found and picked up again. Nothing is saved unless the user asks -- that
// keeps disk use their choice -- and ctrl+n warns before discarding a chat
// that is not saved (handleCtrlN). The daemon keeps them (daemon/chatarchive.go:
// gzipped, one file per chat, under ~/.local/state/mochiii/history, bounded);
// this file only asks for them and draws them.
//
//	/history              list: the current chat, then saved ones, newest first
//	/save [name]          save the current chat; again later updates that copy
//	/resume <n>           make saved chat n the current one (its copy stays)
//	/resume               the list, since there is nothing to resume without one
//	/history <n>          read saved chat n
//	/history delete <n>   delete saved chat n
//	/history save [name]  \ the first two, by their older names
//	/history resume <n>   /
//
// <n> IS THE CHAT'S NUMBER IN THE LIST, OR ITS NAME (chatIDFor).
//
// EVERYTHING HERE IS A roleSystem NOTE, never an assistant turn. buildHistory
// sends user and assistant turns to the model with the next prompt; a list of
// old chats, or an old chat read back, must not ride along into this one.

const (
	// maxHistoryRows bounds how many saved chats a list shows.
	maxHistoryRows = 20
	// historyAnswerRunes clips each answer when a saved chat is read back;
	// prompts are shown whole, since they are what the user is looking for.
	historyAnswerRunes = 600
)

const historyUsage = "usage: /save [name] · /resume <n> · /history · /history <n> · /history delete <n>\n" +
	"<n> is the chat's number in /history, or its name"

// noChatNamed opens the answer to a name no saved chat has. A constant because
// handleHistoryCommand looks for it: a word that is not a chat is as likely a
// mistyped subcommand, and gets the usage with the answer.
const noChatNamed = "no saved chat named "

func (m chatModel) handleHistoryCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(args)
	var note string
	switch {
	case len(fields) == 0 || (len(fields) == 1 && fields[0] == "list"):
		note = m.listChats()
	case fields[0] == "save":
		if m.state == stateSending || m.state == stateStreaming {
			note = "wait for this turn to finish (or press esc), then save the chat"
			break
		}
		note = m.saveChat(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(args), "save")))
	case fields[0] == "resume" || fields[0] == "delete":
		// EVERYTHING AFTER THE VERB IS THE CHAT: its number, or its name, and a
		// name may be several words ("/resume nvidia setup"). This arm
		// used to require exactly two words, so a two-word name fell through to
		// the usage line.
		which := strings.Join(fields[1:], " ")
		switch {
		case which == "" && fields[0] == "resume":
			// A bare /resume has one useful answer: what there is to resume.
			note = m.listChats()
		case which == "":
			note = "usage: /history delete <n> -- the chat's number in /history, or its name"
		case m.state == stateSending || m.state == stateStreaming:
			note = "wait for this turn to finish (or press esc), then " + fields[0] + " a chat"
		case fields[0] == "resume":
			return m.resumeChat(which)
		default:
			note = m.deleteChat(which)
		}
	default:
		note = m.showChat(strings.Join(fields, " "))
		if strings.HasPrefix(note, noChatNamed) {
			note += "\n" + historyUsage
		}
	}
	m.appendTurn(turn{role: roleSystem, text: note})
	m.resizeViewport()
	m.refreshViewport()
	return m, nil
}

// listChats asks for the list, remembers which id each number stands for, and
// renders it.
func (m *chatModel) listChats() string {
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryList, Workspace: m.workspaceRoot, Spec: m.activeSpec,
	})
	if err != nil {
		return "history: " + err.Error()
	}
	m.chatIDs = m.chatIDs[:0]
	var b strings.Builder
	saved := 0
	for _, e := range resp.Entries {
		if !e.Current {
			saved++
		}
	}
	if saved == 0 {
		b.WriteString("no saved chats in this project yet -- /save [name] keeps the current chat")
	} else {
		b.WriteString("saved chats -- /resume <n> continues one, /history <n> reads it (<n>: its number or name):")
	}
	now := time.Now()
	shown := 0
	number := map[string]int{} // saved chat id -> the number this list gives it
	for _, e := range resp.Entries {
		if !e.Current && len(number) < maxHistoryRows {
			number[e.ID] = len(number) + 1
		}
	}
	for _, e := range resp.Entries {
		label := "*" // the current chat, marked the way /model marks the current tier
		if !e.Current {
			if shown == maxHistoryRows {
				fmt.Fprintf(&b, "\n  … and %d older (the oldest are dropped past 50)", saved-shown)
				break
			}
			shown++
			m.chatIDs = append(m.chatIDs, e.ID)
			label = strconv.Itoa(shown)
		}
		fmt.Fprintf(&b, "\n  %-4s %-10s %3d turns  %q", label, chatWhen(e, now), e.Turns, e.Title)
		if e.Current {
			b.WriteString("  " + currentChatState(e, number))
		}
		// On a line of their own: beside the title they wrap mid-phrase in a
		// narrow terminal, and they are the part of the row being looked for.
		if marks := chatMarkers(e); marks != "" {
			b.WriteString("\n       ⚠ " + marks)
		}
		if e.LastPrompt != "" && e.LastPrompt != e.Title {
			fmt.Fprintf(&b, "\n       last: %q", e.LastPrompt)
		}
	}
	return b.String()
}

// currentChatState says whether the chat on screen is kept: saved, saved with
// newer turns since, or not saved at all.
func currentChatState(e protocol.HistoryEntry, number map[string]int) string {
	switch {
	case e.SavedAs != "" && !e.Unsaved:
		if n, ok := number[e.SavedAs]; ok {
			return fmt.Sprintf("(saved as %d)", n)
		}
		return "(saved)"
	case e.SavedAs != "":
		return "(changed since saved -- /save updates it)"
	}
	return "(not saved -- /save keeps it)"
}

// saveChat saves the chat on screen, or updates its saved copy.
func (m *chatModel) saveChat(name string) string {
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistorySave, Workspace: m.workspaceRoot, Spec: m.activeSpec, Name: name,
		HistoryRequestExtras: m.foldedForSave(), // what a fold summarised, as this screen has it (fold.go)
	})
	if err != nil {
		return "history: " + err.Error()
	}
	m.chatIDs = nil // the list's numbers move with a new or updated save
	msg := "saved"
	if e := resp.Entry; e != nil {
		msg = fmt.Sprintf("saved %q (%d turns) -- /history lists it; /save again later updates it", e.Title, e.Turns)
		if name != "" {
			msg = fmt.Sprintf("saved %q (%d turns) -- /resume %s continues it later; /save again updates it",
				e.Title, e.Turns, e.Title)
		}
	}
	if resp.Pruned > 0 {
		msg += fmt.Sprintf("\n(the oldest %d saved chat(s) were removed to keep history within its size limit)", resp.Pruned)
	}
	if note := m.savedFromScreenNote(resp); note != "" {
		msg += "\n(" + note + ")"
	}
	return msg
}

// continuedChatNote is the line a launch opens on when it is CONTINUING a chat:
// when the chat began, how much of it there is, how much of that is on screen,
// and whether it is saved. "" when there is nothing to say (no chat, or no
// daemon that can be asked).
//
// WHY IT IS SAID AT ALL. A launch shows the last few turns of the stored chat
// and, until 2026-10-11, nothing else -- so a chat that had been going for
// eleven days looked like the dozen turns on screen, and /save then wrote 116.
// Nothing was hidden on purpose; the number simply had no place it was shown
// before the moment it was too late to matter.
//
// SINCE 2026-11-14 A LAUNCH STARTS A NEW CHAT (freshchat.go), so this line is
// now said only when the daemon could not erase the old one: the user then has
// to be able to see that a chat is still open, and how much of it.
func (m *chatModel) continuedChatNote(shown int, now time.Time) string {
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryList, Workspace: m.workspaceRoot, Spec: m.activeSpec,
	})
	if err != nil {
		return ""
	}
	for _, e := range resp.Entries {
		if e.Current {
			return formatContinuedChat(e, shown, now)
		}
	}
	return ""
}

func formatContinuedChat(e protocol.HistoryEntry, shown int, now time.Time) string {
	var b strings.Builder
	b.WriteString("continuing your chat")
	if since := chatStarted(e.Started, now); since != "" {
		b.WriteString(" from " + since)
	}
	fmt.Fprintf(&b, ": %d turns", e.Turns)
	if shown < e.Turns {
		fmt.Fprintf(&b, ", the last %d shown", shown)
	}
	b.WriteString("\n/clear starts a new chat")
	switch {
	case e.SavedAs != "" && !e.Unsaved:
		b.WriteString(" · this one is saved")
	case e.SavedAs != "":
		b.WriteString(" · this one has changed since it was saved -- /save updates it")
	default:
		b.WriteString(" · this one is not saved -- /save keeps it")
	}
	return b.String()
}

// chatStarted is the day a chat began, as a launch says it: "earlier today",
// "yesterday", or the date. "" when the daemon's time is not a time.
func chatStarted(started string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, started)
	if err != nil {
		return ""
	}
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, x.Location()) }
	switch days := int(day(now).Sub(day(t)).Hours()/24 + 0.5); {
	case days <= 0:
		return "earlier today"
	case days == 1:
		return "yesterday"
	case t.Year() != now.Year():
		return t.Format("2 Jan 2006")
	}
	return t.Format("2 Jan")
}

// currentChatUnsaved asks the daemon whether the chat on screen holds anything
// its saved copy does not. When the daemon cannot say, a chat with any question
// in it counts as unsaved: warning once too often costs a keypress, warning
// once too few costs the chat.
func (m *chatModel) currentChatUnsaved() bool {
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryList, Workspace: m.workspaceRoot, Spec: m.activeSpec,
	})
	if err == nil {
		for _, e := range resp.Entries {
			if e.Current {
				return e.Unsaved
			}
		}
		return false
	}
	for _, t := range m.turns {
		if t.role == roleUser {
			return true
		}
	}
	return false
}

// chatIDFor turns what the user typed into one saved chat: the NUMBER it had in
// the list they saw, or its NAME. With no list seen yet, one is fetched
// silently.
//
// A NAME, BECAUSE THE NAME IS WHAT THE USER HAS. `/save test1` followed by
// `/history resume test1` was answered with the bare usage line, and again on
// each retry: nothing said the word wanted was "1" (FOUND 2026-10-05, on the
// owner's first save). The name was the one thing they had just been asked to
// choose.
//
// A number that is a row of the list still means that row, so every command
// typed from a list keeps meaning what it meant. A number that is no row is
// tried as a name before it is refused -- a chat can be called "2026".
//
// wholeName is for delete: see chatIDNamed.
func (m *chatModel) chatIDFor(arg string, wholeName bool) (string, string) {
	arg = strings.TrimSpace(arg)
	n, err := strconv.Atoi(arg)
	if err != nil {
		return m.chatIDNamed(arg, wholeName)
	}
	if n < 1 {
		return "", historyUsage
	}
	if len(m.chatIDs) == 0 {
		_ = m.listChats() // only for the numbering; an error shows up as "no chat n" below
	}
	if n <= len(m.chatIDs) {
		return m.chatIDs[n-1], ""
	}
	if id, _ := m.chatIDNamed(arg, true); id != "" {
		return id, ""
	}
	return "", fmt.Sprintf("there is no saved chat %d -- /history lists them", n)
}

// chatNameKey is a chat's name as it is compared: case and spacing do not
// count, and neither does a pair of quotes, since the list shows names quoted
// and a name copied from it arrives with them.
func chatNameKey(name string) string {
	name = strings.TrimSpace(name)
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		name = name[1 : len(name)-1]
	}
	return strings.Join(strings.Fields(strings.ToLower(name)), " ")
}

// chatIDNamed finds the saved chat called name. The list is asked for afresh,
// and ALL of it is searched -- a name reaches a chat older than the rows a list
// shows, which a number cannot.
//
// The whole name always matches. The START of one matches too when it can mean
// only one chat: an unnamed chat is called by its first prompt, and nobody
// should have to type eighty characters of it. Except for delete (wholeName):
// that one is not undone, so it is never done on part of a name.
//
// Two chats CAN share a name -- saving again updates a chat's own copy, but
// nothing stops a second chat being given the first one's name. Then neither is
// chosen: both are shown with their numbers, and the number is what decides.
func (m *chatModel) chatIDNamed(name string, wholeName bool) (string, string) {
	want := chatNameKey(name)
	if want == "" {
		return "", historyUsage
	}
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryList, Workspace: m.workspaceRoot, Spec: m.activeSpec,
	})
	if err != nil {
		return "", "history: " + err.Error()
	}
	var saved, whole, starts []protocol.HistoryEntry
	for _, e := range resp.Entries {
		if e.Current {
			continue
		}
		saved = append(saved, e)
		switch key := chatNameKey(e.Title); {
		case key == want:
			whole = append(whole, e)
		case strings.HasPrefix(key, want):
			starts = append(starts, e)
		}
	}
	matches := whole
	if len(matches) == 0 && !wholeName {
		matches = starts
	}
	switch {
	case len(matches) == 1:
		return matches[0].ID, ""
	case len(matches) > 1:
		// The rows below carry numbers, so they are the list the next command
		// is typed from: the numbering is taken from them, as a list's is.
		m.chatIDs = m.chatIDs[:0]
		for _, e := range saved {
			if len(m.chatIDs) == maxHistoryRows {
				break
			}
			m.chatIDs = append(m.chatIDs, e.ID)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d saved chats match %q -- use the number:", len(matches), name)
		now := time.Now()
		for _, e := range matches {
			label := "-" // older than the rows a list numbers
			for i, id := range m.chatIDs {
				if id == e.ID {
					label = strconv.Itoa(i + 1)
				}
			}
			fmt.Fprintf(&b, "\n  %-4s %-10s %3d turns  %q", label, chatWhen(e, now), e.Turns, e.Title)
		}
		return "", b.String()
	case len(saved) == 0:
		return "", "no saved chats in this project yet -- /save [name] keeps the current chat"
	case wholeName && len(starts) > 0:
		return "", fmt.Sprintf("%s%q -- delete takes the whole name, or the number; did you mean %q?",
			noChatNamed, name, starts[0].Title)
	}
	return "", fmt.Sprintf("%s%q -- /history lists them", noChatNamed, name)
}

// chatLabel is how a note refers to the chat the user named: a number as they
// typed it, a name in quotes.
func chatLabel(arg string) string {
	if _, err := strconv.Atoi(strings.TrimSpace(arg)); err == nil {
		return strings.TrimSpace(arg)
	}
	return strconv.Quote(strings.TrimSpace(arg))
}

func (m *chatModel) showChat(arg string) string {
	id, problem := m.chatIDFor(arg, false)
	if problem != "" {
		return problem
	}
	resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryShow, Workspace: m.workspaceRoot, ID: id,
	})
	if err != nil {
		return "history: " + err.Error()
	}
	var b strings.Builder
	if e := resp.Entry; e != nil {
		fmt.Fprintf(&b, "saved chat %s -- %q, %d turns, %s", chatLabel(arg), e.Title, e.Turns, chatWhen(*e, time.Now()))
		if marks := chatMarkers(*e); marks != "" {
			b.WriteString("  ⚠ " + marks)
		}
	}
	for _, t := range resp.Turns {
		switch t.Role {
		case "user":
			b.WriteString("\n\n› " + t.Content)
		case "assistant":
			b.WriteString("\n\n" + clipRunes(t.Content, historyAnswerRunes))
		}
	}
	fmt.Fprintf(&b, "\n\n(/resume %s to continue it)", arg)
	return b.String()
}

// resumeChat makes a saved chat the current one: the screen shows it, ↑↓
// recalls its prompts, and its spec is active again if it still exists. Its
// saved copy stays; /save later updates it. The chat on screen is
// REPLACED, so when it is not saved the first resume only says so -- the same
// command again goes ahead, as a second ctrl+n does.
func (m chatModel) resumeChat(arg string) (tea.Model, tea.Cmd) {
	id, problem := m.chatIDFor(arg, false)
	if problem == "" && m.resumeArmed != id && m.currentChatUnsaved() {
		m.resumeArmed = id
		problem = "the chat on screen is not saved -- /save keeps it; " +
			"/resume " + arg + " again replaces it"
	}
	if problem == "" {
		m.resumeArmed = ""
		resp, err := sendHistory(m.clientName, protocol.HistoryRequest{
			Action: protocol.HistoryResume, Workspace: m.workspaceRoot, ID: id, Spec: m.activeSpec,
		})
		if err != nil {
			problem = "history: " + err.Error()
		} else {
			m.chatIDs = nil             // every number has moved
			m.chatUsage = usageTotals{} // a different chat; the session's total carries on
			m.stopsInChat = 0
			m.turns = turnsFromProtocol(resp.Turns)
			renewConversation() // a server kept running for the chat on screen stays with it (conversation.go)
			// The resumed chat IS the shared chat now, as of this revision.
			m.chatRev, m.chatQuiet = resp.ChatRevision, false
			m.promptHistory = promptsFrom(resp.Turns)
			m.historyIdx, m.historyDraft = -1, ""
			m.lastGrounding, m.lastRedactions, m.lastDegraded = nil, nil, nil
			m.lastProvider, m.lastHistoryTruncated, m.fold = "", false, nil
			m.appendTurn(turn{role: roleSystem, text: m.resumedNote(resp.Entry, resp.Turns)})
			m.resizeViewport()
			m.refreshViewport()
			return m, nil
		}
	}
	m.appendTurn(turn{role: roleSystem, text: problem})
	m.resizeViewport()
	m.refreshViewport()
	return m, nil
}

// resumedNote says where the chat left off, and restores its spec.
func (m *chatModel) resumedNote(e *protocol.HistoryEntry, turns []protocol.Turn) string {
	if e == nil {
		return fmt.Sprintf("resumed a saved chat (%d turns)", len(turns))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "resumed %q (%d turns) -- /save updates its saved copy", e.Title, e.Turns)
	if e.LastPrompt != "" {
		fmt.Fprintf(&b, "\nyou left off at: %q", e.LastPrompt)
	}
	if e.Incomplete != "" {
		b.WriteString("\n⚠ its last answer did not finish (" + incompleteReason(e.Incomplete) + ") -- ask it to continue")
	}
	if e.Spec != "" {
		if _, err := os.Stat(filepath.Join(m.workspaceRoot, filepath.FromSlash(e.Spec))); err == nil && isSpecPath(e.Spec) {
			m.activateSpec(e.Spec)
			b.WriteString("\nactive spec: " + e.Spec)
			if e.SpecTotal > 0 {
				fmt.Fprintf(&b, " (%d of %d criteria still open)", e.SpecOpen, e.SpecTotal)
			}
		} else {
			b.WriteString("\nits spec " + e.Spec + " no longer exists")
		}
	}
	return b.String()
}

func (m *chatModel) deleteChat(arg string) string {
	id, problem := m.chatIDFor(arg, true)
	if problem != "" {
		return problem
	}
	if _, err := sendHistory(m.clientName, protocol.HistoryRequest{
		Action: protocol.HistoryDelete, Workspace: m.workspaceRoot, ID: id,
	}); err != nil {
		return "history: " + err.Error()
	}
	m.chatIDs = nil // every later number has moved
	return "deleted saved chat " + chatLabel(arg)
}

// chatMarkers says why a chat looks HALF DONE: its last answer did not finish,
// or its spec still has open criteria.
func chatMarkers(e protocol.HistoryEntry) string {
	var marks []string
	if e.Incomplete != "" {
		marks = append(marks, incompleteReason(e.Incomplete))
	}
	if e.Spec != "" && e.SpecOpen > 0 {
		marks = append(marks, fmt.Sprintf("spec %s: %d of %d open", e.Spec, e.SpecOpen, e.SpecTotal))
	}
	return strings.Join(marks, " · ")
}

// incompleteReason words an IncompleteInfo reason for a list.
func incompleteReason(reason string) string {
	switch reason {
	case protocol.IncompleteUserCancelled:
		return "you stopped it mid-turn"
	case protocol.IncompleteAgentBudget:
		return "it hit a turn limit"
	case protocol.IncompleteLength:
		return "the answer was cut off"
	case protocol.IncompleteBudgetExceeded:
		return "it hit the spending cap"
	case protocol.IncompleteProviderError:
		return "the provider failed mid-answer"
	case protocol.IncompleteContentFilter:
		return "a content filter stopped it"
	}
	return "it did not finish"
}

// chatWhen is how long ago a chat ended; the current chat is "now".
func chatWhen(e protocol.HistoryEntry, now time.Time) string {
	if e.Current {
		return "now"
	}
	t, err := time.Parse(time.RFC3339, e.Ended)
	if err != nil {
		return "?"
	}
	switch d := now.Sub(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
	return t.Local().Format("Jan 2")
}
