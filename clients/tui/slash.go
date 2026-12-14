package tui

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// Slash command surface for the TUI (and mirrored in the VS Code client).
//
// Two families:
//
//   - local: handled entirely in the client (help, model, mcp-server, git, …)
//   - steered: the user's remainder is sent to the model with a fixed task
//     preamble so the model knows what job to do -- or, for /plan and the
//     long-task commands (/fix, /debug, /refactor, /hunt), with a MODE the
//     daemon enforces instead
//
// /reason keeps its PromptKind wire value (reasoning tier escalation) and also
// applies a short steered preamble. /refactor no longer escalates: it runs as a
// long task, which stays on one model.

// modePlan is protocol.PromptRequest.Mode's plan value. Must equal the daemon's
// modePlan; see slashDef.Mode.
const modePlan = "plan"

// isPlanMode mirrors the daemon's predicate of the same name: whether a wire
// Mode selects plan mode.
func isPlanMode(mode string) bool {
	return strings.ToLower(strings.TrimSpace(mode)) == modePlan
}

// The long-task modes (daemon/taskmodes.go). Each runs as a long task --
// segments, a ledger, one working copy, a budget -- and must equal the
// daemon's constant of the same name, the same contract modePlan carries.
const (
	modeTask     = "task"
	modeDebug    = "debug"
	modeFix      = "fix"
	modeRefactor = "refactor"
	modeHunt     = "hunt"
)

// isLongTaskMode mirrors the daemon's predicate of the same name.
func isLongTaskMode(mode string) bool {
	switch mode {
	case modeTask, modeDebug, modeFix, modeRefactor, modeHunt:
		return true
	}
	return false
}

type slashKind int

const (
	slashLocal slashKind = iota
	slashSteered
)

type slashDef struct {
	Name    string
	Kind    slashKind
	Summary string
	// Preamble is prepended for steered commands. Empty for local.
	Preamble string
	// PromptKind is the optional wire PromptKind (/reason, /refactor).
	PromptKind string
	// Mode is the optional wire Mode (protocol.PromptRequest.Mode). Set only by
	// /plan. MUST match the daemon's modePlan exactly -- the two packages are
	// separate and nothing compiles one against the other, the same
	// convention-and-comment contract PromptKind's wire values carry above.
	Mode string
	// NeedsArgs: if true, a bare "/name" shows usage instead of running.
	NeedsArgs bool
}

