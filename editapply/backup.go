package editapply

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// backupSessionsToKeep is the fixed number of most-recent backup session
// dirs retained per workspace; see pruneBackupSessions. Not configurable
// this slice.
const backupSessionsToKeep = 5

// NewBackupSessionDir creates a fresh, uniquely-named directory under
// .mochiii/backups for one apply run (CLI or TUI). That parent
// directory is already covered by chunker.go's ignoredDirNames and the RAG
// .gitignore entry, so backups are automatically excluded from indexing and
// git.
//
// After creating the new dir, it prunes old session dirs down to the newest
// backupSessionsToKeep -- this is the ONE hook point for retention, so the
// CLI, TUI, and daemon (the three callers of this function) all get
// self-maintaining bounded backups for free without each needing its own
// prune call.
func NewBackupSessionDir(realWorkspaceRoot string) (string, error) {
	// Cross-process serialization for the mint and its prune (M4). The
	// stat-for-absence loop below and the MkdirAll that follows it are a
	// check-then-create pair: two runs starting in the same SECOND both find the
	// timestamp dir absent and both create it, so they SHARE one backup session
	// and interleave their before/after snapshots into it — the "backup-session
	// collapse" race. The daemon's in-process mutex closed that between two
	// socket requests; a CLI or TUI run is a different process and walked
	// straight through it. Holding the lock across the prune closes prune-vs-undo
	// from this side too. See LockWorkspaceApply.
	release, err := LockWorkspaceApply(realWorkspaceRoot)
	if err != nil {
		return "", fmt.Errorf("serializing backup-session creation on %s: %w", realWorkspaceRoot, err)
	}
	defer release()

	base := filepath.Join(realWorkspaceRoot, ".mochiii", "backups")
	ts := time.Now().Format("20060102-150405")
	dir := filepath.Join(base, ts)
	for suffix := 1; ; suffix++ {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		dir = filepath.Join(base, fmt.Sprintf("%s-%d", ts, suffix))
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	_ = os.WriteFile(filepath.Join(dir, ".in-flight"), []byte("active"), 0644)
	pruneBackupSessions(base, backupSessionsToKeep)
	return dir, nil
}

// pruneBackupSessions deletes all but the `keep` most-recent session dirs
// directly inside backupsRoot. Session dir names are zero-padded timestamps
// (see NewBackupSessionDir), so lexical sort == chronological order, and
// since this always runs immediately after a new dir is created, that new
// dir is always the lexically-newest entry and is therefore always kept --
// no self-pruning is possible.
//
// Every failure mode here is non-fatal and silent-but-logged: a workspace
// with a pruning problem (a stray non-dir file, a permission error, a dir
// already removed by a concurrent CLI/TUI/daemon prune against the same
// workspace) must never block the apply run that triggered it -- the
// actual edit and its own backup have already succeeded by the time this
// runs.
func pruneBackupSessions(backupsRoot string, keep int) {
	entries, err := os.ReadDir(backupsRoot)
	if err != nil {
		return // nothing to prune (or root doesn't exist yet) -- not fatal
	}

	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name()) // stray non-dir entries are skipped silently
		}
	}
	sort.Strings(names)
	if len(names) <= keep {
		return
	}

	for _, name := range names[:len(names)-keep] {
		candidate := filepath.Join(backupsRoot, name)
		// Defense-in-depth only: backupsRoot is always the locally-computed
		// <realWorkspaceRoot>/.mochiii/backups (never client-supplied
		// input), and name always comes from os.ReadDir, which can never
		// return "." or ".." or anything containing a path separator -- so
		// this join cannot escape backupsRoot by construction. This
		// assertion is pure insurance against a future refactor loosening
		// that guarantee; it should never actually trigger. Deliberately
		// NOT reusing the daemon's isWorkspaceBackupSessionDir here -- that
		// function validates externally-supplied, potentially adversarial
		// paths (a different threat model), and editapply must not depend
		// on daemon.
		if filepath.Dir(candidate) != backupsRoot {
			log.Printf("editapply: refusing to prune %q (would escape backups root %q)", candidate, backupsRoot)
			continue
		}
		if pinnedRecently(candidate) {
			continue // a chat window may still rewind to it (PinBackupSession)
		}
		lockfile := filepath.Join(candidate, ".in-flight")
		if stat, err := os.Stat(lockfile); err == nil {
			if time.Since(stat.ModTime()) < 2*time.Hour {
				// Generous TTL: respect the in-flight lock while the user is actively reviewing diffs
				continue
			}
		}

		if err := os.RemoveAll(candidate); err != nil {
			log.Printf("editapply: pruning backup session %q: %v", candidate, err)
		}
	}
}

