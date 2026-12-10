package tui

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// THE CHAT STARTS ITS BACKGROUND SERVICE AGAIN (2026-12-10).
//
// The chat dials the daemon once per question. When a crash, `mochiii --stop`
// in another shell, or a scheduled job that started the daemon and stopped it
// at its end left no daemon behind, every later question failed with "could
// not connect to daemon ... restart it and try again" until the chat was
// closed and opened again.
//
// Now the question's own connection starts it, as the launch did, and asks
// the new one. prepareDaemon arms this for the chat alone; headless runs and
// one-shot -p never arm it, because a script must hear that there is no
// service.
//
// ONLY connectForQuestion STARTS ONE, and only the stream goroutine calls it.
// Every other request uses connectToDaemon, which never starts a daemon and
// fails at once, as before. Some of those run on the UI goroutine (the
// catch-up with the shared chat just before a question is sent, most
// commands), where waiting for a start (up to daemonStartTimeout) would freeze
// the screen. The probes that manage a daemon (daemonAnswers, probeServing,
// stopDaemon) never start one either: a probe that started what it probes
// would answer its own question.
//
// NO DAEMON is one of the two ways a dial fails before any daemon answers: no
// lockfile, or a lockfile whose socket accepts nothing (connectToDaemon marks
// both). A daemon that answers and refuses the handshake is running, and is
// left alone.

// daemonRestart starts this folder's daemon and waits until it answers. Nil
// except in the interactive chat (armDaemonRestart).
var daemonRestart func() error

// restartMu makes questions that find no daemon at the same moment share one
// start: the first starts it, and the rest find it answering.
var restartMu sync.Mutex

// armDaemonRestart sets daemonRestart for the chat: the installed daemon,
// started for root the way the launch started it, and saying nothing, because
// the chat is on the screen and a line written to the terminal would land in
// it.
func armDaemonRestart(daemon, config, root string) {
	daemonRestart = func() error { return startDaemonFor(daemon, config, root, io.Discard) }
}

// startDaemonFor is startInstalledDaemon, a variable so a test can see what the
// restart asks of it without starting a process.
var startDaemonFor = startInstalledDaemon

// noDaemon marks a dial that found no daemon at all. Its text is the dial's.
type noDaemon struct{ err error }

func (n noDaemon) Error() string { return n.err.Error() }
func (n noDaemon) Unwrap() error { return n.err }

// foundNoDaemon reports whether err is a dial that found no daemon.
func foundNoDaemon(err error) bool {
	var n noDaemon
	return errors.As(err, &n)
}

// connectForQuestion is connectToDaemon for a question, called from the
// goroutine that streams it. In the chat, a dial that finds no daemon starts
// one and dials again. st is the question's trace (nil for none;
// traceemit_on.go): the failed dial is written there with its class, as
// before, then a second dial, whose time includes the start.
func connectForQuestion(st *streamTrace, clientName string, capabilities ...string) (*daemonSession, error) {
	sess, err := connectToDaemon(clientName, capabilities...)
	restart := daemonRestart
	if err == nil || restart == nil || !foundNoDaemon(err) {
		return sess, err
	}
	st.dialAgain(err)
	restartMu.Lock()
	defer restartMu.Unlock()
	// Another question may have started it while this one waited for the lock.
	if sess, again := connectToDaemon(clientName, capabilities...); again == nil {
		return sess, nil
	}
	if rerr := restart(); rerr != nil {
		return nil, fmt.Errorf("%w (starting it again failed: %v)", err, rerr)
	}
	return connectToDaemon(clientName, capabilities...)
}
