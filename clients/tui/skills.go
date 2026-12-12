package tui

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"mochiii/editapply"
	"mochiii/protocol"
)

// /skills (2026-12-05; daemon/skills.go, docs/SKILLS.md).
//
// A skill is a folder with a SKILL.md that says, in its front matter, when it
// applies, and then how to do the task. The daemon reads them -- the user's own
// in ~/.mochiii/skills, a project's in .mochiii/skills -- lists them for the
// model, and opens one when a request matches. This file is the terminal's
// half: /skills lists them (as the daemon reads them, so there is one parser),
// runs one for a question, writes a new one, copies Claude Code's, and lets git
// see the project's folder.
//
// RUNNING ONE IS THE ONLY WAY A SKILL NARROWS A TURN: `/skills <name>
// <request>` sends the request with the skill named (protocol.PromptExtras), and
// the daemon gives the turn only the tools its allowed-tools names. A project's
// skills wait for the same answer as its MOCHIII.md and commands
// (instructions.go): the question names them, v shows them, and one added or
// changed after the yes is said once.

const skillsUsage = "/skills                     your skills and this project's, and any that are not used\n" +
	"/skills <name> <request>    run one for this request: the turn has only the tools its allowed-tools names\n" +
	"/skills new <name>          write a project skill to fill in (/skills new --mine <name>: one of yours)\n" +
	"/skills add <github link>   fetch a skill, show it, and add it to the project if you say yes (--mine: to yours)\n" +
	"/skills import              copy this project's .claude/skills/ here (--mine: your ~/.claude/skills/ into yours)\n" +
	"/skills share               let git see .mochiii/skills/, so the project's skills can be committed"

// skillTemplate is what /skills new writes; %s is the name.
const skillTemplate = `---
name: %s
description: When Mochiii should use this skill, in one sentence: name the files, commands or kind of task it is for.
# allowed-tools: read_file, grep    (optional: when you run it with /skills %s, the turn has only these)
---
Write down what is SPECIFIC to this project, the things the model cannot guess or look up: names, numbers,
conventions, the exact commands, and the order of the steps. Then the checks, and what done looks like.

Put a job's deterministic part in a script beside this file (scripts/check.py, .js or .sh) and say when to
run it: the model runs it with run_skill_script, in a sandbox without network, each run yours to approve.
Other files in this folder are references the model can open as text.
`

// skillNamePattern is a skill's name, as the daemon reads it (daemon/skills.go).
var skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

const (
	claudeSkillsDir        = ".claude/skills"
	personalSkillsRel      = ".mochiii/skills"
	maxSkillImportFiles    = 32
	maxSkillImportBytes    = 32 << 10
	maxSkillsImported      = 64
	shownSkillLines        = 8
	maxSkillFoldersWalked  = 512
	skillFileNameForClient = "SKILL.md"
)

// projectSkillCount is how many skills the project has, as the daemon last
// said (protocol.InstructionsState.Skills).
func (m chatModel) projectSkillCount() int {
	if st := m.instr.state; st != nil {
		return st.Skills
	}
	return 0
}

// THE QUESTION, WITH SKILLS IN IT.

// askedAboutWithSkills is askedAbout for a project that has skills: what there
// is, listed ("MOCHIII.md (...), 2 commands in ... and 3 skills in ...").
func (m chatModel) askedAboutWithSkills() (lead, short string) {
	var leads, shorts []string
	if m.instructionsFileUsable() {
		leads = append(leads, "instructions for Mochiii in "+protocol.InstructionsFile+" ("+
			sizeAndLines(m.instr.state.Bytes, m.instr.state.Lines)+")")
		shorts = append(shorts, protocol.InstructionsFile)
	}
	if n := projectCommandCount(); n == 1 {
		leads, shorts = append(leads, "a command in "+protocol.ProjectCommandsDir), append(shorts, "commands")
	} else if n > 1 {
		leads = append(leads, fmt.Sprintf("%d commands in %s", n, protocol.ProjectCommandsDir))
		shorts = append(shorts, "commands")
	}
	if k := m.projectSkillCount(); k == 1 {
		leads = append(leads, "a skill in "+protocol.ProjectSkillsDir)
	} else {
		leads = append(leads, fmt.Sprintf("%d skills in %s", k, protocol.ProjectSkillsDir))
	}
	shorts = append(shorts, "skills")
	return joinAnd(leads), joinAnd(shorts)
}

