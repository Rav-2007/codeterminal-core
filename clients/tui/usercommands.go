package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/editapply"
	"mochiii/protocol"
)

// YOUR OWN COMMANDS, FROM .md FILES (owner, 2026-11-27).
//
// A command is a Markdown file whose body is a prompt: `.mochiii/commands/
// fix-lint.md` in a project is /fix-lint there, and `~/.mochiii/commands/
// standup.md` is /standup everywhere. A sub-folder is a prefix: `db/migrate.md`
// is /db:migrate. `$ARGUMENTS` in the body is what was typed after the name,
// and `$1` … `$9` its words.
//
// A COMMAND FILE CAN NARROW A TURN, NEVER WIDEN IT (protocol.go's Pipeline
// rule). Its front matter may say what it is for (`description`,
// `argument-hint`), ask for plan mode (`mode: plan`, read-only) or for the
// reasoning tier (`kind: reason`). Any other mode is refused when the file is
// read, and Claude Code's `allowed-tools` and `model` are reported and ignored.
// A body is sent as text, so a "!`command`" line in it is never run.
//
// A PROJECT'S COMMANDS COME WITH A CLONE, so they share the one answer about
// this project's MOCHIII.md (instructions.go): hidden until the user says yes,
// and the question names them. The user's own are always offered. A built-in
// command always wins a name, and /commands says which file lost.
//
// THE CLIENT READS THESE FILES, INSIDE AN os.Root, so a link cannot pull one in
// from outside its folder. The agent cannot read, list or write them: they are
// under .mochiii/, which editapply.ProtectedDirNames keeps from every tool, so
// an instruction planted in a turn cannot leave a command behind for later.

const (
	maxUserCommandsPerSource = 64
	maxUserCommandBytes      = 16 << 10
	maxUserCommandNameLen    = 64
	// userCommandRescan is how often the folders are looked at again while a
	// command is being typed: a stat of each file, no watcher.
	userCommandRescan = 2 * time.Second

	userSourceProject  = "project"
	userSourcePersonal = "yours"

	personalCommandsDir = "commands" // under ~/.mochiii
	claudeCommandsDir   = ".claude/commands"
)

var userCommandNamePattern = regexp.MustCompile(`^[a-z0-9_-]+(:[a-z0-9_-]+)*$`)

// userCommand is one command file, read.
type userCommand struct {
	name    string // without the slash: "fix-lint", "db:migrate"
	source  string // userSourceProject or userSourcePersonal
	file    string // as shown: ".mochiii/commands/fix-lint.md", "~/.mochiii/commands/standup.md"
	desc    string
	argHint string
	mode    string // "" or "plan"
	kind    string // "" or "reason"
	body    string
	notes   []string // what was ignored in it, in words
}

// userCommandSkip is a file that is not a command, and why.
type userCommandSkip struct{ file, why string }

// userCommandSet is everything read from the two folders.
type userCommandSet struct {
	project, personal []userCommand
	skipped           []userCommandSkip
	clashes           []userCommandSkip // a built-in's name: the built-in wins
	fingerprint       string
}

// userCommands is the set this client offers. Package state, as localState is:
// parseSlash and the popup are free functions, and one client has one project.
var userCommands struct {
	sync.Mutex
	set            userCommandSet
	projectRoot    string
	projectTrusted bool
	scannedAt      time.Time
}

// loadUserCommands reads both folders and makes the result what is offered.
func loadUserCommands(projectRoot string) {
	set := readUserCommands(projectRoot, userHomeDir())
	userCommands.Lock()
	defer userCommands.Unlock()
	userCommands.set, userCommands.projectRoot, userCommands.scannedAt = set, projectRoot, time.Now()
}