// BackupOriginal saves p's pre-edit content under backupDir/before/<relpath>
// — the copy `edits undo` restores from. It is idempotent per (backupDir,
// file): if that file's original has already been captured in this backup
// session (e.g. a second edit block in the same run touching the same
// file), later calls are no-ops. This guarantees before/<relpath> always
// holds the file's content from before ANY block in the run touched it,
// never an intermediate state from a prior block in the same run.
func BackupOriginal(backupDir, realWorkspaceRoot string, p *PreparedEdit) error {
	rel, err := filepath.Rel(realWorkspaceRoot, p.TargetPath)
	if err != nil {
		return err
	}
	dest := filepath.Join(backupDir, "before", rel)
	if _, err := os.Stat(dest); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeBackupCopy(backupDir, "before", realWorkspaceRoot, p.TargetPath, []byte(p.Original), p.FileMode)
}

// BackupAfter records p's post-edit content under backupDir/after/<relpath>.
// It's (re)written for every write to a given path in this run, so by the
// time the run finishes it holds each file's final on-disk content — the
// baseline `edits undo` compares the file's current content against to
// detect whether it was touched again after this apply run.
//
// Apply calls backupAfterReversible instead, since it records the snapshot
// before the write it describes and must be able to take it back if that
// write fails. This exported entry point is the plain form, kept for callers
// that record a snapshot for a write that has already landed.
func BackupAfter(backupDir, realWorkspaceRoot string, p *PreparedEdit) error {
	return writeBackupCopy(backupDir, "after", realWorkspaceRoot, p.TargetPath, []byte(p.NewContent), p.FileMode)
}

// backupAfterReversible is BackupAfter plus an undo of itself. It captures
// whatever after/<relpath> held first, then overwrites it, and returns a
// rollback that puts the previous state back — the previous content for a file
// an earlier block in this run already applied, or removal of the file
// entirely when this is the first block to touch it.
//
// Rollback is best-effort by construction: it only ever restores bytes read
// moments earlier from the backup dir, and it runs on a path where the caller
// is already returning an error. A failure to roll back leaves the snapshot
// disagreeing with disk, which undo interprets conservatively (the file is
// reported guarded and left alone rather than silently overwritten), so there
// is no outcome here that can lose user data.
func backupAfterReversible(backupDir, realWorkspaceRoot string, p *PreparedEdit) (rollback func(), err error) {
	rel, err := filepath.Rel(realWorkspaceRoot, p.TargetPath)
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(backupDir, "after", rel)

	previous, readErr := readFileBounded(dest)
	switch {
	case readErr == nil:
		rollback = func() { os.WriteFile(dest, previous, p.FileMode) }
	case os.IsNotExist(readErr):
		rollback = func() { os.Remove(dest) }
	default:
		return nil, readErr
	}

	if err := BackupAfter(backupDir, realWorkspaceRoot, p); err != nil {
		return nil, err
	}
	return rollback, nil
}

// createdManifestName is the session-level record of which files the apply run
// brought into existence, as opposed to which it merely changed. It lives
// beside before/ and after/ rather than inside them, so it is never mistaken
// for a backed-up file by undo's walk of before/.
//
// The distinction cannot be recovered from the snapshots themselves, and that
// was the bug (Fix C). A created file's before/ snapshot is a 0-byte file,
// which is indistinguishable from the snapshot of a file that existed and was
// empty -- so undo restored the empty snapshot, reported "1 file restored", and
// left a 0-byte file standing where the correct answer was no file at all. The
// report disagreed with disk, which is the exact failure class Tier 1 set out
// to kill.
//
// Format is one workspace-relative path per line. Deliberately dumb: it is
// written by this package and consumed as a SET MEMBERSHIP TEST ONLY -- undo
// derives every path it acts on from its own walk of before/ and its own
// confinement check, and never from a line in this file. A corrupted or
// hand-edited manifest can therefore only cause a created file to be restored
// as an empty file (the old behaviour) and can never direct a delete at a path
// undo would not otherwise have been reverting.
const createdManifestName = "created-files"

// parseManifest parses a manifest file, handling both the legacy newline-delimited
// format and the new null-byte delimited format seamlessly.
func parseManifest(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	var items []string
	delim := byte('\n')
	if bytes.Contains(data, []byte{0}) {
		delim = 0
	}
	for _, item := range bytes.Split(data, []byte{delim}) {
		if len(item) > 0 {
			items = append(items, string(item))
		}
	}
	return items
}

