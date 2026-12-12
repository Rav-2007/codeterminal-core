package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mochiii/editapply"
)

// UNDOING WHAT A COMMAND CHANGED OUTSIDE REVIEW (docs/REWIND.md).
//
// A git command that writes, and a package installer, run in the user's real
// project (runplace.go), and what they change there was named but could not be
// taken back: nothing kept the old contents. Now, before one runs, the
// project's files -- the ones projectStates compares, so not .gitignored files,
// not .git or .mochiii, not the linked folders an installer is meant to change
// (node_modules, .venv, vendor) -- are copied aside, under the project's
// .mochiii. After it, what it changed is kept, and the rest of the copy goes:
//
//   - a file it changed or created goes into a backup session of its own,
//     shaped as a review's (before/ and after/, a created file in the
//     created-files record), with command.json naming the chat;
//   - a file it deleted goes into Mochiii's trash, as the delete tool's do,
//     with the chat.
//
// THE DAEMON'S REWIND FINDS BOTH BY ITSELF (rewindFiles): the chat's trash
// entries already, and the sessions by their command.json, by time, as it
// finds the chat's moves. So /undo and /rewind put these files back too, with
// no client change, guarded as always: a file changed since is left and named.
//
// NOT KEPT, and said so in the turn's record: git's own state (commits,
// branches, the stash -- `git reflog` has those), anything outside the project
// (an installer's global packages), files in the linked folders, and a project
// past outsideSnapMaxFiles or outsideSnapMaxBytes, where no copy is made.

// The bounds of the copy: past them none is made. Variables for the tests.
var (
	outsideSnapMaxFiles       = 20_000
	outsideSnapMaxBytes int64 = 256 << 20
)

const (
	// outsideRecordName is the file in a backup session that says a command
	// made it, and for which chat.
	outsideRecordName = "command.json"
	// outsideSnapDirName is where the copies wait, under the project's .mochiii.
	outsideSnapDirName = "snapshots"
	// outsideSnapStale is how old a copy must be before a later one removes it
	// as left behind by a daemon that stopped mid-command.
	outsideSnapStale = 6 * time.Hour
)

// outsideRecord is command.json.
type outsideRecord struct {
	Command string    `json:"command"`
	At      time.Time `json:"at"`
	Surface string    `json:"surface,omitempty"`
	Window  string    `json:"window,omitempty"`
}

// outsideUndo is what the turn's record says about /undo for the files
// commands changed in the real project.
type outsideUndo struct {
	kept    int    // files kept for /undo
	git     bool   // a git command was among them: its history is not undone
	notKept string // why a command's changes were not kept, "" when all were
}

// outsideSnapshot is one command's copy of the project, taken before it ran.
type outsideSnapshot struct {
	root, dir string
	states    map[string]stagedState
	sc        chatScope
	git       bool
}

// keepsOutside reports whether a command line gets a copy taken first: the
// two kinds that run in the real project whatever the turn has.
func keepsOutside(command string) bool {
	k := classifyLine(command)
	return k == lineGitWrite || k == lineInstall
}

// snapshotProject copies the files of states aside. It returns nil, and why,
// when it does not.
func snapshotProject(root string, states map[string]stagedState, complete bool, sc chatScope, command string) (*outsideSnapshot, string) {
	if root == "" {
		return nil, "the project folder could not be found"
	}
	if !complete || len(states) > outsideSnapMaxFiles {
		return nil, fmt.Sprintf("the project has more than %d files, so no copy was made", outsideSnapMaxFiles)
	}
	var total int64
	for _, st := range states {
		total += st.size
	}
	if total > outsideSnapMaxBytes {
		return nil, fmt.Sprintf("the project's files come to more than %d MB, so no copy was made", outsideSnapMaxBytes>>20)
	}
	base := filepath.Join(root, ".mochiii", outsideSnapDirName)
	sweepSnapshots(base)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, "no copy could be made"
	}
	dir, err := os.MkdirTemp(base, "cmd-")
	if err != nil {
		return nil, "no copy could be made"
	}
	for rel, st := range states {
		dst := filepath.Join(dir, rel)
		if info, err := os.Lstat(filepath.Join(root, rel)); err != nil || !info.Mode().IsRegular() {
			continue // gone, or a link now: never read through one; keep says it is not kept
		}
		err := os.MkdirAll(filepath.Dir(dst), 0o700)
		if err == nil {
			err = copyRegularFile(filepath.Join(root, rel), dst, st.mode.Perm())
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = os.RemoveAll(dir)
			return nil, "no copy could be made (" + filepath.ToSlash(rel) + " could not be read)"
		}
	}
	return &outsideSnapshot{root: root, dir: dir, states: states, sc: sc, git: classifyLine(command) == lineGitWrite}, ""
}