// userHomeDir is the home folder, "" when the system will not say.
func userHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// readUserCommands reads the project's folder and the user's own.
func readUserCommands(projectRoot, home string) userCommandSet {
	var set userCommandSet
	var prints []string
	if projectRoot != "" {
		cmds, skips, print := readCommandFolder(projectRoot, protocol.ProjectCommandsDir, userSourceProject, protocol.ProjectCommandsDir)
		set.project, set.skipped, prints = cmds, append(set.skipped, skips...), append(prints, print)
	}
	if home != "" {
		cmds, skips, print := readCommandFolder(filepath.Join(home, ".mochiii"), personalCommandsDir, userSourcePersonal, "~/.mochiii/commands")
		set.personal, set.skipped, prints = cmds, append(set.skipped, skips...), append(prints, print)
	}
	// A built-in keeps its name; the file that wanted it is listed instead.
	for _, list := range []*[]userCommand{&set.project, &set.personal} {
		kept := (*list)[:0]
		for _, c := range *list {
			if lookupBuiltinSlash(c.name) != nil {
				set.clashes = append(set.clashes, userCommandSkip{c.file, "/" + c.name + " is a built-in command"})
				continue
			}
			kept = append(kept, c)
		}
		*list = kept
	}
	// The user's own command keeps a name a project's also uses: the project's
	// is listed as the one that lost.
	mine := map[string]bool{}
	for _, c := range set.personal {
		mine[c.name] = true
	}
	kept := set.project[:0]
	for _, c := range set.project {
		if mine[c.name] {
			set.clashes = append(set.clashes, userCommandSkip{c.file, "/" + c.name + " is also one of yours, which wins"})
			continue
		}
		kept = append(kept, c)
	}
	set.project = kept
	set.fingerprint = strings.Join(prints, "\x00")
	return set
}