var slashCatalog = []slashDef{
	{Name: "help", Kind: slashLocal, Summary: "list slash commands"},
	{Name: "model", Kind: slashLocal, Summary: "choose the model from a list (/model list prints)"},
	{Name: "provider", Kind: slashLocal, Summary: "choose a provider, add its key, choose a model"},
	{Name: "account", Kind: slashLocal, Summary: "provider, key and model in use, and the spend"},
	{Name: "mcp", Kind: slashLocal, Summary: "MCP servers in a panel: see each one's state, add (paste JSON), give keys, sign in, pause, remove"},
	{Name: "mcp-server", Kind: slashLocal, Summary: "the tools this daemon offers; add or remove an MCP server (/mcp-server add <name> <command>)"},
	{Name: "clear", Kind: slashLocal, Summary: "start a new chat (same as ctrl+n)"}, {Name: "rewind", Kind: slashLocal, Summary: "go back to before an earlier question: the conversation, the files, or both (also esc esc)"}, {Name: "undo", Kind: slashLocal, Summary: "put back the files the last answer changed; the conversation stays"},
	{Name: "compact", Kind: slashLocal, Summary: "summarise the earlier part of this chat to save context (the full chat stays in History)"},
	{Name: "mouse", Kind: slashLocal, Summary: "toggle mouse capture: off (the start) lets a drag select text; on scrolls by wheel where ↑/↓ do not"},
	{Name: "auto", Kind: slashLocal, Summary: "auto-approve on or off: tool calls run and edits apply without asking (also ctrl+space)"},
	{Name: "copy", Kind: slashLocal, Summary: "the whole chat on the terminal's own screen, to select and copy more than fits in the window (esc comes back)"},
	{Name: "context", Kind: slashLocal, Summary: "show workspace, model tier, and last grounding"},
	{Name: "git", Kind: slashLocal, Summary: "show git status for the workspace"},
	{Name: "init", Kind: slashLocal, Summary: "quick start checklist for this workspace"},
	{Name: "search", Kind: slashLocal, Summary: "search past conversation turns (/search <query>)", NeedsArgs: true},
	{Name: "save", Kind: slashLocal, Summary: "save the current chat (/save [name])"},
	{Name: "resume", Kind: slashLocal, Summary: "continue a saved chat (/resume <name or number>)"},
	{Name: "history", Kind: slashLocal, Summary: "saved chats: list them, read one (/history <n>), /history delete <n>"},
	{Name: "usage", Kind: slashLocal, Summary: "tokens and cost this session, and how full the context is"},
	{Name: "budget", Kind: slashLocal, Summary: "spending limits for this session and today (/budget more raises one that is near)"}, {Name: "jobs", Kind: slashLocal, Summary: "this project's scheduled jobs and their last runs (/jobs <name> shows one's answer; mochiii jobs add makes one)"},
	{Name: "remember", Kind: slashLocal, Summary: "keep a fact or an instruction for every later chat in this project (/remember <text>)", NeedsArgs: true},
	{Name: "rules", Kind: slashLocal, Summary: "the rules saved for this project, numbered"},
	{Name: "forget", Kind: slashLocal, Summary: "remove a saved rule (/forget <number>)", NeedsArgs: true},
	{Name: "instructions", Kind: slashLocal, Summary: "this project's MOCHIII.md, for everyone who clones it: show, write, draft or import it (/instructions add <text>, draft, view, on, off)"}, {Name: "commands", Kind: slashLocal, Summary: "your own commands from .md files, and this project's: list them, /commands new <name>, share, import"}, {Name: "skills", Kind: slashLocal, Summary: "procedures Mochiii follows when a request matches (SKILL.md): list them, /skills <name> <request> runs one, new, import, share"},
	{Name: "github", Kind: slashLocal, Summary: "Mochiii on GitHub: who it is, and this project's repository (/github connect, use, disconnect)"},
	{Name: "issue", Kind: slashLocal, Summary: "a GitHub issue and its comments, attached to your next question (/issue <number>)", NeedsArgs: true},
	{Name: "issues", Kind: slashLocal, Summary: "the open GitHub issues (/issues <label> narrows them)"},
	{Name: "pr", Kind: slashLocal, Summary: "pull requests: /pr lists them, /pr <n> shows one, /pr <n> log says why its CI failed"},
	{Name: "spec", Kind: slashLocal, Summary: "write a spec (/spec <goal>), then /spec build|check|use|off|show"},
	{Name: "connect", Kind: slashLocal, Summary: "choose a provider, paste its key, choose a model (/connect <provider> skips the list; /connect local finds a model server on this computer; /connect show, /connect forget; /connect backup <provider> adds a second key, asked only when the first cannot answer)"},
	{Name: "agent", Kind: slashLocal, Summary: "tools for a model on this computer: /agent on (checks what the model can do), /agent off, /agent check"},
	{Name: "web", Kind: slashLocal, Summary: "internet tools for a model on this computer: /web on, /web off (off until you turn it on)"},
	{Name: "exit", Kind: slashLocal, Summary: "quit the TUI (asks first if the chat is not saved)"},

	// /team is in the catalog to be FOUND, and parsed elsewhere.
	//
	// The pipeline it runs (daemon/orchestrator.go, four specialist roles, an
	// A/B-measured default shape) has been complete and reachable-in-principle
	// since it was written, and reachable-in-practice by nobody: the wire field
	// existed, the daemon resolved it, and the command that sends it appeared in
	// no help text and no autocomplete popup. A capability the user cannot find
	// is not a capability, which is the whole reason this line exists.
	//
	// Kind is steered because that is what it is -- a turn that goes to the
	// model -- but it carries NO preamble: what it steers is the pipeline shape
	// on the wire, not the text. parseSlash hands it straight past (see there),
	// exactly as it does /model.
	{Name: "team", Kind: slashSteered, NeedsArgs: true,
		Summary: "run one turn through specialists (/team:a,b …)"},

	{Name: "explain", Kind: slashSteered, NeedsArgs: true, Summary: "explain code or a concept",
		Preamble: "Explain clearly and thoroughly. Use concrete references from the workspace when relevant.\n\n"},
	// /fix, /debug and /refactor SEND A LONG-TASK MODE, as /plan sends its own:
	// the daemon runs them as long tasks with a method, a budget and a finish
	// gate (daemon/taskmodes.go), where they used to be one line of steering
	// text in front of the user's words. VS Code keeps the old one-turn form
	// until it is ported (slash_clientparity_test.go, longTaskAheadOfVSCode).
	{Name: "fix", Kind: slashSteered, NeedsArgs: true, Mode: modeFix,
		Summary: "find and fix a bug: a long task that reproduces, fixes and verifies it"},
	{Name: "test", Kind: slashSteered, NeedsArgs: true, Summary: "add or improve tests",
		Preamble: "Write or improve tests for the described code. Prefer existing test style in this repo.\n\n"},
	// No reasoning-tier escalation any more: a long task stays on one model,
	// and the reasoning tier's 64K window would not hold one.
	{Name: "refactor", Kind: slashSteered, NeedsArgs: true, Mode: modeRefactor,
		Summary: "refactor without changing behaviour: a long task, built and tested step by step"},
	{Name: "doc", Kind: slashSteered, NeedsArgs: true, Summary: "write or improve documentation",
		Preamble: "Write or improve documentation. Match the project's existing doc tone.\n\n"},
	{Name: "security", Kind: slashSteered, NeedsArgs: true, Summary: "security review of the described code",
		Preamble: "Perform a security review. Call out concrete risks, severity, and mitigations. Do not invent exploits.\n\n"},
	{Name: "review", Kind: slashSteered, NeedsArgs: true, Summary: "code review",
		Preamble: "Review the code as a careful senior engineer. Separate blockers from suggestions.\n\n"},
	// /plan SENDS A MODE, and no longer a preamble.
	//
	// It used to be steering text prepended to the user's own message, which
	// meant the TUI's plan command and the VS Code one shared a name and nothing
	// else: VS Code set PromptRequest.Mode and got the daemon's tool filter,
	// while this sent a polite request and got the full menu, sandbox_exec
	// included. A user typing /plan here was told the model would plan rather
	// than act, and nothing enforced it.
	//
	// Dropping the preamble is not a loss. The daemon appends the same
	// instruction for mode=plan (planModeSystemPrompt) into the SYSTEM role,
	// where a preamble concatenated onto the user's text could never go -- and
	// planmode.go records at length why instructions to the model do not belong
	// in user-role text.
	{Name: "plan", Kind: slashSteered, NeedsArgs: true, Summary: "make an implementation plan (read-only: no edits, no commands, no network)",
		Mode: modePlan},
	{Name: "run", Kind: slashSteered, NeedsArgs: true, Summary: "suggest how to run/build/test something",
		Preamble: "Explain exactly which commands to run, from which directory, and what success looks like.\n\n"},

	{Name: "implement", Kind: slashSteered, NeedsArgs: true, Summary: "implement a new feature from end-to-end",
		Preamble: "Implement the following feature from end-to-end. Break down the work into logical steps and execute them. Use `propose_edit` to make the changes and `sandbox_exec` to build and test them.\n\n"},
	{Name: "debug", Kind: slashSteered, NeedsArgs: true, Mode: modeDebug,
		Summary: "debug an issue to its root cause: a long task that reproduces, localizes, fixes and verifies"},
	{Name: "hunt", Kind: slashSteered, NeedsArgs: true, Mode: modeHunt,
		Summary: "hunt for real bugs, each proved by a failing run: a long task"},
	{Name: "task", Kind: slashLocal,
		Summary: "run a long task (/task <goal>); /task shows it · resume [note] · review · skill · discard · budget"},
	{Name: "explore", Kind: slashSteered, NeedsArgs: true, Summary: "explore the codebase to gather context",
		Preamble: "Explore the codebase to understand the following concept or component. Read files, grep for usages, and build a comprehensive understanding before answering.\n\n"},
	{Name: "research", Kind: slashSteered, NeedsArgs: true, Summary: "research a topic comprehensively",
		Preamble: "Research the following topic comprehensively. Use search and read tools as needed. Provide a detailed summary of your findings.\n\n"},

	// Keep legacy /reason as steered+PromptKind (not in the user list, but already shipped).
	{Name: "reason", Kind: slashSteered, NeedsArgs: true, Summary: "deep reasoning pass (may escalate tier)",
		Preamble:   "Think carefully and show rigorous reasoning before the answer.\n\n",
		PromptKind: promptKindReason},
}

