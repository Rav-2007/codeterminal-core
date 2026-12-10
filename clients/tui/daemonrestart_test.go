package tui

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mochiii/protocol"
)

// answeringDaemon listens, writes the lockfile at lockPath and answers every
// handshake with ok until the test ends. It is what startInstalledDaemon would
// have brought up.
func answeringDaemon(t *testing.T, lockPath string, ok bool) {
	t.Helper()
	addr := testAddress(t)
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	data, err := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err != nil {
		t.Fatalf("marshal lockfile: %v", err)
	}
	if err := os.WriteFile(lockPath, data, 0o600); err != nil {
		t.Fatalf("writing lockfile: %v", err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() { _ = ln.Close(); wg.Wait() })
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer func() { _ = c.Close() }()
				var hs protocol.HandshakeRequest
				if json.NewDecoder(c).Decode(&hs) != nil {
					return
				}
				_ = json.NewEncoder(c).Encode(protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: ok, Error: "refused"})
			}(conn)
		}
	}()
}

// goneDaemon points this client at a lockfile nothing has written, and arms
// daemonRestart with restart for the test's length.
func goneDaemon(t *testing.T, restart func(lockPath string) error) (lockPath string) {
	t.Helper()
	lockPath = filepath.Join(t.TempDir(), "daemon.lock")
	origLock, origRestart := lockPathFunc, daemonRestart
	lockPathFunc = func() string { return lockPath }
	if restart != nil {
		daemonRestart = func() error { return restart(lockPath) }
	} else {
		daemonRestart = nil
	}
	t.Cleanup(func() { lockPathFunc, daemonRestart = origLock, origRestart })
	return lockPath
}

func TestAQuestionThatFindsTheDaemonGoneStartsItAgain(t *testing.T) {
	var starts atomic.Int32
	goneDaemon(t, func(lockPath string) error {
		starts.Add(1)
		answeringDaemon(t, lockPath, true)
		return nil
	})
	sess, err := connectForQuestion(nil, "mochiii-tui")
	if err != nil {
		t.Fatalf("a question with the daemon gone and the chat's restart armed: %v", err)
	}
	_ = sess.Close()
	if n := starts.Load(); n != 1 {
		t.Fatalf("the daemon was started %d times, want 1", n)
	}
}

// A lockfile whose socket nobody accepts on is a daemon that crashed or was
// stopped: gone just the same.
func TestADaemonThatLeftItsLockfileBehindIsStartedAgain(t *testing.T) {
	var starts atomic.Int32
	lockPath := goneDaemon(t, func(lockPath string) error {
		starts.Add(1)
		answeringDaemon(t, lockPath, true)
		return nil
	})
	stale, _ := json.Marshal(protocol.LockFile{Address: testAddress(t), PID: os.Getpid()})
	if err := os.WriteFile(lockPath, stale, 0o600); err != nil {
		t.Fatal(err)
	}
	sess, err := connectForQuestion(nil, "mochiii-tui")
	if err != nil {
		t.Fatalf("a question past a stale lockfile: %v", err)
	}
	_ = sess.Close()
	if starts.Load() != 1 {
		t.Fatalf("started %d times, want 1", starts.Load())
	}
}

func TestQuestionsThatFindItGoneTogetherShareOneRestart(t *testing.T) {
	var starts atomic.Int32
	goneDaemon(t, func(lockPath string) error {
		starts.Add(1)
		time.Sleep(50 * time.Millisecond) // the others arrive while this one starts it
		answeringDaemon(t, lockPath, true)
		return nil
	})
	const askers = 4
	errs := make(chan error, askers)
	var wg sync.WaitGroup
	for range askers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sess, err := connectForQuestion(nil, "mochiii-tui")
			if err == nil {
				_ = sess.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a question failed: %v", err)
		}
	}
	if n := starts.Load(); n != 1 {
		t.Fatalf("%d questions at once started the daemon %d times, want 1", askers, n)
	}
}

// A headless run and a one-shot -p never arm the restart: a script hears that
// the service is gone, exactly as before.
func TestWithoutTheChatsRestartAGoneDaemonIsAnError(t *testing.T) {
	goneDaemon(t, nil)
	_, err := connectForQuestion(nil, "mochiii-headless")
	if err == nil || !strings.Contains(err.Error(), "daemon not found") {
		t.Fatalf("error = %v, want the plain \"daemon not found\"", err)
	}
	if !foundNoDaemon(err) {
		t.Fatalf("a missing lockfile is not marked gone: %v", err)
	}
}