// readCommandFolder reads every *.md under dir, inside base, as one source.
// print changes whenever a file there is added, removed or changed.
func readCommandFolder(base, dir, source, display string) (cmds []userCommand, skips []userCommandSkip, print string) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, nil, ""
	}
	defer func() { _ = root.Close() }()
	var stamp strings.Builder
	var files []string
	_ = fs.WalkDir(root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			if p != dir {
				skips = append(skips, userCommandSkip{display + strings.TrimPrefix(p, dir), "cannot be read"})
			}
			return nil
		case d.IsDir():
			return nil
		case !strings.EqualFold(path.Ext(d.Name()), ".md"):
			return nil
		case !d.Type().IsRegular():
			skips = append(skips, userCommandSkip{display + strings.TrimPrefix(p, dir), "not a plain file (a link is not followed)"})
			return nil
		}
		files = append(files, p)
		if info, err := d.Info(); err == nil {
			fmt.Fprintf(&stamp, "%s %d %d;", p, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	sort.Strings(files)
	for _, p := range files {
		rel := strings.TrimPrefix(strings.TrimPrefix(p, dir), "/")
		shown := display + "/" + rel
		if len(cmds) >= maxUserCommandsPerSource {
			skips = append(skips, userCommandSkip{shown, fmt.Sprintf("over %d commands in one folder", maxUserCommandsPerSource)})
			continue
		}
		name, ok := userCommandName(rel)
		if !ok {
			skips = append(skips, userCommandSkip{shown, "a name may hold only a-z, 0-9, - and _ (a folder makes a prefix, as db:migrate)"})
			continue
		}
		data, err := readBoundedInRoot(root, p, maxUserCommandBytes)
		if err != nil {
			skips = append(skips, userCommandSkip{shown, err.Error()})
			continue
		}
		c, why := parseUserCommand(name, source, shown, data)
		if why != "" {
			skips = append(skips, userCommandSkip{shown, why})
			continue
		}
		cmds = append(cmds, c)
	}
	return cmds, skips, stamp.String()
}

// userCommandName is a command's name from its path under the folder:
// "db/migrate.md" is "db:migrate".
func userCommandName(rel string) (string, bool) {
	name := strings.TrimSuffix(rel, path.Ext(rel))
	name = strings.ReplaceAll(name, "/", ":")
	if len(name) > maxUserCommandNameLen || !userCommandNamePattern.MatchString(name) {
		return "", false
	}
	return name, true
}

// readBoundedInRoot reads a plain file inside root, refusing one over max.
func readBoundedInRoot(root *os.Root, name string, max int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, errors.New("cannot be read")
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	switch {
	case err != nil:
		return nil, errors.New("cannot be read")
	case !fi.Mode().IsRegular():
		return nil, errors.New("not a plain file")
	case fi.Size() > max:
		return nil, fmt.Errorf("over %d KB", max>>10)
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("cannot be read whole")
	}
	return data, nil
}

// parseUserCommand reads a command file's front matter and body. why is the
// reason it is not a command, "" when it is one.
func parseUserCommand(name, source, file string, data []byte) (c userCommand, why string) {
	if !utf8.Valid(data) {
		return c, "not UTF-8 text"
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	c = userCommand{name: name, source: source, file: file}
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		lines := strings.Split(rest, "\n")
		end := -1
		for i, line := range lines {
			if strings.TrimRight(line, " \t") == "---" {
				end = i
				break
			}
		}
		if end < 0 {
			return c, "its front matter (between --- lines) is never closed"
		}
		text = strings.Join(lines[end+1:], "\n")
		for _, line := range lines[:end] {
			key, value, ok := strings.Cut(line, ":")
			key, value = strings.TrimSpace(key), strings.Trim(strings.TrimSpace(value), `"'`)
			switch {
			case strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#"):
			case !ok:
				c.notes = append(c.notes, fmt.Sprintf("front matter line %q is not key: value, so it is ignored", strings.TrimSpace(line)))
			case key == "description":
				c.desc = value
			case key == "argument-hint":
				c.argHint = value
			case key == "mode":
				switch strings.ToLower(value) {
				case "":
				case "plan":
					c.mode = "plan"
				default:
					return c, fmt.Sprintf("mode: %s would widen what a turn may do; a command may ask only for plan", value)
				}
			case key == "kind":
				switch strings.ToLower(value) {
				case "":
				case promptKindReason:
					c.kind = promptKindReason
				default:
					return c, fmt.Sprintf("kind: %s is not one this client sends; a command may ask only for reason", value)
				}
			case key == "allowed-tools" || key == "model":
				c.notes = append(c.notes, key+" is not supported here, so it is ignored: tools and models are yours to choose")
			default:
				c.notes = append(c.notes, "front matter key "+key+" is not known, so it is ignored")
			}
		}
	}
	c.body = strings.TrimSpace(text)
	if c.body == "" {
		return c, "its body is empty: there is no prompt to send"
	}
	if strings.Contains(c.body, "!`") {
		c.notes = append(c.notes, "a !`command` in it is sent as text, never run")
	}
	return c, ""
}

// expand is the prompt the command sends for what was typed after its name.
func (c userCommand) expand(args string) string {
	args = strings.TrimSpace(args)
	words := splitCommandWords(args)
	placeholders := strings.Contains(c.body, "$ARGUMENTS")
	out := strings.ReplaceAll(c.body, "$ARGUMENTS", args)
	for i := 9; i >= 1; i-- { // $9 before $1, so "$1" is never read inside "$10"
		key := fmt.Sprintf("$%d", i)
		if strings.Contains(out, key) {
			placeholders = true
			word := ""
			if i <= len(words) {
				word = words[i-1]
			}
			out = strings.ReplaceAll(out, key, word)
		}
	}
	// A body that names no argument still gets what was typed, after it.
	if !placeholders && args != "" {
		out += "\n\n" + args
	}
	return out
}

// splitCommandWords splits typed arguments into words, a quoted stretch being
// one word: `"a b" c` is [a b] [c].
func splitCommandWords(s string) []string {
	var words []string
	var cur strings.Builder
	quote, inWord := rune(0), false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

// OFFERING THEM.

// setProjectCommandsTrusted says whether this project's commands are offered.
func setProjectCommandsTrusted(trusted bool) {
	userCommands.Lock()
	defer userCommands.Unlock()
	userCommands.projectTrusted = trusted
}

// offeredUserCommands are the commands a / may run now: the user's own, and the
// project's once the user said yes for the project.
func offeredUserCommands() []userCommand {
	userCommands.Lock()
	defer userCommands.Unlock()
	out := append([]userCommand(nil), userCommands.set.personal...)
	if userCommands.projectTrusted {
		out = append(out, userCommands.set.project...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// projectCommandCount is how many commands the project has, offered or not.
func projectCommandCount() int {
	userCommands.Lock()
	defer userCommands.Unlock()
	return len(userCommands.set.project)
}

// userCommandNamed is the offered command with that name.
func userCommandNamed(name string) (userCommand, bool) {
	for _, c := range offeredUserCommands() {
		if c.name == name {
			return c, true
		}
	}
	return userCommand{}, false
}

// lookupBuiltinSlash is the catalog's command with that name, nil for none.
// Here rather than in slash.go, which keeps its lines: the retrieval eval reads
// it in fixed windows, and lines added there cost a gated question (2026-12-02).
func lookupBuiltinSlash(name string) *slashDef {
	for i := range slashCatalog {
		if slashCatalog[i].Name == name {
			return &slashCatalog[i]
		}
	}
	return nil
}

// lookupUserCommand is lookupSlash's last resort: an offered command, as a
// local command that handleExtraSlash runs (runUserCommand).
func lookupUserCommand(name string) *slashDef {
	c, ok := userCommandNamed(name)
	if !ok {
		return nil
	}
	def := c.slashDef()
	return &def
}

// slashDef is the command as the popup and /help list it.
func (c userCommand) slashDef() slashDef {
	summary := c.source + " · "
	if c.desc != "" {
		summary += c.desc
	} else {
		summary += "from " + c.file
	}
	if c.argHint != "" {
		summary += "  " + c.argHint
	}
	return slashDef{Name: c.name, Kind: slashLocal, Summary: summary}
}

// allSlashDefs is the catalog, then the offered commands: what the / popup
// lists, built-ins first.
func allSlashDefs() []slashDef {
	out := append([]slashDef(nil), slashCatalog...)
	for _, c := range offeredUserCommands() {
		out = append(out, c.slashDef())
	}
	return out
}

// refreshUserCommands runs after every message (afterUpdate). It keeps which
// project commands are offered in step with the answer about the project, and
// while a command is being typed it looks at the folders again, at most every
// userCommandRescan, reading them only when a file there changed.
func (m chatModel) refreshUserCommands() {
	setProjectCommandsTrusted(m.instr.supported && m.instr.state != nil && m.instr.state.Trusted)
	if !strings.HasPrefix(m.input.Value(), "/") {
		return
	}
	userCommands.Lock()
	due := time.Since(userCommands.scannedAt) >= userCommandRescan
	root, was := userCommands.projectRoot, userCommands.set.fingerprint
	userCommands.Unlock()
	if !due || root == "" {
		return
	}
	if commandFolderPrint(root) == was {
		userCommands.Lock()
		userCommands.scannedAt = time.Now()
		userCommands.Unlock()
		return
	}
	loadUserCommands(root)
}

// fitBoxAndCommands is afterUpdate's step for the MOCHIII.md write box
// (instructions.go) and the commands a / offers: one call, so inline.go keeps
// its lines (the retrieval eval reads it in fixed windows; a line added there
// cost a question, 2026-12-01). It reports whether it changed m.
func (m *chatModel) fitBoxAndCommands() bool {
	m.refreshUserCommands()
	return m.sizeInstructionsEditor()
}

// commandFolderPrint is readUserCommands' fingerprint without reading a file.
func commandFolderPrint(projectRoot string) string {
	type folder struct{ base, dir string }
	var folders []folder
	if projectRoot != "" {
		folders = append(folders, folder{projectRoot, protocol.ProjectCommandsDir})
	}
	if home := userHomeDir(); home != "" {
		folders = append(folders, folder{filepath.Join(home, ".mochiii"), personalCommandsDir})
	}
	var prints []string
	for _, f := range folders {
		root, err := os.OpenRoot(f.base)
		if err != nil {
			prints = append(prints, "")
			continue
		}
		var stamp strings.Builder
		_ = fs.WalkDir(root.FS(), f.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.EqualFold(path.Ext(d.Name()), ".md") || !d.Type().IsRegular() {
				return nil
			}
			if info, err := d.Info(); err == nil {
				fmt.Fprintf(&stamp, "%s %d %d;", p, info.Size(), info.ModTime().UnixNano())
			}
			return nil
		})
		_ = root.Close()
		prints = append(prints, stamp.String())
	}
	return strings.Join(prints, "\x00")
}

// RUNNING ONE.

// runUserCommand sends the command's prompt as an ordinary question, with its
// mode and kind. The chat shows what was typed, under the file it came from.
func (m chatModel) runUserCommand(c userCommand, args string) (tea.Model, tea.Cmd) {
	shown := "/" + c.name
	if args = strings.TrimSpace(args); args != "" {
		shown += " " + args
	}
	m.appendTurn(turn{role: roleSystem, text: "from " + c.file})
	return m.beginTurn(shown, c.expand(args), c.kind, c.mode, nil)
}

// /commands.

const commandsUsage = "/commands                  your commands and this project's, and what was skipped\n" +
	"/commands new <name>       write a project command to fill in (/commands new --mine <name>: one of yours)\n" +
	"/commands share            let git see .mochiii/commands/, so the project's commands can be committed\n" +
	"/commands import           copy this project's .claude/commands/ here, to read and keep"

// commandTemplate is what /commands new writes.
const commandTemplate = `---
description: what this command does, in a few words
argument-hint: <what to type after the name>
---
Write the prompt here. $ARGUMENTS is everything typed after the command's name,
and $1, $2 ... are its words ("quoted words" count as one).
`

// commandsCommand is /commands and its words.
func (m chatModel) commandsCommand(args string) (tea.Model, tea.Cmd) {
	word, rest, _ := strings.Cut(strings.TrimSpace(args), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "":
		loadUserCommands(m.workspaceRoot)
		return m.sayLocally(m.commandsListing())
	case "new":
		return m.sayLocally(m.newUserCommand(rest))
	case "share":
		return m.sayLocally(shareProjectCommands(m.workspaceRoot))
	case "import":
		return m.sayLocally(m.importClaudeCommands())
	}
	return m.sayLocally(commandsUsage)
}

// commandsListing is what /commands says.
func (m chatModel) commandsListing() string {
	userCommands.Lock()
	set, trusted := userCommands.set, userCommands.projectTrusted
	userCommands.Unlock()

	var b strings.Builder
	b.WriteString("Your commands (/name runs one; a built-in keeps its name):\n")
	list := func(title string, cmds []userCommand, offered bool) {
		fmt.Fprintf(&b, "\n%s\n", title)
		if len(cmds) == 0 {
			b.WriteString("  none\n")
			return
		}
		for _, c := range cmds {
			line := c.desc
			if c.argHint != "" {
				line += "  " + c.argHint
			}
			if c.mode != "" {
				line += "  [mode: " + c.mode + "]"
			}
			if c.kind != "" {
				line += "  [kind: " + c.kind + "]"
			}
			mark := ""
			if !offered {
				mark = " (not offered yet)"
			}
			fmt.Fprintf(&b, "  /%-16s %s%s\n", c.name, sanitizeText(line), mark)
			for _, n := range c.notes {
				fmt.Fprintf(&b, "  %-17s ⚠ %s\n", "", sanitizeText(n))
			}
		}
	}
	list("this project's ("+protocol.ProjectCommandsDir+"/)", set.project, trusted)
	list("yours (~/.mochiii/commands/)", set.personal, true)
	if len(set.project) > 0 && !trusted {
		b.WriteString("\nThis project's commands are offered once you say yes to this project's " + protocol.InstructionsFile +
			" and commands: you are asked at your next question, or /instructions on.\n")
	}
	if len(set.skipped)+len(set.clashes) > 0 {
		b.WriteString("\nnot commands:\n")
		for _, s := range append(append([]userCommandSkip(nil), set.skipped...), set.clashes...) {
			fmt.Fprintf(&b, "  %s: %s\n", sanitizeText(s.file), sanitizeText(s.why))
		}
	}
	if hidden := ignoredCommandFiles(m.workspaceRoot, set.project); hidden != "" {
		b.WriteString("\n⚠ git does not see " + hidden + ": /commands share lets it, so the commands can be committed.\n")
	}
	b.WriteString("\n" + commandsUsage)
	return b.String()
}

// ignoredCommandFiles is the first of the project's command files git would
// ignore, with the .gitignore line that does it, "" for none (or no git).
func ignoredCommandFiles(projectRoot string, cmds []userCommand) string {
	if projectRoot == "" || len(cmds) == 0 {
		return ""
	}
	// Paths relative to the project (git runs in it, safeGitArgs), given and
	// answered NUL-separated (-z --stdin), so nothing is quoted. Without -z,
	// Windows' git quoted the path and escaped its backslashes (CI, 2026-12-01).
	var paths strings.Builder
	for _, c := range cmds {
		paths.WriteString(c.file + "\x00")
	}
	cmd := exec.Command("git", safeGitArgs(projectRoot, "check-ignore", "-v", "-z", "--stdin")...)
	cmd.Stdin = strings.NewReader(paths.String())
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return "" // exit 1: nothing is ignored; or no git, or not a repository
	}
	// source NUL line NUL pattern NUL path NUL, for each ignored path.
	f := strings.Split(string(out), "\x00")
	if len(f) < 4 {
		return ""
	}
	return sanitizeText(filepath.ToSlash(f[3])) + " (" + sanitizeText(f[0]+":"+f[1]+":"+f[2]) + ")"
}

// newUserCommand writes a command to fill in: in the project, or with --mine
// in the user's own folder. It never overwrites.
func (m chatModel) newUserCommand(args string) string {
	mine := false
	if rest, ok := strings.CutPrefix(args, "--mine"); ok {
		mine, args = true, strings.TrimSpace(rest)
	}
	name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args)), "/")
	if _, ok := userCommandName(strings.ReplaceAll(name, ":", "/") + ".md"); !ok || name == "" {
		return "usage: /commands new <name>   (a-z, 0-9, - and _; db:migrate makes a db folder)"
	}
	if lookupBuiltinSlash(name) != nil {
		return "/" + name + " is a built-in command, which would keep its name; choose another"
	}
	base, dir, shown := m.workspaceRoot, protocol.ProjectCommandsDir, protocol.ProjectCommandsDir
	if mine {
		home := userHomeDir()
		if home == "" {
			return "⚠ the system does not say where your home folder is"
		}
		base, dir, shown = filepath.Join(home, ".mochiii"), personalCommandsDir, "~/.mochiii/commands"
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "⚠ " + sanitizeText(err.Error())
		}
	}
	rel := path.Join(dir, strings.ReplaceAll(name, ":", "/")+".md")
	if err := writeNewInRoot(base, rel, []byte(commandTemplate)); err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	shownFile := shown + "/" + strings.ReplaceAll(name, ":", "/") + ".md"
	loadUserCommands(m.workspaceRoot)
	if mine {
		return "Wrote " + shownFile + ". Fill it in; then /" + name + " runs it, in every project."
	}
	msg := "Wrote " + shownFile + ". Fill it in; then /" + name + " runs it in this project."
	msg += "\n" + shareProjectCommands(m.workspaceRoot)
	if !(m.instr.state != nil && m.instr.state.Trusted) {
		msg += "\nThis project's commands are offered once you say yes for the project (asked at your next question, or /instructions on)."
	}
	return msg
}