// Deduplicate catalog if the source was edited with accidental duplicates.
func init() {
	seen := map[string]bool{}
	out := slashCatalog[:0]
	for _, d := range slashCatalog {
		if seen[d.Name] {
			continue
		}
		seen[d.Name] = true
		out = append(out, d)
	}
	slashCatalog = out
}

type slashParse struct {
	Def  *slashDef
	Args string
	// RawPassthrough means this was not a slash command.
	RawPassthrough bool
	UsageOnly      bool // bare command that NeedsArgs
}

func lookupSlash(name string) *slashDef {
	for i := range slashCatalog {
		if slashCatalog[i].Name == name {
			return &slashCatalog[i]
		}
	}
	return lookupUserCommand(name) // usercommands.go: only after every built-in, which keeps its name
}

// parseSlash inspects trimmed input. Non-commands return RawPassthrough.
// "/model …" is handled by parseModelCommand separately (existing path).
func parseSlash(raw string) slashParse {
	if raw == "" || raw[0] != '/' {
		return slashParse{RawPassthrough: true}
	}
	// /model is its own command family (list/select).
	if raw == "/model" || strings.HasPrefix(raw, "/model ") {
		return slashParse{RawPassthrough: true}
	}
	// /team is the same arrangement as /model, and the ORDER IS LOAD-BEARING.
	//
	// startTurn runs parseSlash BEFORE parseTeamCommand, so the moment "team"
	// appears in the catalog, "/team fix this" starts matching here and routes
	// to handleSlash -- a steered command with no preamble, which sends the raw
	// text and no pipeline. Adding the catalog entry would then have broken the
	// very command it was advertising, silently, with every existing test still
	// green (they call parseTeamCommand directly). Hence this exclusion, and
	// TestParseSlashHandsTheTeamCommandOnward, which fails if it is ever
	// deleted.
	//
	// The bare form is the one exception: it has no question to ask, so it gets
	// the usage line every other NeedsArgs command gets, rather than being sent
	// to the model as the literal text "/team".
	if raw == "/team" {
		return slashParse{Def: lookupSlash("team"), UsageOnly: true}
	}
	if strings.HasPrefix(raw, commandTeam) || strings.HasPrefix(raw, commandTeamShape) {
		return slashParse{RawPassthrough: true}
	}
	body := strings.TrimPrefix(raw, "/")
	name, rest, _ := strings.Cut(body, " ")
	name = strings.ToLower(strings.TrimSpace(name))
	rest = strings.TrimSpace(rest)
	def := lookupSlash(name)
	if def == nil {
		return slashParse{RawPassthrough: true}
	}
	if def.NeedsArgs && rest == "" {
		return slashParse{Def: def, UsageOnly: true}
	}
	return slashParse{Def: def, Args: rest}
}

