package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// REWIND: THE CHAT GOES BACK TO BEFORE A QUESTION, AND SO DO THE FILES
// (docs/REWIND.md; protocol/rewind.go for the request).
//
// Everything is done under the chat's lock, and the files under the project's
// as well, in this order:
//
//  1. THE CHAT MUST BE WHERE THE CLIENT SAW IT. The revision the list was given
//     with, and the chosen question's text at that position from the end. Either
//     wrong, and nothing is done: "the chat changed".
//  2. THE FILES, NEWEST CHANGE FIRST. A review's edits through runUndoSession --
//     the code `edits undo` and the undo request use, which never overwrites a
//     file changed since and removes a file the edit made. A delete this chat's
//     agent made since the question before, back from the trash. A move it made,
//     back, only while both ends are as it left them.
//  3. THEN THE CHAT. If putting a file back FAILED (not "left as it is" -- an
//     error), the chat is not cut: what was not put back can still be, from the
//     same list.
//
// Nothing made outside Mochiii's review is undone -- a command's own writes, git,
// an installer. Those are what "left as it is" and the design doc are for.

var errRewindMoved = errors.New("the chat changed since the list was made; open /rewind again")

// summaryAt reports whether rows[i] opens the summary a fold or /compact wrote
// in place of earlier messages (fold.go's isSummaryPair). It is never a
// question to go back to: what it stands for is no longer here to go back into.
func summaryAt(rows []storedRow, i int) bool {
	return i+1 < len(rows) && isSummaryPair(rows[i].Role, rows[i].Content, rows[i+1].Role, rows[i+1].Content)
}

// rewindQuestions lists the questions, newest first.
func rewindQuestions(rows []storedRow) []protocol.RewindQuestion {
	var out []protocol.RewindQuestion
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role != "user" || summaryAt(rows, i) {
			continue
		}
		out = append(out, protocol.RewindQuestion{Text: rows[i].Content, At: rows[i].CreatedAt})
	}
	return out
}

// rewindCut is the index of the drop-th question from the end, or -1.
func rewindCut(rows []storedRow, drop int) int {
	seen := 0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Role != "user" || summaryAt(rows, i) {
			continue
		}
		if seen++; seen == drop {
			return i
		}
	}
	return -1
}

// handleRewind answers HistoryRewind.
func (s *Server) handleRewind(ctx context.Context, req *protocol.RewindRequest) (protocol.HistoryResponse, error) {
	if req == nil {
		return protocol.HistoryResponse{}, errors.New("a rewind request names what to do")
	}
	sc := s.scope(ctx)
	st := s.chatOf(sc)
	st.mu.Lock()
	defer st.mu.Unlock()

	rows, err := s.memory.turnRows(ctx, sc)
	if err != nil {
		return protocol.HistoryResponse{}, err
	}
	rev := s.chatRevisionLocked(ctx, sc)
	folded := s.foldedFor(sc, rows) // what folds took from the chat, when kept (foldkeep.go)
	if req.List {
		qs := append(rewindQuestions(rows), foldedQuestions(folded)...)
		return protocol.HistoryResponse{ChatRevision: rev,
			HistoryExtras: protocol.HistoryExtras{Rewind: &protocol.RewindResult{Questions: qs}}}, nil
	}
	if req.Drop < 1 || (!req.Chat && !req.Files) {
		return protocol.HistoryResponse{}, errors.New("a rewind names a question and what to put back")
	}
	if rev == "" || req.Revision != rev {
		return protocol.HistoryResponse{}, errRewindMoved
	}
	cut := rewindCut(rows, req.Drop)
	back, intoFolded, ok := rewindIntoFolded(rows, folded, cut, req)
	if !ok {
		return protocol.HistoryResponse{}, errRewindMoved
	}
	// Changes made after the exchange before it was stored are this question's
	// and the ones after it. The first question has none before it.
	var since time.Time
	switch {
	case intoFolded && len(back) > 0:
		since, _ = time.Parse(time.RFC3339Nano, back[len(back)-1].CreatedAt)
	case !intoFolded && cut > 0:
		since, _ = time.Parse(time.RFC3339Nano, rows[cut-1].CreatedAt)
	}

	result := &protocol.RewindResult{}
	if req.Files {
		realRoot, err := editapply.ResolveRealWorkspaceRoot(s.workspace)
		if err != nil {
			return protocol.HistoryResponse{}, err
		}
		s.rewindFiles(realRoot, sc, since, req.Sessions, result)
		if result.Stopped != "" {
			s.logger.Printf("rewind: stopped putting files back: %s", result.Stopped)
			return protocol.HistoryResponse{ChatRevision: rev, HistoryExtras: protocol.HistoryExtras{Rewind: result}}, nil
		}
	}
	if req.Chat && intoFolded {
		// Back past a fold: the chat becomes the kept messages before the
		// question, word for word, and the summary goes. Nothing is folded now.
		if err := s.memory.ReplaceWorkspace(ctx, sc, back); err != nil {
			return protocol.HistoryResponse{}, err
		}
		result.Removed = len(rows) - 2 + len(folded) - len(back)
		if note := dropFolded(sc); note != "" {
			s.logger.Print("rewind" + note)
		}
		s.chatReplacedLocked(ctx, sc)
	} else if req.Chat {
		n, err := s.memory.truncateFrom(ctx, sc, rows[cut].ID)
		if err != nil {
			return protocol.HistoryResponse{}, err
		}
		// A saved copy keeps what was cut: the chat now holds fewer turns than
		// its link records, so /history lists it as not saved as it is.
		result.Removed = n
		s.chatReplacedLocked(ctx, sc)
	}
	s.logger.Printf("rewind: %d question(s) back: %d message(s) removed, %d file(s) put back, %d undeleted, %d unmoved, %d left",
		req.Drop, result.Removed, result.Restored, len(result.Undeleted), len(result.Unmoved), len(result.Kept))
	resp, err := s.currentChat(ctx, "")
	if err != nil {
		return protocol.HistoryResponse{}, err
	}
	resp.Rewind = result
	return resp, nil
}

