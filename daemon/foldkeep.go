package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mochiii/protocol"
)

// THE MESSAGES A FOLD TOOK AWAY ARE KEPT, so /rewind can go back past it
// (docs/REWIND.md; owner decision 2026-12-11).
//
// A fold (fold.go) or /compact (chatcompact.go) writes the chat again as a
// summary and its newest messages. Before this, what the summary stood for was
// gone from memory.db, and rewind stopped at the summary. Now the rows it
// replaced go, word for word with their times, into one compressed file per
// chat: <state>/folded/<hash of the chat's scope>.jsonl.gz, 0600 in a 0700
// folder. A second fold appends to it, so the file holds every folded message
// in order.
//
// THE FILE IS TRUSTED ONLY WHILE IT JOINS THE CHAT. Its first line records the
// message the chat kept right after the fold (role, time and a hash of the
// text). It is read only when the chat still begins with a summary followed by
// exactly that message. Anything else means the chat was replaced some other
// way (resumed, pruned, cleared by an older daemon), and the file is ignored
// with a log line; rewind then stops at the summary, as it did before. The
// same check when a fold appends means a stale file is started again rather
// than joined to a chat it does not belong to.
//
// BOUNDS: at most maxFoldedRows messages and maxFoldedBytes compressed, the
// oldest dropped first, whole questions at a time; read back through a
// decompressed bound, so a file grown or planted larger cannot fill memory.
// It is removed with the chat (ctrl+n, /clear, resuming another chat,
// rewinding into it) and swept after foldedUnused without a write or a read.

const (
	maxFoldedRows  = maxTurnsPerWorkspace
	maxFoldedBytes = 8 << 20
	maxFoldedPlain = 64 << 20
	foldedUnused   = 30 * 24 * time.Hour
	foldedVersion  = 1
)

// foldedHeader is the file's first line: the message that followed the rows.
type foldedHeader struct {
	V        int    `json:"v"`
	NextRole string `json:"next_role"`
	NextAt   string `json:"next_at"`
	NextSum  string `json:"next_sum"`
}

func foldedHeaderFor(next storedTurn) foldedHeader {
	return foldedHeader{V: foldedVersion, NextRole: next.Role, NextAt: next.CreatedAt, NextSum: foldedRowSum(next)}
}

func (h foldedHeader) joins(t storedTurn) bool {
	return h.NextRole == t.Role && h.NextAt == t.CreatedAt && h.NextSum == foldedRowSum(t)
}

func foldedRowSum(t storedTurn) string {
	sum := sha256.Sum256([]byte(t.Role + "\x00" + t.CreatedAt + "\x00" + t.Content))
	return hex.EncodeToString(sum[:16])
}

// foldedPath is the chat's file. The name is a hash of the whole scope --
// project, surface and terminal window -- so one window never reads another's.
func foldedPath(sc chatScope) (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(foldChatKey(sc)))
	return filepath.Join(state, "folded", hex.EncodeToString(sum[:16])+".jsonl.gz"), nil
}

// keepFolded adds the rows a fold or /compact took from the chat to its file.
// next is the message the chat kept right after them. Errors are the caller's
// to log: the fold has happened either way, and only rewind loses reach.
func keepFolded(sc chatScope, rows []storedTurn, next storedTurn) error {
	if err := sc.check(); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil // nothing left the chat: the file, if any, still joins it
	}
	path, err := foldedPath(sc)
	if err != nil {
		return err
	}
	all := rows
	// Joined only to a file that ended where these rows begin.
	if prev, h, err := readFolded(path); err == nil && h.joins(rows[0]) {
		all = append(prev, rows...)
	}
	data, err := encodeFolded(all, next)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Dir(path), 0o700)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".folded-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	sweepFolded(filepath.Dir(path), time.Now())
	return nil
}