// writeNewInRoot creates rel inside base, folders and all, and fails if it is there.
func writeNewInRoot(base, rel string, data []byte) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(path.Dir(rel), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists; edit it instead", rel)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// shareProjectCommands lets git see .mochiii/commands/ and keeps the rest of
// .mochiii/ ignored (editapply.AllowCommandsInGitignore), and says what it did.
func shareProjectCommands(projectRoot string) string {
	changed, err := editapply.AllowCommandsInGitignore(projectRoot)
	switch {
	case err != nil:
		return "⚠ .gitignore was not changed: " + sanitizeText(err.Error())
	case changed:
		return ".gitignore now ignores what is in .mochiii/ except .mochiii/commands/, so the project's commands can be committed."
	}
	return ".gitignore already lets git see .mochiii/commands/."
}

// importClaudeCommands copies the project's .claude/commands/*.md into
// .mochiii/commands/ for the user to read and keep: never over a file that is
// there, and never into a turn.
func (m chatModel) importClaudeCommands() string {
	root, err := os.OpenRoot(m.workspaceRoot)
	if err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	defer func() { _ = root.Close() }()
	var copied, skipped []string
	_ = fs.WalkDir(root.FS(), claudeCommandsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(path.Ext(d.Name()), ".md") {
			return nil
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, claudeCommandsDir), "/")
		if len(copied) >= maxUserCommandsPerSource {
			skipped = append(skipped, rel+": over the limit of one folder")
			return nil
		}
		if !d.Type().IsRegular() {
			skipped = append(skipped, rel+": not a plain file (a link is not followed)")
			return nil
		}
		data, err := readBoundedInRoot(root, p, maxUserCommandBytes)
		if err != nil {
			skipped = append(skipped, rel+": "+err.Error())
			return nil
		}
		if err := writeNewInRoot(m.workspaceRoot, path.Join(protocol.ProjectCommandsDir, rel), data); err != nil {
			skipped = append(skipped, rel+": "+err.Error())
			return nil
		}
		copied = append(copied, rel)
		return nil
	})
	if len(copied)+len(skipped) == 0 {
		return "This project has no .claude/commands/*.md to copy."
	}
	loadUserCommands(m.workspaceRoot)
	var b strings.Builder
	fmt.Fprintf(&b, "Copied %d file(s) from .claude/commands/ to %s/:\n", len(copied), protocol.ProjectCommandsDir)
	for _, c := range copied {
		b.WriteString("  " + sanitizeText(c) + "\n")
	}
	for _, s := range skipped {
		b.WriteString("  not copied: " + sanitizeText(s) + "\n")
	}
	b.WriteString("Read them before you use them: /commands lists them, with what in them is not supported here.\n")
	b.WriteString(shareProjectCommands(m.workspaceRoot))
	return b.String()
}