// rewindStep is one change to take back: a review's backup session, a delete,
// or a move.
type rewindStep struct {
	at      time.Time
	session string
	trash   *trashEntry
	move    *moveRecord
}

// rewindFiles takes back, newest first, what changed in the project since
// `since`: the sessions the client named, this chat's deletes, moves and commands.
func (s *Server) rewindFiles(realRoot string, sc chatScope, since time.Time, sessions []string, result *protocol.RewindResult) {
	defer s.lockWorkspace(realRoot)()

	var steps []rewindStep
	for _, dir := range sessions {
		if !isWorkspaceBackupSessionDir(realRoot, dir) {
			result.Kept = append(result.Kept, "the edits backed up as "+filepath.Base(dir)+": their backup is gone, so they stay")
			continue
		}
		steps = append(steps, rewindStep{at: sessionTime(dir), session: dir})
	}
	for _, e := range trashEntries(s.workspace) {
		if e.Surface == string(sc.Surface) && e.Window == sc.Window && e.DeletedAt.After(since) {
			e := e
			steps = append(steps, rewindStep{at: e.DeletedAt, trash: &e})
		}
	}
	for _, r := range moveRecords(s.workspace) {
		if r.Surface == string(sc.Surface) && r.Window == sc.Window && r.At.After(since) {
			r := r
			steps = append(steps, rewindStep{at: r.At, move: &r})
		}
	}
	steps = append(steps, outsideSessions(realRoot, sc, since)...) // commands' changes outside review (outsideundo.go)
	// Newest first. A review comes after the answer whose deletes and moves it
	// follows, so on a tie the review is the newer.
	sort.SliceStable(steps, func(i, j int) bool {
		if !steps[i].at.Equal(steps[j].at) {
			return steps[i].at.After(steps[j].at)
		}
		return steps[i].session != "" && steps[j].session == ""
	})

	for _, step := range steps {
		switch {
		case step.session != "":
			restored, _, guarded, err := runUndoSession(realRoot, step.session, false, strings.NewReader(""), io.Discard, s.logger)
			result.Restored += restored
			for _, g := range guarded {
				result.Kept = append(result.Kept, filepath.ToSlash(g)+": changed since")
			}
			if err != nil {
				result.Stopped = s.socketSafeError(err, realRoot)
				return
			}
		case step.trash != nil:
			if _, err := restoreFromTrash(s.workspace, step.trash.ID); err != nil {
				result.Kept = append(result.Kept, step.trash.Display+": "+s.scrubPaths(err.Error(), realRoot))
				continue
			}
			result.Undeleted = append(result.Undeleted, step.trash.Display)
		case step.move != nil:
			if why := unmove(s.workspace, *step.move); why != "" {
				result.Kept = append(result.Kept, step.move.ToDisplay+": "+s.scrubPaths(why, realRoot))
				continue
			}
			result.Unmoved = append(result.Unmoved, step.move.ToDisplay+" → "+step.move.FromDisplay)
		}
	}
}

// sessionTime is when a backup session was made: its .in-flight marker's time,
// which NewBackupSessionDir writes the moment it makes the folder (to the
// nanosecond, where the folder's name has only the second).
func sessionTime(dir string) time.Time {
	if info, err := os.Stat(filepath.Join(dir, ".in-flight")); err == nil {
		return info.ModTime()
	}
	if info, err := os.Stat(dir); err == nil {
		return info.ModTime()
	}
	return time.Now()
}

// MOVES ARE RECORDED, so a rewind can take one back. A delete has its record in
// the trash beside what it deleted (fileops.go); a move leaves nothing behind
// to hold one, so it gets a small file of its own in the root it moved FROM:
// <root>/.mochiii/moves/<id>.json, kept as long as the trash keeps a delete.