func formatSlashHelp() string {
	var b strings.Builder
	b.WriteString("slash commands:\n")
	// DEDUPED, because "model" is both in the catalog and appended below, and
	// the un-deduped version printed /model twice in every /help this product
	// has ever shown. The VS Code mirror used a Set and never had the bug (see
	// slashAutocompleteNames in slashCommands.ts); this is that behaviour.
	seen := make(map[string]bool, len(slashCatalog)+1)
	names := make([]string, 0, len(slashCatalog)+1)
	for _, d := range slashCatalog {
		if !seen[d.Name] {
			seen[d.Name] = true
			names = append(names, d.Name)
		}
	}
	if !seen["model"] {
		names = append(names, "model")
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "model" {
			fmt.Fprintf(&b, "  /%-12s %s\n", "model", "choose the model from a list (/model <name> selects one)")
			continue
		}
		d := lookupSlash(name)
		if d == nil {
			continue
		}
		fmt.Fprintf(&b, "  /%-12s %s\n", d.Name, d.Summary)
	}
	b.WriteString(formatUserCommandsHelp()) // usercommands.go
	// The keys, listed here because /help is where someone looks for "how do I make it do X" -- and
	// the one they most need mid-turn is the one they cannot go looking for once a turn is running.
	b.WriteString("\nkeys:\n")
	b.WriteString("  esc            stop the turn in flight; the transcript is kept\n")
	b.WriteString("  ctrl+c         stop the turn in flight, or quit when nothing is running (asks first if this chat is not saved)\n")
	b.WriteString("  ctrl+n         start a new chat (same as /clear); /save first to keep this one\n")
	b.WriteString("  ctrl+space     auto-approve on or off (same as /auto); off at every start\n")
	if helpInline {
		b.WriteString("  wheel          the chat is in the terminal's scrollback: its scrollbar and wheel scroll it\n")
		b.WriteString("  ↑ ↓            scroll a question or an answer taller than the space under the chat\n")
	} else {
		b.WriteString("  ↑ ↓            scroll the chat (the wheel sends these too)\n")
	}
	b.WriteString("  ctrl+↑ ctrl+↓  the prompts you sent before (alt+↑ alt+↓ too)\n")
	b.WriteString("  ↑ ↓ in a long prompt  move between its rows; the rules count the rows out of sight\n")
	if helpInline {
		b.WriteString("  wheel, drag on a long prompt  walk its rows, select in it; until it is sent,\n")
		b.WriteString("                 shift+drag is the terminal's selection\n")
	}
	b.WriteString("  shift+← → ↑ ↓  select in the prompt (ctrl+shift for words, shift+home/end to an end);\n")
	b.WriteString("                 backspace or delete removes it, typing or pasting replaces it\n")
	b.WriteString("  drag           select text; " + copyKey() + " copies it (the terminal's own copy)\n")
	b.WriteString(fmt.Sprintf("  %-15spaste (the terminal's own); a picture's path, or one dragged in, attaches it\n", pasteKey()))
	b.WriteString(fmt.Sprintf("  %-15sopen a link (the terminal's own; a plain click only selects)\n", linkKey()))

	// THE AUTOMATIC BOUND, said here because /help is where someone goes after
	// seeing the eviction marker and wondering what took their transcript.
	// This is a TUI-only paragraph rather than part of the shared catalog: the
	// VS Code client has no such bound, and a mirrored summary that claimed it
	// did would be a lie in the other client (slash_clientparity_test.go is
	// what stops that happening by accident).
	fmt.Fprintf(&b, "\ntranscript:\n"+
		"  a long session trims its own oldest turns once it passes %d turns or %s\n"+
		"  of text, and says so in the transcript when it does. /compact is the\n"+
		"  deliberate version and keeps far less. Set %s or\n"+
		"  %s to change the ceilings.\n",
		defaultMaxTurns, humanBytes(defaultMaxTranscriptBytes), maxTurnsEnv, maxBytesEnv)
	return strings.TrimRight(b.String(), "\n")
}