func TestARestartThatFailsSaysSoAndKeepsTheCause(t *testing.T) {
	goneDaemon(t, func(string) error { return errors.New("its log says it could not bind") })
	_, err := connectForQuestion(nil, "mochiii-tui")
	if err == nil {
		t.Fatal("a failed restart was reported as a connection")
	}
	for _, want := range []string{"daemon not found", "starting it again failed", "could not bind"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
}

// A daemon that answers is there, whatever it answers: refusing the handshake
// (another build) is not a reason to start a second one.
func TestADaemonThatRefusesTheHandshakeIsNotStartedAgain(t *testing.T) {
	var starts atomic.Int32
	lockPath := goneDaemon(t, func(string) error { starts.Add(1); return nil })
	answeringDaemon(t, lockPath, false)
	_, err := connectForQuestion(nil, "mochiii-tui")
	if err == nil || !strings.Contains(err.Error(), "rejected handshake") {
		t.Fatalf("error = %v, want the handshake refusal", err)
	}
	if foundNoDaemon(err) || starts.Load() != 0 {
		t.Fatalf("a refusing daemon counted as gone (gone=%v, starts=%d)", foundNoDaemon(err), starts.Load())
	}
}

// NOTHING BUT A QUESTION STARTS A DAEMON. Every other request comes through
// connectToDaemon and fails at once, as before: the catch-up with the shared
// chat just before a question is sent runs on the UI goroutine, and a restart
// there froze the chat for as long as the start took (the traced end-to-end
// test found it, 2026-12-10). The probes that manage a daemon must never start
// one either: the start-up wait asks daemonAnswers whether the daemon it
// started answers yet, and a stop that found none would start one to stop it.
func TestNothingButAQuestionStartsADaemon(t *testing.T) {
	var starts atomic.Int32
	goneDaemon(t, func(lockPath string) error {
		starts.Add(1)
		answeringDaemon(t, lockPath, true)
		return nil
	})
	if _, err := connectToDaemon("mochiii-tui"); !foundNoDaemon(err) {
		t.Errorf("connectToDaemon = %v, want the gone error at once", err)
	}
	if _, err := sendHistory("mochiii-tui", protocol.HistoryRequest{Action: protocol.HistoryCurrent}); !foundNoDaemon(err) {
		t.Errorf("the catch-up's request = %v, want the gone error at once", err)
	}
	if daemonAnswers() {
		t.Error("daemonAnswers said a gone daemon answers")
	}
	if _, _, ok := probeServing(); ok {
		t.Error("probeServing found a gone daemon serving")
	}
	if err := stopDaemon(os.Stderr); !errors.Is(err, errNoDaemonRunning) {
		t.Errorf("stopDaemon = %v, want errNoDaemonRunning", err)
	}
	if n := starts.Load(); n != 0 {
		t.Fatalf("requests that are not a question started the daemon %d times, want 0", n)
	}
}

// The connection that restarts is a question's, and a question streams off the
// UI goroutine: connectForQuestion is called from connectWithPolicy alone, and
// connectWithPolicy from the stream goroutine (streamPromptWith) and the
// one-shot path (connectOneShot), which never arms the restart. A new caller
// must be off the UI goroutine; this makes it a decision, not an accident.
func TestOnlyAQuestionsConnectionRestarts(t *testing.T) {
	callers := func(call string) []string {
		files, err := filepath.Glob("*.go")
		if err != nil {
			t.Fatal(err)
		}
		var sites []string
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			fn := ""
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "func ") {
					fn = line
				}
				code := strings.TrimSpace(line)
				if strings.HasPrefix(code, "//") || strings.HasPrefix(line, "func "+call) || !strings.Contains(code, call) {
					continue // a comment, or the function's own declaration
				}
				name := strings.TrimPrefix(fn, "func ")
				if strings.HasPrefix(name, "(") { // a method: its name follows the receiver
					name = name[strings.Index(name, ") ")+2:]
				}
				sites = append(sites, f+":"+name[:strings.Index(name, "(")])
			}
		}
		return sites
	}
	if got := callers("connectForQuestion("); strings.Join(got, ",") != "localmodels.go:connectWithPolicy" {
		t.Errorf("connectForQuestion is called from %v, want localmodels.go:connectWithPolicy alone", got)
	}
	if got := callers("connectWithPolicy("); strings.Join(got, ",") != "localmodels.go:connectOneShot,stream.go:streamPromptWith" {
		t.Errorf("connectWithPolicy is called from %v, want localmodels.go:connectOneShot and stream.go:streamPromptWith", got)
	}
}

// The restart starts this folder's installed daemon, as the launch did, and
// writes nothing: the chat is on the screen, and "Starting Mochiii for …" on
// stderr would be drawn into the middle of it.
func TestTheRestartStartsThisFoldersDaemonQuietly(t *testing.T) {
	origStart, origRestart := startDaemonFor, daemonRestart
	t.Cleanup(func() { startDaemonFor, daemonRestart = origStart, origRestart })
	var got struct {
		daemon, config, root string
		status               any
	}
	startDaemonFor = func(daemon, config, root string, status io.Writer) error {
		got.daemon, got.config, got.root, got.status = daemon, config, root, status
		return nil
	}
	armDaemonRestart("/opt/mochiii/mochiii", "/opt/mochiii/models.json", "/home/u/proj")
	if err := daemonRestart(); err != nil {
		t.Fatal(err)
	}
	if got.daemon != "/opt/mochiii/mochiii" || got.config != "/opt/mochiii/models.json" || got.root != "/home/u/proj" {
		t.Errorf("restart started %+v, want the launch's daemon, config and folder", got)
	}
	if got.status != io.Discard {
		t.Errorf("the restart writes its progress to %T, want io.Discard", got.status)
	}
}

// Only the interactive chat arms the restart: prepareDaemon does, under
// interactive, and nothing else in the client does at all.
func TestOnlyTheChatArmsTheRestart(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "daemonrestart.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "//") {
				continue
			}
			if strings.Contains(code, "armDaemonRestart(") || strings.Contains(code, "daemonRestart =") {
				sites = append(sites, f)
				src := strings.Split(string(data), "\n")
				if f != "launch.go" || i < 1 || !strings.Contains(strings.Join(src[max(0, i-4):i], "\n"), "if interactive {") {
					t.Errorf("%s:%d arms the restart outside prepareDaemon's interactive branch: %s", f, i+1, code)
				}
			}
		}
	}
	if len(sites) != 1 {
		t.Fatalf("the restart is armed at %d sites (%v), want exactly one, in launch.go", len(sites), sites)
	}
}