// joinAnd is "a", "a and b", "a, b and c".
func joinAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// skillsQuestionText is questionText for a project that has skills.
func skillsQuestionText(lead string, hasFile, hasCommands, one bool) string {
	if one {
		return "This project has " + lead + ". It came with the repository: whoever can change it wrote it. " +
			"Once you say yes, the model is told of it and opens it when a request matches it; until then it is " +
			"not used, and your question waits for your answer."
	}
	var uses []string
	if hasFile {
		uses = append(uses, "every question in this project is answered with "+protocol.InstructionsFile)
	}
	if hasCommands {
		uses = append(uses, "the commands are offered beside your own")
	}
	uses = append(uses, "the model is told of the skills and opens one when a request matches it")
	return "This project has " + lead + ". They came with the repository: whoever can change it wrote them. " +
		"Once you say yes, " + joinAnd(uses) + "; until then they are not used, and your question waits for your answer."
}

// skillsAnsweredLine is answeredLine for a project that has skills.
func skillsAnsweredLine(about string, yes bool) string {
	if yes {
		return "Using this project's " + about + " from now on. /skills lists the skills; /instructions off stops " +
			"using them all."
	}
	return "This project's " + about + " are not used here. /instructions on uses them."
}

// commandsAndSkillsShown is what v shows when there is no MOCHIII.md.
func (m chatModel) commandsAndSkillsShown() string {
	var parts []string
	if projectCommandCount() > 0 {
		parts = append(parts, projectCommandsShown())
	}
	if m.projectSkillCount() > 0 {
		parts = append(parts, projectSkillsShown(m.workspaceRoot))
	}
	return strings.Join(parts, "\n\n")
}

// projectSkillsShown is the start of each of the project's SKILL.md files, for
// the user to read before saying yes: read here, inside the project, bounded,
// links not followed. Shown, never parsed: the daemon decides what a skill is.
func projectSkillsShown(projectRoot string) string {
	var b strings.Builder
	b.WriteString("── this project's skills (" + protocol.ProjectSkillsDir + "/) ──")
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return b.String() + "\n⚠ " + sanitizeText(err.Error())
	}
	defer func() { _ = root.Close() }()
	for _, name := range skillFolders(root, protocol.ProjectSkillsDir) {
		file := path.Join(protocol.ProjectSkillsDir, name, skillFileNameForClient)
		data, err := readBoundedInRoot(root, file, maxSkillImportBytes)
		if err != nil {
			fmt.Fprintf(&b, "\n%s  ⚠ %s", name, sanitizeText(err.Error()))
			continue
		}
		fmt.Fprintf(&b, "\n%s  from %s", name, file)
		lines := strings.Split(strings.TrimRight(sanitizeText(string(data)), "\n"), "\n")
		more := 0
		if len(lines) > shownSkillLines {
			lines, more = lines[:shownSkillLines], len(lines)-shownSkillLines
		}
		for _, l := range lines {
			b.WriteString("\n    " + l)
		}
		if more > 0 {
			fmt.Fprintf(&b, "\n    … %d more line(s) in the file", more)
		}
	}
	return b.String()
}

