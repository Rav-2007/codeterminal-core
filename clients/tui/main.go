// Package tui is Mochiii's terminal client, branded "Mochiii": the default
// role of the one `mochiii` binary, and cmd/mochiii-tui on its own. Run with
// no arguments (and no piped stdin) from an actual
// terminal to launch the interactive chat UI. Pass --prompt, or pipe text
// on stdin, to keep the original one-shot behavior instead: connect, send
// one prompt, print the streamed answer, exit — the same behavior this
// client has always had, unchanged, for scripting and tests.
package tui

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"

	"mochiii/editapply"
	"mochiii/protocol"
)

// Main runs the client with its command-line arguments (without the program
// name). It exits the process itself on every path but a plain return.
func Main(args []string) {
	// FIRST, before flags, before anything can draw. See renderprofile.go: the
	// colour profile is otherwise decided by whatever the environment happens to
	// say at the moment of the first Style.Render, wherever in the program that
	// turns out to be. Resolving it here makes rendering a function of state.
	pinColorProfile()
	pinHyperlinks() // hyperlink.go: off for the Linux console and TERM=dumb

	fs := flag.NewFlagSet("mochiii", flag.ExitOnError)
	promptFlag := fs.String("prompt", "", "prompt text to send (reads stdin if omitted); with this flag (or piped stdin), runs one-shot instead of launching the chat UI")
	workspaceFlag := fs.String("workspace", ".", "workspace to ground chat against; sent to the daemon so it can confirm this matches its own configured grounding workspace (one-shot mode ignores this — it predates grounding and stays unchanged)")
	versionFlag := fs.Bool("version", false, "print this client's version and exit")
	indexFlag := fs.Bool("index", false, "index (or re-index) this folder for code search, then open the chat")
	noIndexFlag := fs.Bool("no-index", false, "do not offer to index this folder (also MOCHIII_NO_INDEX=1)")
	stopFlag := fs.Bool("stop", false, "stop Mochiii's background service for this folder, then exit")
	fullscreenFlag := fs.Bool("fullscreen", false, "draw the chat on the terminal's full screen, with no scrollback (also MOCHIII_FULLSCREEN=1)")
	// A HEADLESS RUN (headless.go): any of these makes --prompt unattended.
	pFlag := fs.String("p", "", "short for --prompt")
	hf := newHeadlessFlags(fs) // registers --image (headlessattach.go)
	fs.StringVar(&hf.allow, "allow", "", "unattended: what the run may do, comma-separated: edit, run, web, mcp:<server> (see docs/HEADLESS.md)")
	fs.StringVar(&hf.output, "output", "", "unattended: text (the answer on stdout), json (one object at the end) or stream-json (one object per event)")
	fs.IntVar(&hf.maxCalls, "max-calls", 0, "unattended: stop after this many tool calls (exit 5)")
	fs.IntVar(&hf.maxTokens, "max-tokens", 0, "unattended: stop after this many tokens, prompt and completion, all calls (exit 5)")
	fs.Float64Var(&hf.maxUSD, "max-usd", 0, "unattended: stop after this many dollars, where the provider reports cost (exit 5)")
	fs.BoolVar(&hf.keepDaemon, "keep-daemon", false, "unattended: leave running the background service this run started (stopped otherwise)")
	fs.DurationVar(&hf.timeout, "timeout", 0, "unattended: stop after this long, e.g. 10m (exit 5)")
	fs.StringVar(&hf.model, "model", "", "unattended: the model tier from models.json to ask")
	fs.BoolVar(&hf.trustProject, "trust-project", false, "unattended: use this project's MOCHIII.md and skills (never used otherwise)")
	fs.StringVar(&hf.skill, "skill", "", "unattended: run this skill for the question; the turn has only the tools its allowed-tools names")
	fs.StringVar(&hf.save, "save", "", "unattended: keep the run as a saved chat with this name (not stored otherwise)")
	fs.StringVar(&hf.task, "task", "", "unattended: run it as a long task: fix, debug, refactor or hunt")
	fs.BoolVar(&hf.plan, "plan", false, "unattended: plan only, read-only")
	_ = fs.Parse(args) // ExitOnError: a bad flag has already exited
	if *promptFlag == "" {
		*promptFlag = *pFlag
	}

	if *versionFlag {
		fmt.Println("mochiii", Version)
		return
	}
	launch := launchOptions{forceIndex: *indexFlag, noIndex: *noIndexFlag || os.Getenv("MOCHIII_NO_INDEX") == "1",
		fullscreen: fullscreenRequested(*fullscreenFlag)}
	if *stopFlag {
		os.Exit(runStop(*workspaceFlag))
	}

	if *promptFlag == "" && isatty.IsTerminal(os.Stdin.Fd()) && !hf.any() {
		runChat(*workspaceFlag, launch)
		return
	}
	if hf.any() {
		os.Exit(runHeadlessFromFlags(*promptFlag, hf, *workspaceFlag, launch))
	}

	prompt := readPrompt(*promptFlag)
	if prompt == "" {
		fmt.Fprintln(os.Stderr, "error: no prompt given (use --prompt \"...\" or pipe text on stdin)")
		os.Exit(1)
	}
	// interactive is what decides whether this run may declare CapToolApproval,
	// and it is deliberately strict. A PIPED prompt means stdin is already spent
	// on the prompt itself, so there is nothing left to read an answer from --
	// and a --prompt run from a script has no person at the other end either.
	// Only --prompt from a real terminal leaves a human who can be asked.
	// Declaring the capability without one would leave every tool call waiting
	// for an answer nobody can give -- the daemon waits for as long as the
	// person takes. See oneshot.go.
	interactive := *promptFlag != "" && isatty.IsTerminal(os.Stdin.Fd())
	// --workspace selects WHICH DAEMON to talk to, in one-shot mode too. That is
	// a different question from grounding, which one-shot still does not send
	// (see this flag's help): the lockfile is per workspace, so a client with no
	// root resolves to the per-user name no daemon writes any more. Best-effort
	// -- an unresolvable path leaves the root empty, which is the documented
	// fallback rather than a reason to refuse to run.
	if realRoot, err := editapply.ResolveRealWorkspaceRoot(*workspaceFlag); err == nil {
		setDaemonWorkspaceRoot(realRoot)
		prepareDaemon(realRoot, launch, false)
	}
	os.Exit(runOneShotPrompt("mochiii-tui", prompt, oneShotIO{
		in: os.Stdin, out: os.Stdout, err: os.Stderr, interactive: interactive,
	}))
}