// recordCreatedReversible notes that p's target did not exist before this run,
// and returns an undo of that note.
//
// It is reversible for the same reason backupAfterReversible is: it runs BEFORE
// the write it describes (Fix 1 ordering -- every fallible bookkeeping step
// happens while the workspace is still untouched), so a write that then fails
// must be able to take the claim back. A stale "this run created it" entry for
// a file the run never wrote would tell undo to delete a file this run is not
// responsible for.
func recordCreatedReversible(backupDir, realWorkspaceRoot string, p *PreparedEdit) (rollback func(), err error) {
	rel, err := filepath.Rel(realWorkspaceRoot, p.TargetPath)
	if err != nil {
		return nil, err
	}
	manifest := filepath.Join(backupDir, createdManifestName)

	previous, readErr := readFileBounded(manifest)
	switch {
	case readErr == nil:
		rollback = func() { _ = os.WriteFile(manifest, previous, 0644) }
	case os.IsNotExist(readErr):
		rollback = func() { _ = os.Remove(manifest) }
	default:
		return nil, readErr
	}

	for _, line := range parseManifest(previous) {
		if line == rel {
			return func() {}, nil // already recorded by an earlier block in this run
		}
	}
	if err := os.WriteFile(manifest, append(previous, []byte(rel+"\x00")...), 0644); err != nil {
		return nil, err
	}
	return rollback, nil
}

// CreatedInSession reports which workspace-relative paths the apply run that
// wrote sessionDir brought into existence. Undoing those means REMOVING them,
// not restoring their (empty) before/ snapshot.
//
// A session with no manifest -- one written before this record existed, or one
// in which nothing was created -- yields an empty set and no error, so undo
// falls back to restore-everything, which is exactly right for a run that
// created nothing.
func CreatedInSession(sessionDir string) (map[string]bool, error) {
	data, err := readFileBounded(filepath.Join(sessionDir, createdManifestName))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	created := make(map[string]bool)
	for _, line := range parseManifest(data) {
		created[line] = true
	}
	return created, nil
}