// skillFolders is the folders under dir inside root that hold a SKILL.md,
// sorted; links are not followed.
func skillFolders(root *os.Root, dir string) []string {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil
	}
	var names []string
	for i, e := range entries {
		if i == maxSkillFoldersWalked {
			break
		}
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if fi, err := root.Lstat(path.Join(dir, e.Name(), skillFileNameForClient)); err == nil && fi.Mode().IsRegular() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// changedSkillsLine is the one line a change in the project's skills gets.
func changedSkillsLine(changed []string) string {
	shown := make([]string, 0, len(changed))
	for _, c := range changed {
		if len(c) < 2 {
			continue
		}
		word := map[byte]string{'+': "added", '~': "changed", '-': "removed"}[c[0]]
		shown = append(shown, sanitizeText(c[1:])+" "+word)
	}
	return "This project's skills changed since you last saw them (" + strings.Join(shown, ", ") + ") — /skills to read them"
}

// /skills.

// skillsCommand is /skills and its words.
func (m chatModel) skillsCommand(args string) (tea.Model, tea.Cmd) {
	if !m.instr.skills {
		return m.sayLocally("⚠ the Mochiii service answering here predates skills: update it, or restart it after updating")
	}
	word, rest, _ := strings.Cut(strings.TrimSpace(args), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "":
		return m, submitInstructions(m.clientName, protocol.InstructionsActionSkills, "", whySkills)
	case "new":
		return m.sayLocally(m.newSkill(rest))
	case "import":
		return m.sayLocally(m.importClaudeSkills(rest))
	case "add":
		return m.addSkill(rest)
	case "share":
		return m.sayLocally(shareProjectSkills(m.workspaceRoot))
	case "help":
		return m.sayLocally(skillsUsage)
	}
	if !skillNamePattern.MatchString(word) {
		return m.sayLocally(skillsUsage)
	}
	if rest == "" {
		return m.sayLocally("/skills " + word + " <request>: say what to do with it, e.g. /skills " + word +
			" for the changes since v1.2")
	}
	return m.beginTurnWith("/skills "+word+" "+rest, rest, "", "", nil, taskFields{skill: word})
}

// skillsListed says what /skills found.
func (m chatModel) skillsListed(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	if why := msg.failure(); why != "" {
		return m.sayLocally("⚠ " + why)
	}
	return m.sayLocally(skillsListing(msg.resp.SkillList, m.instr.state))
}

// skillsListing is /skills' text.
func skillsListing(list []protocol.SkillInfo, st *protocol.InstructionsState) string {
	var b strings.Builder
	b.WriteString("Skills (the model opens one when a request matches its description; /skills <name> <request> runs one):\n")
	section := func(title, source string) {
		fmt.Fprintf(&b, "\n%s\n", title)
		n := 0
		for _, s := range list {
			if s.Source != source || s.Problem != "" {
				continue
			}
			n++
			mark := ""
			if !s.InUse {
				mark = " (not in use yet)"
			}
			fmt.Fprintf(&b, "  %-18s %s%s\n", sanitizeText(s.Name), sanitizeText(s.Description), mark)
			if len(s.AllowedTools) > 0 {
				fmt.Fprintf(&b, "  %-18s run with /skills: only %s\n", "", sanitizeText(strings.Join(s.AllowedTools, ", ")))
			}
			if len(s.Scripts) > 0 {
				fmt.Fprintf(&b, "  %-18s scripts: %s (each run asked, in a sandbox without network)\n", "",
					sanitizeText(strings.Join(s.Scripts, ", ")))
			}
			for _, note := range s.Notes {
				fmt.Fprintf(&b, "  %-18s ⚠ %s\n", "", sanitizeText(note))
			}
		}
		if n == 0 {
			b.WriteString("  none\n")
		}
	}
	section("this project's ("+protocol.ProjectSkillsDir+"/)", "project")
	section("yours (~/.mochiii/skills/)", "yours")
	var problems []string
	for _, s := range list {
		if s.Problem != "" {
			problems = append(problems, fmt.Sprintf("  %s: %s", sanitizeText(s.Name), sanitizeText(s.Problem)))
		}
	}
	if len(problems) > 0 {
		b.WriteString("\nnot skills:\n" + strings.Join(problems, "\n") + "\n")
	}
	if st != nil && st.Skills > 0 && !st.Trusted {
		b.WriteString("\nThis project's skills are used once you say yes to this project: you are asked at your next " +
			"question, or /instructions on.\n")
	}
	b.WriteString("\n" + skillsUsage)
	return b.String()
}

// skillsBase is where /skills new and import write: the project's folder, or,
// with --mine, the user's own. rel is the skills folder inside base.
func (m chatModel) skillsBase(mine bool) (base, rel, shown string, err error) {
	if mine {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", "", fmt.Errorf("your home folder is unknown: %w", err)
		}
		return home, personalSkillsRel, "~/" + personalSkillsRel, nil
	}
	if m.workspaceRoot == "" {
		return "", "", "", fmt.Errorf("no project is open here; /skills new --mine <name> writes one of yours")
	}
	return m.workspaceRoot, protocol.ProjectSkillsDir, protocol.ProjectSkillsDir, nil
}