// runChat launches Mochiii's interactive chat UI. Before ever drawing the
// alt-screen, it preflights the daemon connection so a down daemon produces
// one clean stderr message and a non-zero exit, not a TUI the user has to
// type into first just to discover it can't reach anything. It also
// resolves the real (symlink-resolved) workspace root up front, the same
// way the CLI's `edits apply` does (editapply.ResolveRealWorkspaceRoot) —
// applying an edit approved during review confines to this root, so a bad
// --workspace value fails fast here rather than mid-review.
//
// workspace is separately resolved to a plain absolute path (no symlink
// resolution) for display/grounding purposes, so the daemon's own absolute
// grounding workspace (see daemon/main.go) can be compared against it
// meaningfully — see protocol.GroundingInfo.WorkspaceMismatch.
func runChat(workspace string, launch launchOptions) {
	// RESOLVED BEFORE THE PREFLIGHT, not after. The daemon's lockfile is named
	// from this root, so connecting without it looks for a file nothing writes.
	// It used to sit below the connection, where it served only to fail fast on
	// a bad --workspace before review.
	workspaceRoot, err := editapply.ResolveRealWorkspaceRoot(workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	setDaemonWorkspaceRoot(workspaceRoot)
	// This window's own chat (window.go): set before the first connection.
	setDaemonWindowID(newWindowID())
	sayIfNotAProject(os.Stderr, workspaceRoot)
	prepareDaemon(workspaceRoot, launch, true)

	preflight, err := connectToDaemon("mochiii-tui", protocol.CapInstructions, protocol.CapTaskOffer) // its handshake: a MOCHIII.md to ask about, a task cut off
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	// Cross-session conversation memory (see protocol.HandshakeResponse.
	// PersistedHistory and daemon/memory.go) hydrates here and ONLY here:
	// this one-time preflight connection, before the chat UI even starts.
	// The streaming path (stream.go) never reads this field, so a later
	// per-prompt connection can't re-hydrate turns the TUI already has.
	persistedHistory := preflight.handshake.PersistedHistory
	// Read here, beside the other handshake field, rather than after Close below.
	needsAPIKey := preflight.handshake.NeedsAPIKey
	daemonSavesChats := hasFeature(preflight.handshake, protocol.FeatureSavedChats)
	// The revision of the shared chat persistedHistory is; empty from a daemon
	// with no memory, or one older than revisions (see chatsync.go).
	chatRev := preflight.handshake.ChatRevision
	instructions, taskOffer := instructionsUIFrom(preflight.handshake), preflight.handshake.TaskOffer
	loadUserCommands(workspaceRoot) // usercommands.go: before the first question, which may ask about them
	// Ignored deliberately, and it is the same reasoning at all five close
	// sites in this client -- see the note on daemonSession.Close.
	_ = preflight.Close()

	// A LAUNCH STARTS A NEW CHAT (freshchat.go): what the daemon was still
	// holding -- a chat nobody saved or ended on purpose -- is erased here, and
	// the screen opens empty. Saved chats stay in /history.
	if daemonSavesChats {
		persistedHistory, chatRev = startFresh("mochiii-tui", persistedHistory, chatRev)
	}

	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		absWorkspace = workspace // best-effort label; still sent as-is
	}

	model := newChatModel("mochiii-tui", absWorkspace, workspaceRoot, persistedHistory)
	model.primary = readXPrimary // backspace removes the mouse's selection in the prompt (primarycut.go)
	// Carried from the handshake rather than asked for here. It holds a question
	// back until a key is in force (beginConnectForPrompt in connect.go), and
	// decides which screen the client opens on, just below.
	model.needsAPIKey = needsAPIKey
	model.instr = instructions                // asked at the first question when the file has had no answer (instructions.go)
	model.noteAtLaunch(taskOffer, time.Now()) // a long task cut off, and this project's new job runs (taskoffer.go, jobsview.go)
	model.chatSync, model.chatRev = chatRev != "", chatRev
	// Who is running this, and on which machine: asked of the system once, here,
	// and from then on only drawn, on the row under the prompt (whoami.go).
	model.whoami = lookupWhoami()
	// NO KEY IN FORCE: open on the setup -- provider, key, model -- instead of
	// the splash (setup.go, owner 2026-10-11). Esc there goes to the prompt,
	// which still asks for a key when the first question needs one.
	if needsAPIKey {
		model = model.withFirstRunSetup()
	}
	// Said once, first thing: a daemon older than this client cannot save
	// chats, and the user should hear it before /history refuses.
	if !daemonSavesChats {
		model.appendTurn(turn{role: roleSystem, text: "⚠ " + errDaemonPredatesHistory.Error() +
			" (until then /history does not work)"})
	} else if len(persistedHistory) > 0 {
		// Under the turns it describes, so it is the line beside the prompt.
		if note := model.continuedChatNote(len(persistedHistory), time.Now()); note != "" {
			model.appendTurn(turn{role: roleSystem, text: note})
		}
	}

	// NO MOUSE CAPTURE (2026-10-25, the owner's choice; docs/ADR-001): the
	// terminal keeps the mouse, so a plain drag selects and the terminal's copy
	// key (ctrl+shift+c) copies, with nothing installed. The wheel arrives as
	// up/down keys, which scroll the chat; prompt history is ctrl+up/down.
	// /mouse turns capture on. chatModel.mouseCaptured starts false to match.
	// Focus reports: coming back to this terminal from the editor is when the
	// shared chat may have moved on (chatsync.go).
	//
	// THE CHAT IS PRINTED INTO THE TERMINAL'S SCROLLBACK (inline.go, owner
	// 2026-11-21), so the terminal's scrollbar, wheel and selection reach all of
	// it. --fullscreen keeps the alternate screen, as before.
	model.inline.on = !launch.fullscreen
	helpInline = model.inline.on
	if model.inline.on {
		openInline(&model, os.Stdout, isatty.IsTerminal(os.Stdout.Fd())) // the screen starts clean
	}
	opts := []tea.ProgramOption{tea.WithReportFocus()}
	if launch.fullscreen {
		opts = append(opts, tea.WithAltScreen())
	}
	p := tea.NewProgram(model, opts...)
	// SIGHUP and SIGQUIT reach Bubble Tea's own shutdown through here; without
	// it SIGHUP killed the process with the alternate screen still up. finish
	// also re-raises a caught SIGQUIT, which is why it runs before the error
	// check below -- see exitsignals_unix.go.
	finish := installExitSignals(p.Quit)
	_, err = p.Run()
	finish()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func readPrompt(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	fmt.Fprintln(os.Stderr, "(reading prompt from stdin; press Ctrl-D when done)")
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: reading stdin: %v\n", err)
		os.Exit(1)
	}
	return strings.TrimSpace(string(data))
}