// encodeFolded is the file for rows, newest maxFoldedRows of them, dropping
// whole questions from the front until it fits maxFoldedBytes.
func encodeFolded(rows []storedTurn, next storedTurn) ([]byte, error) {
	rows = fromAQuestion(rows, len(rows)-maxFoldedRows)
	for {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		enc := json.NewEncoder(zw)
		if err := enc.Encode(foldedHeaderFor(next)); err != nil {
			return nil, err
		}
		for _, r := range rows {
			if err := enc.Encode(r); err != nil {
				return nil, err
			}
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		if b.Len() <= maxFoldedBytes || len(rows) == 0 {
			return b.Bytes(), nil
		}
		rows = fromAQuestion(rows, max(len(rows)/4, 1))
	}
}

// fromAQuestion drops at least n rows from the front, and then up to the next
// question, so what is kept starts with one.
func fromAQuestion(rows []storedTurn, n int) []storedTurn {
	if n <= 0 {
		return rows
	}
	for n < len(rows) && rows[n].Role != "user" {
		n++
	}
	return rows[min(n, len(rows)):]
}

var errFoldedFile = errors.New("not a folded-messages file")

// readFolded reads a chat's file through its bounds. A file that is not one --
// truncated, corrupt, too large, an unknown version -- is an error.
func readFolded(path string) ([]storedTurn, foldedHeader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, foldedHeader{}, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > maxFoldedBytes+(1<<20) {
		return nil, foldedHeader{}, fmt.Errorf("%w: not a regular file within its size", errFoldedFile)
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, foldedHeader{}, fmt.Errorf("%w: %v", errFoldedFile, err)
	}
	limited := &io.LimitedReader{R: zr, N: maxFoldedPlain + 1}
	r := bufio.NewReader(limited)
	var h foldedHeader
	var rows []storedTurn
	for line := 0; ; line++ {
		b, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(b)) > 0 {
			if line == 0 {
				if json.Unmarshal(b, &h) != nil || h.V != foldedVersion {
					return nil, foldedHeader{}, fmt.Errorf("%w: no header", errFoldedFile)
				}
			} else {
				var t storedTurn
				if json.Unmarshal(b, &t) != nil || (t.Role != "user" && t.Role != "assistant") || len(rows) >= maxFoldedRows {
					return nil, foldedHeader{}, fmt.Errorf("%w: row %d", errFoldedFile, line)
				}
				rows = append(rows, t)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, foldedHeader{}, fmt.Errorf("%w: %v", errFoldedFile, err)
		}
	}
	if limited.N <= 0 {
		return nil, foldedHeader{}, fmt.Errorf("%w: larger than %d MB unpacked", errFoldedFile, maxFoldedPlain>>20)
	}
	if h.V == 0 {
		return nil, foldedHeader{}, fmt.Errorf("%w: empty", errFoldedFile)
	}
	return rows, h, nil
}

// foldedFor is the chat's folded messages, when its file joins the chat as it
// is now: rows begins with a summary pair and then the message the file names.
// nil otherwise, with a log line when a file was there and did not join.
func (s *Server) foldedFor(sc chatScope, rows []storedRow) []storedTurn {
	if len(rows) < 3 || !summaryAt(rows, 0) {
		return nil
	}
	path, err := foldedPath(sc)
	if err != nil {
		return nil
	}
	folded, h, err := readFolded(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		s.logger.Printf("rewind: the messages kept from before the fold are not read: %v", err)
		return nil
	case !h.joins(rows[2].storedTurn):
		s.logger.Print("rewind: the messages kept from before the fold belong to another version of this chat; not read")
		return nil
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now) // read: not unused
	return folded
}

// dropFolded removes the chat's file: the chat it belonged to is gone. It
// returns "" or what went wrong, for the caller's log line.
func dropFolded(sc chatScope) string {
	path, err := foldedPath(sc)
	if err != nil {
		return ""
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "; the messages kept from its folds were not removed: " + err.Error()
	}
	return ""
}

// sweepFolded removes the files of chats not written or read for foldedUnused.
func sweepFolded(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".jsonl.gz") {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > foldedUnused {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// keepFoldedRows is keepFolded for the fold and /compact, which log and go on.
func (s *Server) keepFoldedRows(sc chatScope, rows []storedTurn, next storedTurn) {
	if err := keepFolded(sc, rows, next); err != nil {
		s.logger.Printf("fold: the folded messages were not kept, so /rewind stops at the summary: %v", err)
	}
}

// foldedQuestions lists the folded messages' questions, newest first, after
// the chat's own (rewindQuestions).
func foldedQuestions(folded []storedTurn) []protocol.RewindQuestion {
	var out []protocol.RewindQuestion
	for i := len(folded) - 1; i >= 0; i-- {
		if folded[i].Role == "user" && !foldedSummaryAt(folded, i) {
			out = append(out, protocol.RewindQuestion{Text: folded[i].Content, At: folded[i].CreatedAt})
		}
	}
	return out
}

// foldedCut is the index in folded of its n-th question from the end, or -1.
func foldedCut(folded []storedTurn, n int) int {
	seen := 0
	for i := len(folded) - 1; i >= 0 && n > 0; i-- {
		if folded[i].Role != "user" || foldedSummaryAt(folded, i) {
			continue
		}
		if seen++; seen == n {
			return i
		}
	}
	return -1
}

func foldedSummaryAt(rows []storedTurn, i int) bool {
	return i+1 < len(rows) && isSummaryPair(rows[i].Role, rows[i].Content, rows[i+1].Role, rows[i+1].Content)
}