// newSkill is /skills new [--mine] <name>.
func (m chatModel) newSkill(args string) string {
	mine := false
	if rest, ok := strings.CutPrefix(args, "--mine"); ok {
		mine, args = true, strings.TrimSpace(rest)
	}
	name := strings.TrimSpace(args)
	if !skillNamePattern.MatchString(name) {
		return "/skills new <name>: a name of lowercase letters, digits and -, e.g. /skills new release-notes"
	}
	base, rel, shown, err := m.skillsBase(mine)
	if err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	file := path.Join(rel, name, skillFileNameForClient)
	if err := writeNewInRoot(base, file, []byte(fmt.Sprintf(skillTemplate, name, name))); err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	msg := "Wrote " + path.Join(shown, name, skillFileNameForClient) + ". Fill in its description (when to use it) " +
		"and the procedure; the model is told of it from your next question."
	if !mine {
		msg += "\n" + shareProjectSkills(m.workspaceRoot)
	}
	return msg
}

// importClaudeSkills is /skills import [--mine]: Claude Code's skill folders
// copied like for like, the project's .claude/skills/<name>/ into its
// .mochiii/skills, or with --mine the user's ~/.claude/skills/<name>/ into
// ~/.mochiii/skills, file by file: never over a skill that is there, links
// never followed, bounded. Copied to be read and kept, not run.
func (m chatModel) importClaudeSkills(args string) string {
	mine := strings.TrimSpace(args) == "--mine"
	from, fromShown := m.workspaceRoot, "This project"
	if mine {
		home, err := os.UserHomeDir()
		if err != nil {
			return "⚠ your home folder is unknown: " + sanitizeText(err.Error())
		}
		from, fromShown = home, "Your home folder"
	} else if m.workspaceRoot == "" {
		return "⚠ no project is open here, so there is no .claude/skills/ to copy (--mine copies your ~/.claude/skills/)"
	}
	src, err := os.OpenRoot(from)
	if err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	defer func() { _ = src.Close() }()
	base, rel, shown, err := m.skillsBase(mine)
	if err != nil {
		return "⚠ " + sanitizeText(err.Error())
	}
	names := skillFolders(src, claudeSkillsDir)
	if len(names) == 0 {
		return fromShown + " has no skills in " + claudeSkillsDir + "/ to copy."
	}
	var copied, skipped []string
	for i, name := range names {
		switch {
		case i == maxSkillsImported:
			skipped = append(skipped, name+": over the limit of one folder")
			continue
		case !skillNamePattern.MatchString(name):
			skipped = append(skipped, name+": not a skill name (lowercase letters, digits and -)")
			continue
		}
		if dst, err := os.OpenRoot(base); err == nil {
			_, statErr := dst.Lstat(path.Join(rel, name))
			_ = dst.Close()
			if statErr == nil {
				skipped = append(skipped, name+": "+path.Join(shown, name)+" is already there")
				continue
			}
		}
		n, why := copySkillFolder(src, path.Join(claudeSkillsDir, name), base, path.Join(rel, name))
		if why != "" {
			skipped = append(skipped, name+": "+why)
			continue
		}
		copied = append(copied, fmt.Sprintf("%s (%d file(s))", name, n))
	}
	var b strings.Builder
	if len(copied) > 0 {
		fmt.Fprintf(&b, "Copied into %s/: %s. Read them with /skills; a skill's script runs only when the model asks and you say yes.",
			shown, strings.Join(copied, ", "))
		if !mine {
			b.WriteString("\n" + shareProjectSkills(m.workspaceRoot))
		}
	}
	for _, s := range skipped {
		b.WriteString("\n⚠ not copied: " + sanitizeText(s))
	}
	return strings.TrimSpace(b.String())
}