func steeredPrompt(def *slashDef, args string) string {
	if def.Preamble == "" {
		return args
	}
	return def.Preamble + args
}

// neutralisedGitConfig lists the config keys whose values git EXECUTES as
// commands. They are overridden on the command line, where -c beats anything
// the repository's own .git/config says.
//
// `git status` reads the config of the repository it is pointed at, and
// core.fsmonitor names a command it then runs. CONFIRMED BY EXECUTION
// 2026-08-08: a planted core.fsmonitor script ran during
// `git -C <repo> status -sb`. /git is one keystroke away for the user.
//
// REACHABILITY. `git clone` does not transfer config, so cloning a hostile
// repository does not carry this. Every other way a folder arrives does: an
// unzipped release archive containing .git/, a synced directory, a container
// mount. Git's safe.directory ownership check does not help -- it refuses
// repositories owned by a DIFFERENT user, and a folder you unzipped is yours.
//
// Mirrored verbatim in clients/vscode/src/safeGit.ts. Two clients ran the same
// command and only one of them being fixed is precisely how the /mcp-server
// hijack survived d56e425.
var neutralisedGitConfig = []string{
	"core.fsmonitor=",
	"core.pager=cat",
	"core.sshCommand=",
	"core.alternateRefsCommand=",
	"diff.external=",
	"uploadpack.packObjectsHook=",
}

// safeGitArgs builds the argument vector for git inside an untrusted
// repository. The -c overrides must precede -C, or the repository is selected
// before they apply.
func safeGitArgs(dir string, subcommand ...string) []string {
	args := []string{"--no-pager"}
	for _, kv := range neutralisedGitConfig {
		args = append(args, "-c", kv)
	}
	// A read-only question must not write to a repository the user only asked
	// about.
	args = append(args, "--no-optional-locks", "-C", dir)
	return append(args, subcommand...)
}

func runGitStatus(workspace string) string {
	// An empty workspace is a REFUSAL, not a fallback to ".". The TUI's working
	// directory is whatever the user happened to launch it from, and reporting
	// on that is reporting on a repository nobody asked about -- the same
	// working-directory trust that d56e425 removed from this very file.
	if workspace == "" {
		return "no workspace is set, so there is no repository to report on"
	}
	cmd := exec.Command("git", safeGitArgs(workspace, "status", "-sb")...)
	// Not the workspace. Every path here is absolute, and staying out of the
	// repository keeps it that way if a relative one is ever added.
	cmd.Dir = ""
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Sprintf("git status failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "(git status: empty)"
	}
	return s
}

func formatInitChecklist(workspace, instructions string) string {
	return strings.TrimSpace(fmt.Sprintf(`workspace init checklist:
  workspace: %s
  1. Daemon running (it finds models.json beside its own binary)
  2. A provider key: /provider (any major provider), or MOCHIII_API_KEY, or run-proxy.sh
  3. Optional: ./daemon/mochiii-daemon index %s
  4. /model to pick a model; /account to see what is connected; /mcp-server for agent tools
  5. %s
  6. /help for all slash commands`, workspace, workspace, instructions))
}