// discard removes the copy. nil-safe.
func (o *outsideSnapshot) discard() {
	if o != nil {
		_ = os.RemoveAll(o.dir)
	}
}

// keep keeps, of the copy, what the command changed -- the files of changed,
// as statesChanged found them -- and removes the rest. It returns how many
// files /undo can put back, and why any could not be kept.
func (o *outsideSnapshot) keep(changed []string, command string) (kept int, why string) {
	defer o.discard()
	var session string
	var created []string
	var afterBytes int64
	sessionFor := func() (string, error) {
		if session != "" {
			return session, nil
		}
		dir, err := editapply.NewBackupSessionDir(o.root)
		if err != nil {
			return "", err
		}
		rec, _ := json.Marshal(outsideRecord{Command: truncateForClient(strings.Join(strings.Fields(command), " "), 200),
			At: time.Now().UTC(), Surface: string(o.sc.Surface), Window: o.sc.Window})
		if err := os.WriteFile(filepath.Join(dir, outsideRecordName), rec, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
		_ = editapply.PinBackupSession(dir, o.sc.Window) // a window id or nothing: the .in-flight lock holds it 2h anyway
		session = dir
		return dir, nil
	}
	var notKept []string
	for _, rel := range changed {
		was, had := o.states[rel]
		cur := filepath.Join(o.root, rel)
		info, statErr := os.Lstat(cur)
		snap := filepath.Join(o.dir, rel)
		switch {
		case had && errors.Is(statErr, fs.ErrNotExist):
			if err := trashFromSnapshot(o.root, rel, snap, o.sc); err != nil {
				notKept = append(notKept, filepath.ToSlash(rel))
				continue
			}
			kept++
		case statErr == nil && info.Mode().IsRegular():
			if afterBytes += info.Size(); afterBytes > outsideSnapMaxBytes {
				notKept = append(notKept, filepath.ToSlash(rel))
				continue
			}
			dir, err := sessionFor()
			if err == nil {
				err = keepInSession(dir, rel, cur, snap, had, was.mode.Perm())
			}
			if err != nil {
				notKept = append(notKept, filepath.ToSlash(rel))
				continue
			}
			if !had {
				created = append(created, rel)
			}
			kept++
		default:
			notKept = append(notKept, filepath.ToSlash(rel)) // now a folder, a link: not a file to put back
		}
	}
	if session != "" && len(created) > 0 {
		if err := editapply.RecordCreatedFiles(session, created); err != nil {
			// Without the record, undo would leave an empty file where a
			// created one was: better nothing of the session than that.
			_ = os.RemoveAll(session)
			return 0, "the record of what the command created could not be written"
		}
	}
	if len(notKept) > 0 {
		why = strings.Join(firstN(notKept, 5), ", ")
	}
	return kept, why
}

// keepInSession puts one changed file into the session: its content before the
// command (empty for a created file) in before/, and now in after/, which
// undo's guard compares with what is there when it runs.
func keepInSession(session, rel, cur, snap string, had bool, perm os.FileMode) error {
	before := filepath.Join(session, "before", rel)
	after := filepath.Join(session, "after", rel)
	for _, d := range []string{filepath.Dir(before), filepath.Dir(after)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if had {
		if err := os.Rename(snap, before); err != nil {
			return err
		}
	} else if err := os.WriteFile(before, nil, 0o600); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o644
	}
	return copyRegularFile(cur, after, perm)
}

// trashFromSnapshot puts a file the command deleted into Mochiii's trash, from
// the copy, as the delete tool would have: a rewind puts it back if its place
// is still free.
func trashFromSnapshot(root, rel, snap string, sc chatScope) error {
	trash := filepath.Join(root, ".mochiii", trashDirName)
	pruneTrash(trash)
	entry := trashEntry{ID: newTrashID(), Original: filepath.Join(root, rel), Display: filepath.ToSlash(rel),
		DeletedAt: time.Now().UTC(), Surface: string(sc.Surface), Window: sc.Window}
	dir := filepath.Join(trash, entry.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	meta, _ := json.MarshalIndent(entry, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "entry.json"), meta, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if err := os.Rename(snap, filepath.Join(dir, "item")); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

// sweepSnapshots removes copies a daemon that stopped mid-command left behind.
func sweepSnapshots(base string) {
	entries, err := readDirBounded(base, maxTrashEntries)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && time.Since(info.ModTime()) > outsideSnapStale {
			_ = os.RemoveAll(filepath.Join(base, e.Name()))
		}
	}
}

// outsideSessions are the backup sessions commands of this chat made after
// since, for rewindFiles.
func outsideSessions(realRoot string, sc chatScope, since time.Time) []rewindStep {
	backups := filepath.Join(realRoot, ".mochiii", "backups")
	entries, err := readDirBounded(backups, maxTrashEntries)
	if err != nil {
		return nil
	}
	var steps []rewindStep
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(backups, e.Name())
		data, _, err := readBoundedFile(filepath.Join(dir, outsideRecordName), 16<<10)
		if err != nil {
			continue
		}
		var rec outsideRecord
		if json.Unmarshal(data, &rec) != nil || rec.Surface != string(sc.Surface) || rec.Window != sc.Window || !rec.At.After(since) {
			continue
		}
		steps = append(steps, rewindStep{at: rec.At, session: dir})
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].at.After(steps[j].at) })
	return steps
}