// copySkillFolder copies the plain files under from (inside src) to to (inside
// the folder base), keeping their paths: at most maxSkillImportFiles files of
// maxSkillImportBytes. why says why none was copied.
func copySkillFolder(src *os.Root, from, base, to string) (int, string) {
	type file struct {
		rel  string
		data []byte
	}
	var files []file
	why := ""
	_ = fs.WalkDir(src.FS(), from, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			why = "cannot be read"
			return fs.SkipAll
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return nil // a link is not followed
		case len(files) == maxSkillImportFiles:
			why = fmt.Sprintf("it has more than %d files", maxSkillImportFiles)
			return fs.SkipAll
		}
		data, err := readBoundedInRoot(src, p, maxSkillImportBytes)
		if err != nil {
			why = strings.TrimPrefix(p, from+"/") + ": " + err.Error()
			return fs.SkipAll
		}
		files = append(files, file{strings.TrimPrefix(p, from+"/"), data})
		return nil
	})
	if why != "" {
		return 0, why
	}
	hasSkill := false
	for _, f := range files {
		hasSkill = hasSkill || f.rel == skillFileNameForClient
	}
	if !hasSkill {
		return 0, "it has no " + skillFileNameForClient
	}
	for _, f := range files {
		if err := writeNewInRoot(base, path.Join(to, f.rel), f.data); err != nil {
			return 0, err.Error()
		}
	}
	return len(files), ""
}

// shareProjectSkills lets git see .mochiii/skills/ and keeps the rest of
// .mochiii/ ignored (editapply.AllowSkillsInGitignore), and says what it did.
func shareProjectSkills(projectRoot string) string {
	if projectRoot == "" {
		return "⚠ no project is open here"
	}
	changed, err := editapply.AllowSkillsInGitignore(filepath.Clean(projectRoot))
	switch {
	case err != nil:
		return "⚠ .gitignore was not changed: " + sanitizeText(err.Error())
	case changed:
		return ".gitignore now lets git see " + protocol.ProjectSkillsDir + "/, so the project's skills can be committed."
	}
	return ".gitignore already lets git see " + protocol.ProjectSkillsDir + "/."
}

// /skills add.
//
// THE DAEMON FETCHES AND READS IT; THIS SHOWS IT AND WRITES IT ON A YES
// (daemon/skillsadd.go). The whole SKILL.md is shown, with what a turn ignores
// in it, its other files, which scripts could run (the daemon's verdict,
// SkillInfo.Scripts), and which are scripts that never run.
// Nothing is written until y, and never over a skill that is there.

// untrustedText is fetched text made safe to show: every escape sequence out,
// colours too (sanitizeText keeps those, for the model's own highlighting).
func untrustedText(s string) string { return sanitizeText(ansi.Strip(s)) }

// skillAdd is one /skills add: fetching while fetched is nil, then asked about.
type skillAdd struct {
	mine    bool
	link    string
	fetched *protocol.SkillFetch
}

// asking says the fetched skill waits for y or n.
func (a *skillAdd) asking() bool { return a != nil && a.fetched != nil }

func (a *skillAdd) question() string {
	where := protocol.ProjectSkillsDir
	if a.mine {
		where = "~/" + personalSkillsRel
	}
	return "Add the skill " + untrustedText(a.fetched.Info.Name) + " to " + where + "?  y yes · n no"
}