const movesDirName = "moves"

// moveRecord is one move, as kept.
type moveRecord struct {
	ID          string    `json:"id"`
	From        string    `json:"from"` // absolute
	To          string    `json:"to"`   // absolute
	FromDisplay string    `json:"from_display"`
	ToDisplay   string    `json:"to_display"`
	At          time.Time `json:"at"`
	Folder      bool      `json:"folder,omitempty"`
	// Size and ModTime are the moved file as it arrived: a file that no longer
	// matches has been changed since, and is not moved back.
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"mod_time,omitempty"`
	// Surface and Window are the chat whose agent moved it (chatscope.go).
	Surface string `json:"surface,omitempty"`
	Window  string `json:"window,omitempty"`
}

// recordMove writes the record of a move just made. Best effort: a move that
// happened is not undone for want of its record.
func recordMove(from, to opTarget, sc chatScope) {
	info, err := os.Lstat(to.abs)
	if err != nil {
		return
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	rec := moveRecord{
		ID: time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), From: from.abs, To: to.abs,
		FromDisplay: from.display, ToDisplay: to.display, At: time.Now().UTC(), Folder: info.IsDir(),
		Surface: string(sc.Surface), Window: sc.Window,
	}
	if !rec.Folder {
		rec.Size, rec.ModTime = info.Size(), info.ModTime().UTC()
	}
	dir := filepath.Join(from.root, ".mochiii", movesDirName)
	pruneMoves(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, _ := json.MarshalIndent(rec, "", "  ")
	_ = os.WriteFile(filepath.Join(dir, rec.ID+".json"), data, 0o600)
}

// pruneMoves clears records older than trashKeep. Best effort.
func pruneMoves(dir string) {
	entries, err := readDirBounded(dir, maxTrashEntries)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() && time.Since(info.ModTime()) > trashKeep {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// moveRecords is every move recorded in the project and the home folder.
func moveRecords(workspace string) []moveRecord {
	home, _ := editapply.RealHomeDir()
	var out []moveRecord
	for _, root := range []string{workspace, home} {
		if root == "" {
			continue
		}
		dir := filepath.Join(root, ".mochiii", movesDirName)
		entries, _ := readDirBounded(dir, maxTrashEntries)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			data, _, err := readBoundedFile(filepath.Join(dir, e.Name()), 16<<10)
			if err != nil {
				continue
			}
			var r moveRecord
			if json.Unmarshal(data, &r) == nil && r.ID+".json" == e.Name() {
				out = append(out, r)
			}
		}
	}
	return out
}

// unmove moves a recorded move back, and says why not when it does not. Both
// paths are judged again exactly as a move's are (resolveOpPath): a record is a
// file on disk, and it names where to write.
func unmove(workspace string, r moveRecord) string {
	to, err := resolveOpPath(workspace, r.To)
	if err != nil {
		return err.Error()
	}
	from, err := resolveOpPath(workspace, r.From)
	if err != nil {
		return err.Error()
	}
	if !to.exists {
		return "gone since"
	}
	if from.exists {
		return r.FromDisplay + " exists again"
	}
	info, err := os.Lstat(to.abs)
	if err != nil {
		return err.Error()
	}
	if info.IsDir() != r.Folder || (!r.Folder && (info.Size() != r.Size || !info.ModTime().UTC().Equal(r.ModTime))) {
		return "changed since"
	}
	if err := refuseInside(to); err != nil {
		return err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(from.abs), 0o755); err != nil {
		return err.Error()
	}
	if err := os.Rename(to.abs, from.abs); err != nil {
		return fmt.Sprintf("moving it back: %v", err)
	}
	_ = os.Remove(filepath.Join(from.root, ".mochiii", movesDirName, r.ID+".json"))
	return ""
}

// rewindIntoFolded finds the chosen question when it is one a fold took away
// (foldkeep.go), and the chat a rewind to before it leaves: back, the kept
// messages before it. The first question after the summary counts too -- the
// chat before it is every kept message, without the summary. intoFolded is
// false for a question in the chat as it is, which rewinds as it always has.
// ok is false when the question is not where the client saw it.
func rewindIntoFolded(rows []storedRow, folded []storedTurn, cut int, req *protocol.RewindRequest) (back []storedTurn, intoFolded, ok bool) {
	switch {
	case cut >= 0 && rows[cut].Content != req.Question:
		return nil, false, false
	case cut >= 0 && (folded == nil || cut != 2):
		return nil, false, true
	case cut == 2:
		return folded, true, true
	case folded == nil:
		return nil, false, false
	}
	fc := foldedCut(folded, req.Drop-len(rewindQuestions(rows)))
	if fc < 0 || folded[fc].Content != req.Question {
		return nil, false, false
	}
	return folded[:fc], true, true
}