// shownCommandLines is how much of each command's prompt the question's v
// shows; /commands names the file for the rest.
const shownCommandLines = 40

// projectCommandsShown is the project's commands as the question's v shows
// them, before the user says whether to use them: each one's file and mode,
// and the prompt it would send.
func projectCommandsShown() string {
	userCommands.Lock()
	cmds := append([]userCommand(nil), userCommands.set.project...)
	userCommands.Unlock()
	var b strings.Builder
	b.WriteString("── this project's commands (" + protocol.ProjectCommandsDir + "/) ──")
	for _, c := range cmds {
		fmt.Fprintf(&b, "\n/%s  from %s", c.name, sanitizeText(c.file))
		if c.mode != "" {
			b.WriteString("  [mode: " + c.mode + "]")
		}
		lines := strings.Split(sanitizeText(c.body), "\n")
		more := 0
		if len(lines) > shownCommandLines {
			lines, more = lines[:shownCommandLines], len(lines)-shownCommandLines
		}
		for _, l := range lines {
			b.WriteString("\n    " + l)
		}
		if more > 0 {
			fmt.Fprintf(&b, "\n    … %d more line(s) in the file", more)
		}
	}
	b.WriteString("\n── end of the commands ──")
	return b.String()
}

// formatUserCommandsHelp is /help's group for the offered commands.
func formatUserCommandsHelp() string {
	cmds := offeredUserCommands()
	hidden := projectCommandCount() > 0 && !projectCommandsOffered()
	if len(cmds) == 0 && !hidden {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nyour commands:\n")
	for _, c := range cmds {
		def := c.slashDef()
		fmt.Fprintf(&b, "  /%-12s %s\n", def.Name, sanitizeText(def.Summary))
	}
	if hidden {
		b.WriteString("  (this project's commands are offered once you say yes for the project: /commands)\n")
	}
	return b.String()
}

// projectCommandsOffered reports whether the project's commands are offered.
func projectCommandsOffered() bool {
	userCommands.Lock()
	defer userCommands.Unlock()
	return userCommands.projectTrusted
}