// scriptExtensions are files a skill may tell the model to run. Said in the
// review when Mochiii would NOT run one (the daemon decides which it would:
// SkillInfo.Scripts), so a step that names it is known to need something else.
var scriptExtensions = map[string]bool{".py": true, ".sh": true, ".bash": true, ".js": true, ".mjs": true, ".ts": true,
	".rb": true, ".pl": true, ".ps1": true, ".bat": true, ".cmd": true, ".go": true, ".php": true, ".lua": true}

// addSkill is /skills add [--mine] <link>: the fetch, off the UI thread.
func (m chatModel) addSkill(args string) (tea.Model, tea.Cmd) {
	mine := false
	if rest, ok := strings.CutPrefix(args, "--mine"); ok {
		mine, args = true, strings.TrimSpace(rest)
	}
	link := strings.TrimSpace(args)
	if link == "" || strings.ContainsAny(link, " \t") {
		return m.sayLocally("/skills add <github link>: the link of a folder that holds a SKILL.md, e.g.\n" +
			"/skills add https://github.com/owner/repo/tree/main/skills/name   (--mine: add it to yours, for every project)")
	}
	if !mine && m.workspaceRoot == "" {
		return m.sayLocally("⚠ no project is open here; /skills add --mine <link> adds it to yours")
	}
	m.instr.adding = &skillAdd{mine: mine, link: link}
	next, _ := m.sayLocally("Fetching " + untrustedText(link) + " …")
	return next, submitInstructions(m.clientName, protocol.InstructionsActionSkillFetch, link, whySkillAdd)
}

// skillFetched shows what the daemon fetched and asks, or says why not.
func (m chatModel) skillFetched(msg instructionsResultMsg) (tea.Model, tea.Cmd) {
	add := m.instr.adding
	if add == nil || add.fetched != nil || add.link != msg.req.Text {
		return m, nil // an earlier /skills add, since replaced
	}
	m.instr.adding = nil
	if why := msg.failure(); why != "" {
		return m.sayLocally("⚠ not added: " + why)
	}
	f := msg.resp.Fetched
	if f == nil {
		return m.sayLocally("⚠ the Mochiii service answering here cannot fetch skills: update it, or restart it after updating")
	}
	if len(f.Folders) > 0 || (len(f.Files) == 0 && f.Info.Problem != "") {
		text := "⚠ not added: " + untrustedText(f.Info.Problem) + "."
		if len(f.Folders) > 0 {
			text += " Its folders, to add one by:"
			flag := ""
			if add.mine {
				flag = "--mine "
			}
			for _, l := range f.Folders {
				text += "\n  /skills add " + flag + untrustedText(l)
			}
		}
		return m.sayLocally(text)
	}
	review := skillAddReview(f, add.mine)
	if f.Info.Problem != "" {
		return m.sayLocally(review + "\n\n⚠ not added: " + untrustedText(f.Info.Problem) + ".")
	}
	add.fetched = f
	m.instr.adding = add
	m.noteQuestionShown()
	return m.sayLocally(review)
}

