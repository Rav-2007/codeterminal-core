package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mochiii/protocol"
)

// A LONG TASK CUT OFF IS OFFERED AT THE NEXT LAUNCH (2026-12-10,
// docs/RESUME_OFFER.md; protocol/taskoffer.go has the wire half).
//
// A task's ledger is saved after every segment (taskledger.go), so a task cut
// off part way can always be carried on with /task resume. What was missing is
// anyone saying so: a terminal opened the next morning showed an empty screen.
// Now the handshake of a client that declared CapTaskOffer carries the
// workspace's latest task when it was cut off, once per interruption.
//
// CUT OFF MEANS ONE OF TWO THINGS, and both are read from state, never guessed:
//
//   - STOPPED: its client went away (a closed terminal, a dropped connection,
//     esc -- all one closed connection to the daemon), and the run saved itself
//     as stopped (longtask.go, stopped).
//   - INTERRUPTED: Mochiii itself stopped mid-run. Two ways, both recorded:
//     a SHUTDOWN (SIGTERM, mochiii --stop, a logout) cancels every connection
//     (server.go derives each from shutdownCtx), and the run saves itself
//     stopped with taskInterruptedStop as its detail -- before 2026-12-10 that
//     detail said "you stopped the task", which nobody had. A HARD STOP (a
//     crash, kill -9, power lost) leaves nothing to save a final state, so the
//     ledger still says running while no request in this daemon runs it.
//     Trustworthy because one daemon serves a workspace (its socket is named
//     by protocol.WorkspaceTag, and the startup lock, startlock_unix.go, keeps
//     a second from starting beside it), and that daemon holds every task it
//     runs in runningTasks.
//
// A task that ended on its own verdict -- finished, blocked, out of budget,
// stuck, failed -- is not offered: its user saw how it ended.

const (
	// taskOfferMaxAge: a task cut off longer ago than this is taken as
	// abandoned. /task still names it, and /task resume still carries it on.
	taskOfferMaxAge = 7 * 24 * time.Hour
	// taskOfferedFile records, beside the ledger, the save it was offered at:
	// once per interruption, and again when a later run is cut off.
	taskOfferedFile = "offered"
	// taskInterruptedStop is how an interrupted run ended, in the words the
	// ledger keeps (Detail for a shutdown, PriorStop after a resume) and a
	// review reports.
	taskInterruptedStop = "interrupted: Mochiii stopped while the task ran, so the segment in flight was lost"
)

// taskInterrupted reports whether Mochiii itself stopped while the task ran:
// it saved itself as a shutdown cut it, or its ledger says running while no
// request in this daemon runs it.
func (s *Server) taskInterrupted(l *taskLedger) bool {
	if l == nil {
		return false
	}
	switch l.State {
	case protocol.TaskStateStopped:
		return l.Detail == taskInterruptedStop
	case protocol.TaskStateRunning:
		_, running := s.runningTasks.Load(l.ID)
		return !running
	}
	return false
}

// handshakeExtras is everything a handshake carries beyond its first fields.
func (s *Server) handshakeExtras(hs protocol.HandshakeRequest) protocol.HandshakeExtras {
	x := s.instructionsHandshake(hs) // projectinstructions.go
	x.TaskOffer = s.taskOffer(hs, time.Now())
	return x
}

// taskOffer is the workspace's latest long task when it was cut off and has
// not been offered since; nil otherwise, and for a client that did not ask.
// It never fails a handshake: a ledger it cannot read is logged and skipped.
func (s *Server) taskOffer(hs protocol.HandshakeRequest, now time.Time) *protocol.TaskOffer {
	if !hs.HasCapability(protocol.CapTaskOffer) {
		return nil
	}
	realRoot := s.realRootOrEmpty()
	if realRoot == "" {
		return nil
	}
	// THE LATEST TASK ONLY: an older one cut off has been passed by a newer
	// task the user started since, and /task resume acts on the latest.
	id, err := latestTaskID(realRoot)
	if err != nil {
		if !errors.Is(err, errNoTasks) {
			s.logger.Printf("task offer: %v", err)
		}
		return nil
	}
	l, err := loadTaskLedger(realRoot, id)
	if err != nil {
		s.logger.Printf("task offer: %v", err)
		return nil
	}
	interrupted := s.taskInterrupted(l)
	if !interrupted && l.State != protocol.TaskStateStopped {
		return nil
	}
	if now.Sub(l.Updated) > taskOfferMaxAge {
		return nil
	}
	stamp := l.Updated.UTC().Format(time.RFC3339Nano)
	if taskOfferedAt(realRoot, l.ID) == stamp {
		return nil
	}
	// Not recorded means offered again at the next launch: better told twice
	// than not told.
	if err := markTaskOffered(realRoot, l.ID, stamp); err != nil {
		s.logger.Printf("task offer: recording the offer of task %s failed: %v", l.ID, err)
	}
	return &protocol.TaskOffer{
		ID: l.ID, Mode: l.Mode, Goal: truncateRunes(l.Goal, 120), Interrupted: interrupted,
		Updated: l.Updated, Segments: l.Segments, USD: l.Spent.USD, FilesChanged: len(l.FilesChanged),
	}
}

// taskOfferedAt is the save a task was last offered at; "" when it never was.
func taskOfferedAt(realRoot, id string) string {
	dir, err := taskDir(realRoot, id)
	if err != nil {
		return ""
	}
	data, size, err := readBoundedFile(filepath.Join(dir, taskOfferedFile), 128)
	if err != nil || size > 128 {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// markTaskOffered records that a task was offered at the save stamp names.
func markTaskOffered(realRoot, id, stamp string) error {
	dir, err := taskDir(realRoot, id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "ledger.json")); err != nil {
		return err
	}
	return writeTaskFile(dir, taskOfferedFile, []byte(stamp+"\n"))
}

// taskStandsAs is how a review reports where a saved task stands: an
// interrupted task's ledger says running, which no longer is true.
func (s *Server) taskStandsAs(l *taskLedger) string {
	if s.taskInterrupted(l) {
		return "was interrupted"
	}
	return "is " + l.State
}