// noteOutsideUndo records what keep did, for the turn's record. nil-safe.
func (p *proposalSink) noteOutsideUndo(o *outsideSnapshot, kept int, why string) {
	if p == nil {
		return
	}
	p.outsideUndo.kept += kept
	p.outsideUndo.git = p.outsideUndo.git || (o != nil && o.git && kept > 0)
	if why != "" && p.outsideUndo.notKept == "" {
		p.outsideUndo.notKept = why
	}
}

// outsideUndoSaid is the turn record's sentences on putting the outside-review
// files back, "" when no command changed any. nil-safe.
func (p *proposalSink) outsideUndoSaid() string {
	if p == nil || len(p.outsideReview) == 0 {
		return ""
	}
	var said []string
	if p.outsideUndo.kept > 0 {
		s := "/undo or /rewind puts them back"
		if p.outsideUndo.notKept != "" {
			s = "/undo or /rewind puts back the rest"
		}
		if p.outsideUndo.git {
			s += " (not git's commits or branches: git reflog has those)"
		}
		said = append(said, s+".")
	}
	if p.outsideUndo.notKept != "" {
		said = append(said, "Not kept for /undo: "+p.outsideUndo.notKept+".")
	}
	return strings.Join(said, " ")
}

// snapshotFor takes the copy before a command that gets one (keepsOutside).
// noCopy says why a command that gets one did not.
func (s *Server) snapshotFor(ctx context.Context, root string, before map[string]stagedState, complete bool, command string) (snap *outsideSnapshot, noCopy string) {
	if !keepsOutside(command) {
		return nil, ""
	}
	return snapshotProject(root, before, complete, s.scope(ctx), command)
}

// afterOutside names what a command changed in the real project
// (noteOutsideReview, whose note to the model it returns) and keeps it for
// /undo when a copy was taken first; the copy goes either way.
func (p *proposalSink) afterOutside(snap *outsideSnapshot, noCopy string, changed []string, command string) string {
	note := p.noteOutsideReview(changed, command)
	switch {
	case len(changed) == 0:
		snap.discard()
	case snap == nil && noCopy == "":
		label := truncateForClient(strings.Join(strings.Fields(command), " "), 80)
		p.noteOutsideUndo(nil, 0, "what "+label+" changed (only git and installer commands get a copy first)")
	case snap == nil:
		p.noteOutsideUndo(nil, 0, noCopy)
	default:
		kept, why := snap.keep(changed, command)
		p.noteOutsideUndo(snap, kept, why)
	}
	return note
}
