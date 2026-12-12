package tui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"mochiii/editapply"
)

// launchOptions are the command-line choices about setting a folder up.
type launchOptions struct {
	forceIndex bool // --index: (re)build the folder's index without asking
	noIndex    bool // --no-index or MOCHIII_NO_INDEX=1: never offer to
	// fullscreen: --fullscreen or MOCHIII_FULLSCREEN=1 draws the chat on the
	// alternate screen, as before 2026-11-21 (inline.go).
	fullscreen bool
}

// prepareDaemon makes sure a daemon serves workspaceRoot before the client
// connects: the first-run offer when a person is at the terminal, then the
// daemon itself if none answers. It does nothing for a build with no daemon
// installed beside it, so connectToDaemon reports a missing daemon exactly as
// it always has.
//
// It reports whether it started a daemon, so a headless run can stop the one
// it started (headless.go afterRun).
func prepareDaemon(workspaceRoot string, launch launchOptions, interactive bool) (started bool) {
	daemon, config, ok := installedDaemon()
	if !ok {
		return false
	}
	if interactive {
		// The chat only: a question whose dial finds no daemon starts one
		// (daemonrestart.go). A script's run must hear that there is none.
		armDaemonRestart(daemon, config, workspaceRoot)
	}
	if !CodeSearch {
		if launch.forceIndex {
			note(os.Stderr, "Code search isn't in this build of Mochiii (the static one for musl Linux), so there is nothing to index.\n")
		}
	} else if interactive && (launch.forceIndex || !launch.noIndex) {
		home := homeDir()
		folderSetup{
			root:     workspaceRoot,
			home:     home,
			in:       bufio.NewReader(os.Stdin),
			out:      os.Stderr,
			runner:   runDaemonCommand(daemon),
			declined: newDeclinedFolders(),
			running:  daemonAnswers,
			stop:     func() error { return stopDaemon(os.Stderr) },
		}.offer(launch.forceIndex)
	}
	started, err := ensureDaemon(daemon, config, workspaceRoot, os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	return started
}

// ensureDaemon uses the daemon serving root, or starts the installed one and
// waits for it. It reports whether it started one, and returns the error a
// start ended in rather than exiting: a scheduled job records it (jobsrun.go).
func ensureDaemon(daemon, config, root string, status io.Writer) (started bool, err error) {
	if useRunningDaemon(daemon, status, func() error { return stopDaemon(status) }) {
		return false, nil
	}
	if err := startInstalledDaemon(daemon, config, root, status); err != nil {
		return false, err
	}
	return true, nil
}

// runStop is `mochiii --stop`: stop the background service for this folder. It
// is what to run before re-indexing by hand, after an upgrade, or when the
// service seems stuck; the next `mochiii` starts a fresh one.
func runStop(workspace string) int {
	root, err := editapply.ResolveRealWorkspaceRoot(workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	setDaemonWorkspaceRoot(root)
	if err := stopDaemon(os.Stderr); err != nil {
		if errors.Is(err, errNoDaemonRunning) {
			fmt.Fprintln(os.Stderr, err)
			return 0
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintln(os.Stderr, "Stopped.")
	return 0
}
