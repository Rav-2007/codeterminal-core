package tui

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// THE CHAT BRINGS ITS BACKGROUND SERVICE BACK (2026-12-10).
//
// The chat connects to the daemon once per question. Until now a daemon that
// had gone -- a crash, `mochiii --stop` from another shell, a scheduled job that
// started it and stopped it when the job ended -- left the chat answering every
// question with "could not connect to daemon ... restart it and try again", and
// only quitting and launching again brought it back.
//
// Now a question the chat asks starts it again, as the launch did, and is
// asked of the new one. prepareDaemon arms this for the chat alone. A headless
// run and a one-shot -p never arm it, because a script must hear that the
// service is gone.
//
// ONLY A QUESTION'S OWN CONNECTION RESTARTS (connectForQuestion, from the
// stream goroutine). Every other request goes through connectToDaemon, which
// never does, and fails at once as it always has. Some of those run on the UI
// goroutine -- the catch-up with the shared chat just before a question is
// sent, most commands -- and a restart there would freeze the chat for as long
// as the start takes (up to daemonStartTimeout). The probes that manage a
// daemon (daemonAnswers, probeServing, stopDaemon) must never start one
// either: a probe that started what it probes would answer its own question.
// The question, which runs off the UI goroutine with its spinner showing,
// starts the daemon for everything after it.
//
// GONE is the two ways a dial fails before any daemon answers: no lockfile, or
// a lockfile whose socket nobody accepts on (connectToDaemon marks both). A
// daemon that answers and then refuses the handshake is there, and is not
// restarted.

// daemonRestart starts this folder's daemon again and waits until it answers.
// Nil except in the interactive chat (restartWhenGone).
var daemonRestart func() error

// restartMu makes questions that find the daemon gone at the same moment share
// one restart: the first starts it, and the rest find it answering.
var restartMu sync.Mutex

// restartWhenGone arms daemonRestart for the chat: the installed daemon, started
// for root the way the launch started it, and saying nothing, because the chat
// is on the screen and a line written to the terminal would land in it.
func restartWhenGone(daemon, config, root string) {
	daemonRestart = func() error { return startDaemonFor(daemon, config, root, io.Discard) }
}

// startDaemonFor is startInstalledDaemon, a variable so a test can see what the
// restart asks of it without starting a process.
var startDaemonFor = startInstalledDaemon

// daemonGone marks a dial that found no daemon at all. Its text is the dial's.
type daemonGone struct{ err error }

func (g daemonGone) Error() string { return g.err.Error() }
func (g daemonGone) Unwrap() error { return g.err }

// isDaemonGone reports whether err is a dial that found no daemon.
func isDaemonGone(err error) bool {
	var g daemonGone
	return errors.As(err, &g)
}

// connectForQuestion is connectToDaemon for a question, from the goroutine that
// streams it: in the chat, a daemon found gone is started again and dialled
// once more. st is the question's trace (nil for none; traceemit_on.go): the
// dial that found the daemon gone is written there as failed, with its class,
// as it always was, and the dial after the restart as a second one whose time
// includes the restart.
func connectForQuestion(st *streamTrace, clientName string, capabilities ...string) (*daemonSession, error) {
	sess, err := connectToDaemon(clientName, capabilities...)
	restart := daemonRestart
	if err == nil || restart == nil || !isDaemonGone(err) {
		return sess, err
	}
	st.dialAgain(err)
	restartMu.Lock()
	defer restartMu.Unlock()
	// Another question may have brought it back while this one waited its turn.
	if sess, again := connectToDaemon(clientName, capabilities...); again == nil {
		return sess, nil
	}
	if rerr := restart(); rerr != nil {
		return nil, fmt.Errorf("%w (starting it again failed: %v)", err, rerr)
	}
	return connectToDaemon(clientName, capabilities...)
}