// skillAddReview is what the user reads before the yes: the whole SKILL.md,
// then, just above the question, the skill as a turn reads it and its files.
func skillAddReview(f *protocol.SkillFetch, mine bool) string {
	var b strings.Builder
	info := f.Info
	fmt.Fprintf(&b, "Skill %s, from %s\n", untrustedText(info.Name), untrustedText(f.From))
	b.WriteString("──── SKILL.md ────\n")
	b.WriteString(strings.TrimRight(untrustedText(string(f.Files[0].Data)), "\n"))
	b.WriteString("\n──────────────────\n")
	fmt.Fprintf(&b, "  when it is used: %s\n", untrustedText(info.Description))
	if len(info.AllowedTools) > 0 {
		fmt.Fprintf(&b, "  run with /skills: only %s\n", untrustedText(strings.Join(info.AllowedTools, ", ")))
	}
	for _, n := range info.Notes {
		fmt.Fprintf(&b, "  ⚠ %s\n", untrustedText(n))
	}
	var files, scripts, runnable []string
	total := 0
	for _, file := range f.Files {
		total += len(file.Data)
		files = append(files, fmt.Sprintf("%s (%s)", untrustedText(file.Path), humanBytes(len(file.Data))))
		switch {
		case slices.Contains(f.Info.Scripts, file.Path):
			runnable = append(runnable, untrustedText(file.Path))
		case scriptExtensions[strings.ToLower(path.Ext(file.Path))]:
			scripts = append(scripts, untrustedText(file.Path))
		}
	}
	fmt.Fprintf(&b, "  files: %s, %s in all\n", strings.Join(files, ", "), humanBytes(total))
	for _, sk := range f.Skipped {
		fmt.Fprintf(&b, "  ⚠ left out: %s\n", untrustedText(sk))
	}
	if len(runnable) > 0 {
		fmt.Fprintf(&b, "  ⚠ scripts it can run: %s. The model runs one only when you say yes to that run, in a "+
			"sandbox without network (where Mochiii has one: Linux with bubblewrap), with this machine's python3, "+
			"node or bash and none of your own packages. Read them before you say yes.\n", strings.Join(runnable, ", "))
	}
	if len(scripts) > 0 {
		fmt.Fprintf(&b, "  ⚠ scripts that never run: %s. Mochiii runs only a skill's .py, .js, .mjs and .sh files "+
			"of at most 32 KB; a step that says to run one of these is left to the model's own tools, under your "+
			"approval settings.\n", strings.Join(scripts, ", "))
	}
	if mine {
		b.WriteString("\nRead it before you say yes: a skill of yours is used in every project, without a question.")
	} else {
		b.WriteString("\nRead it before you say yes: it joins this project's skills, used once you say yes to the project.")
	}
	return b.String()
}

// answerSkillAdd takes y or n to a fetched skill.
func (m chatModel) answerSkillAdd(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	add := m.instr.adding
	switch {
	case msg.String() == "esc":
	case !m.mayAnswer(msg, true):
		return m, nil
	case msg.String() == "y" || msg.String() == "Y":
		m.instr.adding = nil
		return m.sayLocally(m.installFetchedSkill(add))
	case msg.String() != "n" && msg.String() != "N":
		return m, nil
	}
	m.instr.adding = nil
	return m.sayLocally("Not added: " + untrustedText(add.fetched.Info.Name) + ".")
}

// installFetchedSkill writes a fetched skill where the user chose, never over
// one that is there.
func (m chatModel) installFetchedSkill(add *skillAdd) string {
	name := add.fetched.Info.Name
	if !skillNamePattern.MatchString(name) {
		return "⚠ not added: " + untrustedText(name) + " is not a skill name"
	}
	base, rel, shown, err := m.skillsBase(add.mine)
	if err != nil {
		return "⚠ not added: " + untrustedText(err.Error())
	}
	if dst, err := os.OpenRoot(base); err == nil {
		_, statErr := dst.Lstat(path.Join(rel, name))
		_ = dst.Close()
		if statErr == nil {
			return "⚠ not added: " + path.Join(shown, name) + " is already there; remove it first to replace it"
		}
	}
	for _, f := range add.fetched.Files {
		if !fs.ValidPath(f.Path) {
			return "⚠ not added: " + untrustedText(f.Path) + " is not a path inside the skill"
		}
	}
	for _, f := range add.fetched.Files {
		if err := writeNewInRoot(base, path.Join(rel, name, f.Path), f.Data); err != nil {
			return "⚠ " + untrustedText(path.Join(shown, name)) + " is only partly written: " + untrustedText(err.Error())
		}
	}
	said := fmt.Sprintf("Added %s (%d file(s)). The model is told of it from your next question; /skills shows it, "+
		"and /skills %s <request> runs it.", path.Join(shown, name), len(add.fetched.Files), name)
	if !add.mine {
		said += "\n" + shareProjectSkills(m.workspaceRoot)
	}
	return said
}