func writeBackupCopy(backupDir, subdir, realWorkspaceRoot, targetPath string, content []byte, mode os.FileMode) error {
	rel, err := filepath.Rel(realWorkspaceRoot, targetPath)
	if err != nil {
		return err
	}
	dest := filepath.Join(backupDir, subdir, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return os.WriteFile(dest, content, mode)
}

// createdDirsManifestName is the directory counterpart of createdManifestName:
// which directories the apply run had to bring into existence to write a
// created file into.
//
// It exists for the same reason its sibling does, and closes the same shape of
// gap. Undo removes a created FILE (Fix C) but left the directories that file
// arrived in standing, so undoing "create pkg/sub/thing.go" gave back an empty
// pkg/sub/ the user never made. The report said the workspace was reverted and
// disk disagreed, which is the failure class this package exists to kill.
//
// AND THE DISTINCTION CANNOT BE RECOVERED AT UNDO TIME, which is why it is
// recorded rather than inferred. "Remove the parent if it is now empty" is
// nearly right and wrong in the one case that matters: a user who had already
// made an empty directory and asked for a file inside it would have their
// directory deleted by an undo that never created it. Recording what MkdirAll
// actually had to make is exact, and exactness here is cheap.
//
// Format, guarantees and the reason for the dumbness are createdManifestName's,
// unchanged: one workspace-relative path per line, consumed only as a set that
// undo intersects with its own confinement-checked walk. A corrupted manifest
// can leave a directory behind; it can never direct a removal at a path undo
// was not already reverting, and os.Remove refuses a non-empty directory in any
// case.
const createdDirsManifestName = "created-dirs"

// missingAncestors lists the directories between realWorkspaceRoot (exclusive)
// and dir (inclusive) that do not exist yet, outermost first — exactly what a
// subsequent MkdirAll will create, computed before it runs.
//
// Outermost first so the manifest reads top-down; undo reverses it, because a
// parent cannot be removed before its child.
func missingAncestors(realWorkspaceRoot, dir string) ([]string, error) {
	var missing []string
	for cur := dir; ; cur = filepath.Dir(cur) {
		rel, err := filepath.Rel(realWorkspaceRoot, cur)
		if err != nil {
			return nil, err
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			break
		}
		if _, err := os.Lstat(cur); err == nil {
			break // this one exists, so every ancestor above it does too
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		missing = append([]string{rel}, missing...)
		if filepath.Dir(cur) == cur {
			break
		}
	}
	return missing, nil
}

// recordCreatedDirsReversible notes the directories this run must create to
// write p, and returns an undo of that note.
//
// Reversible for exactly the reason recordCreatedReversible is: it runs before
// the mutation it describes, so a write that then fails must be able to take
// the claim back. A stale entry would have undo remove a directory this run is
// not responsible for.
func recordCreatedDirsReversible(backupDir, realWorkspaceRoot string, p *PreparedEdit) (rollback func(), err error) {
	dirs, err := missingAncestors(realWorkspaceRoot, filepath.Dir(p.TargetPath))
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return func() {}, nil
	}

	manifest := filepath.Join(backupDir, createdDirsManifestName)
	previous, readErr := readFileBounded(manifest)
	switch {
	case readErr == nil:
		rollback = func() { _ = os.WriteFile(manifest, previous, 0644) }
	case os.IsNotExist(readErr):
		rollback = func() { _ = os.Remove(manifest) }
	default:
		return nil, readErr
	}

	existing := map[string]bool{}
	for _, line := range parseManifest(previous) {
		existing[line] = true
	}
	out := previous
	for _, d := range dirs {
		if existing[d] {
			continue // an earlier block in this run already made it
		}
		out = append(out, []byte(d+"\x00")...)
	}
	if len(out) == len(previous) {
		return func() {}, nil
	}
	if err := os.WriteFile(manifest, out, 0644); err != nil {
		return nil, err
	}
	return rollback, nil
}

// CreatedDirsInSession reports the workspace-relative directories the apply run
// that wrote sessionDir brought into existence, DEEPEST FIRST — the order they
// must be removed in, since a parent cannot go before its child.
//
// A session with no manifest — one written before this record existed, or one
// that created no directories — yields nothing and no error, so undo simply
// leaves directories alone, which is the previous behaviour and is right for a
// run that made none.
func CreatedDirsInSession(sessionDir string) ([]string, error) {
	data, err := readFileBounded(filepath.Join(sessionDir, createdDirsManifestName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	dirs := parseManifest(data)
	// Deepest first: more path separators means deeper, and for equal depth the
	// order between siblings does not matter.
	sort.SliceStable(dirs, func(i, j int) bool {
		return strings.Count(dirs[i], string(filepath.Separator)) > strings.Count(dirs[j], string(filepath.Separator))
	})
	return dirs, nil
}

// PINS: A SESSION A CHAT MAY STILL REWIND TO (docs/REWIND.md).
//
// The terminal's rewind puts back what a question's review changed by undoing
// that review's backup session, so the session must outlive the five newest
// that pruning keeps for as long as the chat it belongs to is open. The window
// that made it pins it with a file named for the window; the window unpins its
// sessions when its chat is cleared or it closes. A pin older than pinKeep is
// ignored, so a window that crashed holds nothing for long.

// pinKeep is how long a pin keeps a session from pruning.
const pinKeep = 24 * time.Hour

const pinPrefix = "pin-"

// pinNameOK keeps a pin's name to what a window id is -- 8 to 32 lowercase hex
// digits, the daemon's windowPattern -- so a pin's name is never a path.
func pinNameOK(window string) bool {
	if len(window) < 8 || len(window) > 32 {
		return false
	}
	for _, r := range window {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// PinBackupSession keeps sessionDir from pruning while window may rewind to it.
func PinBackupSession(sessionDir, window string) error {
	if !pinNameOK(window) {
		return fmt.Errorf("pinning a backup session: %q is not a window id", window)
	}
	return os.WriteFile(filepath.Join(sessionDir, pinPrefix+window), []byte("rewind"), 0644)
}

// UnpinBackupSessions takes window's pins off every session of the project.
// Best effort: a pin left behind expires.
func UnpinBackupSessions(realWorkspaceRoot, window string) {
	if !pinNameOK(window) {
		return
	}
	base := filepath.Join(realWorkspaceRoot, ".mochiii", "backups")
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			_ = os.Remove(filepath.Join(base, e.Name(), pinPrefix+window))
		}
	}
}

// pinnedRecently reports whether a session holds a pin younger than pinKeep.
func pinnedRecently(sessionDir string) bool {
	entries, err := os.ReadDir(sessionDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), pinPrefix) || e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) < pinKeep {
			return true
		}
	}
	return false
}

// RecordCreatedFiles adds rels (relative to the project) to sessionDir's
// created-files record, so undo removes them rather than restoring their empty
// before/ copies. For a session a command's changes were kept in (the
// daemon's outsideundo.go); an apply run records its own as it goes.
func RecordCreatedFiles(sessionDir string, rels []string) error {
	manifest := filepath.Join(sessionDir, createdManifestName)
	previous, err := readFileBounded(manifest)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out := append([]byte(nil), previous...)
	for _, rel := range rels {
		out = append(out, []byte(rel+"\x00")...)
	}
	return os.WriteFile(manifest, out, 0644)
}
