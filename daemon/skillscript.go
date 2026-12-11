package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// RUNNABLE SKILLS (2026-12-08; owner, docs/SKILLS.md): a skill's own scripts,
// run by run_skill_script in the sandbox, without network, each call the user's
// to approve. A skill that carries a script does a job's deterministic part in
// one call -- a checksum, a converter, the team's checker -- that the model
// would otherwise take many steps over, or could not do at all.
//
// THE DAEMON CHOOSES THE PROGRAM, from the script's ending: never its first
// line (#!) and never its mode bits, so a script cannot pick what runs it.

// builtinRunSkillScriptName is the tool.
const builtinRunSkillScriptName = "run_skill_script"

// isRunSkillScript reports whether tool is this daemon's run_skill_script.
func isRunSkillScript(tool mcp.Tool) bool {
	return tool.Lane == protocol.LaneFirstParty && tool.Name == builtinRunSkillScriptName
}

// skillScriptInterpreters is which program runs a skill's script, by its ending.
// Its own axis, not editapply's language table: this routes a skill's script to
// the program that runs it, not a file to a language server or a syntax check
// (langtable_scan_test.go). Arguments before the script:
//
//	python3 -B -E -s: no bytecode written beside the script, no PYTHON*
//	                  variables read, and no user site-packages (the sandbox's
//	                  HOME is the call's own, so the user's would not be found).
//	                  Not -I: that drops the script's folder from sys.path, and
//	                  a skill's scripts import their neighbours.
var skillScriptInterpreters = map[string][]string{
	".py":  {"python3", "-B", "-E", "-s"},
	".js":  {"node"},
	".mjs": {"node"},
	".sh":  {"bash"},
}

// SKILLS THAT CARRY PYTHON OR NODE SCRIPTS ALSO GET THEIR INTERPRETER IN
// sandbox_exec (2026-12-11). run_skill_script runs a skill's own scripts, but a
// skill's steps often say to write a few lines of Python of its own -- the
// public pdf skill does it throughout -- and sandbox_exec refused python3 in a
// project without a Python manifest (2026-12-06, real model: the pdf skill was
// opened and followed up to that step, then stopped). So the interpreter a skill
// in use has a script for joins the extras, as a project's manifests do
// (projecttoolchain.go), under the same condition: only where the host confines
// the command (execProgramsWith), and every call still asked.
//
// NOT bash, though a skill's .sh runs with it: sandbox_exec is deliberately not
// a shell (execdir.go), and `bash -c` would make it one.
//
// Which skills: the user's own, and the project's on the project's answer --
// the set a chat turn takes (skillsFor(useAnswer)). A project's own scripts add
// no more than its manifests already do: a requirements.txt adds python3
// without any answer at all.
func (s *Server) skillExecPrograms() []string {
	set := map[string]bool{}
	for _, sk := range s.skillsFor(useAnswer) {
		for _, f := range sk.Scripts {
			if prog := skillScriptProgram(f); prog != nil && prog[0] != "bash" {
				set[prog[0]] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// skillScriptNamePattern is a script name that can be shown and run: no space,
// no line break, nothing that could forge a line of the index or a prompt.
var skillScriptNamePattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)

// skillScriptProgram is the program and its arguments that run the script at
// rel (a path inside its skill's folder), or nil when it is not a runnable
// script.
func skillScriptProgram(rel string) []string {
	if !skillScriptNamePattern.MatchString(rel) || path.Clean(rel) != rel || strings.HasPrefix(rel, "../") ||
		strings.HasPrefix(rel, "/") || strings.Contains("/"+rel+"/", "/../") {
		return nil
	}
	return skillScriptInterpreters[strings.ToLower(path.Ext(rel))]
}

// runnableSkillScripts is which of a skill's other files run_skill_script can
// run: a runnable ending, a showable name, and whole within the bound -- a
// script cut at maxSkillBytes would be a different program, so it is never run.
func runnableSkillScripts(files []string, sizeOf func(string) int64) []string {
	var out []string
	for _, f := range files {
		if skillScriptProgram(f) != nil && sizeOf(f) <= maxSkillBytes {
			out = append(out, f)
		}
	}
	return out
}

const (
	maxSkillScriptArgs     = 32
	maxSkillScriptArgRunes = 1024
	// skillRunMaxAge is how old a call's folder a crash left behind may get
	// before the startup sweep removes it.
	skillRunMaxAge = time.Hour
)

// skillRunRoot is where each call's private folder is made: under the user's
// cache, never inside a sandbox's HOME or the project. A variable, so a test
// uses a scratch one.
var skillRunRoot = func() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "mochiii", "skill-run"), nil
}

// skillScriptArgs is run_skill_script's arguments.
type skillScriptArgs struct {
	Skill          string   `json:"skill"`
	Script         string   `json:"script"`
	Args           []string `json:"args"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// skillScriptConfig is the sandbox a skill's script runs in: sandbox_exec's
// limits, WITHOUT NETWORK (owner, 2026-12-08: a script the user installed must
// not be able to send the project anywhere), and so never landlock, which
// cannot cut it. The call adds its own HOME and the read-only copy.
func (s *Server) skillScriptConfig() mcp.SandboxConfig {
	cfg := s.sandboxExecConfig()
	cfg.AllowNetwork, cfg.LandlockFallback, cfg.HomeDir = false, false, ""
	return cfg
}

// skillScriptConfined is whether this host can run a skill's script at all.
func (s *Server) skillScriptConfined() bool { return mcp.Confines(s.skillScriptConfig()) }

// skillScriptsCannotRun is why this host cannot run a skill's script, or "".
func (s *Server) skillScriptsCannotRun() string {
	if s.skillScriptConfined() {
		return ""
	}
	if runtime.GOOS != "linux" {
		return "a skill's script runs only in a sandbox, and Mochiii has none on " + runtime.GOOS
	}
	return "a skill's script runs only in a sandbox without network, which needs bubblewrap (bwrap); install it"
}

// skillScriptDescription is what the approving person reads: built, like
// sandbox_exec's, from the sandbox the handler will use.
func (s *Server) skillScriptDescription(timeout time.Duration) string {
	cfg := s.skillScriptConfig()
	limits := fmt.Sprintf("Capped at %d MiB of memory and %d processes.", cfg.MemoryLimitMB, cfg.PidsLimit)
	if !mcp.LimitsApply(cfg) {
		limits = "NO memory or process limit on this host."
	}
	return "Run a script that one of the skills under SKILLS ships: the skill's name, the script's path as " +
		"read_skill lists it, and its arguments. Use it where a skill says to run its script. Mochiii picks the " +
		"program from the script's ending (.py: python3, .js and .mjs: node, .sh: bash), never from the script. " +
		"It runs WITHOUT NETWORK, in this turn's private copy of the project, starting at the project's root, " +
		"with a " + humanDuration(timeout) + " timeout unless timeout_seconds asks for longer (at most " +
		humanDuration(max(maxExecTimeout, timeout)) + "). Files it changes, and new text files it makes, are " +
		"offered to the user for review, named as the script's. " + sandboxConfinementSentence(cfg) + " " + limits +
		" Its skill's folder is read-only to it, its HOME is its own and empty, and this daemon's API " +
		"credentials are never passed to it."
}

// skillScriptCall is one call, checked: what Place and the handler both refuse.
type skillScriptCall struct {
	args    skillScriptArgs
	program []string // the interpreter and its flags
}

// checkSkillScriptCall reads a call's arguments and says why it must not run
// ("" when it may), before anyone is asked.
func (s *Server) checkSkillScriptCall(raw json.RawMessage) (skillScriptCall, string) {
	var c skillScriptCall
	if err := json.Unmarshal(raw, &c.args); err != nil {
		return c, fmt.Sprintf("the arguments were not a valid JSON object: %v", err)
	}
	c.args.Skill, c.args.Script = strings.TrimSpace(c.args.Skill), path.Clean(filepath.ToSlash(strings.TrimSpace(c.args.Script)))
	if why := s.skillScriptsCannotRun(); why != "" {
		return c, why
	}
	if !skillNamePattern.MatchString(c.args.Skill) {
		return c, "skill must be the name of one of the skills under SKILLS"
	}
	if c.program = skillScriptProgram(c.args.Script); c.program == nil {
		return c, fmt.Sprintf("%q is not a script run_skill_script runs: one of a skill's own .py, .js, .mjs or "+
			".sh files, by its path inside the skill, as read_skill lists it", c.args.Script)
	}
	if _, err := exec.LookPath(c.program[0]); err != nil {
		return c, fmt.Sprintf("%s is not installed here, so %s cannot run", c.program[0], c.args.Script)
	}
	if len(c.args.Args) > maxSkillScriptArgs {
		return c, fmt.Sprintf("at most %d arguments", maxSkillScriptArgs)
	}
	for _, a := range c.args.Args {
		if utf8.RuneCountInString(a) > maxSkillScriptArgRunes || strings.ContainsRune(a, 0) || !utf8.ValidString(a) {
			return c, fmt.Sprintf("each argument is text of at most %d characters", maxSkillScriptArgRunes)
		}
	}
	return c, ""
}

// builtinRunSkillScript runs one skill's script: copied out of the skill
// folder into a private, read-only place for this call, run by the program
// its ending names, in the turn's working copy, with its own empty HOME, no
// network and no credentials. What it changes is offered for review.
func (s *Server) builtinRunSkillScript(ctx context.Context, raw json.RawMessage, proposals *proposalSink) (mcp.Result, error) {
	c, why := s.checkSkillScriptCall(raw)
	if why != "" {
		return toolError("%s", why)
	}
	var sk *skill
	skills := s.skillsFor(instructionsUseOf(connFlagsOf(ctx)))
	for i := range skills {
		if skills[i].Name == c.args.Skill {
			sk = &skills[i]
		}
	}
	if sk == nil {
		return toolError("there is no skill %q in use here", c.args.Skill)
	}
	if !slices.Contains(sk.Scripts, c.args.Script) {
		return toolError("the skill %q has no script %q it can run; its scripts are: %s", sk.Name, c.args.Script,
			strings.Join(sk.Scripts, ", "))
	}
	st, _ := proposals.workingCopy()
	if st == nil {
		return toolError("a skill's script runs only in this turn's private copy of the project, and this turn has none")
	}

	runRoot, err := skillRunRoot()
	if err == nil {
		err = os.MkdirAll(runRoot, 0o700)
	}
	if err != nil {
		return toolError("preparing a private folder for the script: %v", err)
	}
	run, err := os.MkdirTemp(runRoot, "run-")
	if err != nil {
		return toolError("preparing a private folder for the script: %v", err)
	}
	defer func() { _ = os.RemoveAll(run) }()
	copyDir, home := filepath.Join(run, "skill"), filepath.Join(run, "home")
	sum, err := copySkillForRun(sk, copyDir, c.args.Script)
	if err == nil {
		err = os.Mkdir(home, 0o700)
	}
	if err != nil {
		return toolError("%v", err)
	}

	cfg := s.skillScriptConfig()
	cfg.WorkspaceRoot, cfg.StartDir, cfg.HomeDir, cfg.ReadOnlyPaths = st.root, "", home, []string{copyDir}
	argv := append(append([]string(nil), c.program[1:]...), filepath.Join(copyDir, filepath.FromSlash(c.args.Script)))
	for _, a := range c.args.Args {
		argv = append(argv, st.toCopy(a, s.workspace))
	}
	label := sk.Name + "/" + c.args.Script
	timeout := withinDeadline(ctx, execTimeoutArg(c.args.TimeoutSeconds, execTimeoutFor(proposals)))

	before := st.fileStates()
	res, out, err := s.runConfined(ctx, confinedRun{bin: c.program[0], args: argv, runDir: st.root, timeout: timeout,
		cfg: cfg, confinedOnly: true})
	offered, notOffered := st.noteScriptOutputs(before, label)
	s.logger.Printf("skill script: %s (%s), files sha256 %s, exit %d, %d new file(s) offered", label, c.program[0], sum,
		out.exit, len(offered))

	res.Content = strings.ReplaceAll(st.toReal(res.Content), copyDir+string(filepath.Separator), sk.Name+"/")
	var tail strings.Builder
	fmt.Fprintf(&tail, "\n\n[Mochiii: ran %s with %s, in a sandbox without network; the skill's files hash to %s.",
		label, c.program[0], sum[:12])
	if len(offered) > 0 {
		fmt.Fprintf(&tail, " New files it made, offered for review: %s.", strings.Join(offered, ", "))
	}
	if len(notOffered) > 0 {
		fmt.Fprintf(&tail, " New files it made that are NOT offered: %s.", strings.Join(notOffered, ", "))
	}
	tail.WriteString("]")
	res.Content += tail.String()
	return res, err
}

// copySkillForRun copies a skill's folder into dir for one call -- plain files
// only, read inside the skill's own root -- and returns the hash of what it
// copied. The script itself must be whole: one cut at the size bound would be a
// different program, so it is refused, never run. Another file over the bound is
// left out.
func copySkillForRun(sk *skill, dir, script string) (string, error) {
	src, err := openSkillsRoot(sk.base, sk.rel)
	if err != nil || src == nil {
		return "", fmt.Errorf("the skill %q cannot be read now", sk.Name)
	}
	defer func() { _ = src.Close() }()
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("preparing a private folder for the script: %v", err)
	}
	dst, err := os.OpenRoot(dir)
	if err != nil {
		return "", fmt.Errorf("preparing a private folder for the script: %v", err)
	}
	defer func() { _ = dst.Close() }()
	h := sha256.New()
	files := append([]string{skillFileName}, skillFiles(src, sk.Name)...)
	sort.Strings(files)
	copied := false
	for _, f := range files {
		data, whole, err := readWholeSkillFile(src, path.Join(sk.Name, f))
		switch {
		case f == script && (err != nil || !whole):
			return "", fmt.Errorf("%s is not a plain file of at most %d KB, so it is not run", script, maxSkillBytes>>10)
		case err != nil || !whole:
			continue
		}
		if d := path.Dir(f); d != "." {
			if err := dst.MkdirAll(d, 0o700); err != nil {
				return "", fmt.Errorf("copying %s: %v", f, err)
			}
		}
		if err := dst.WriteFile(f, data, 0o600); err != nil {
			return "", fmt.Errorf("copying %s: %v", f, err)
		}
		h.Write([]byte(fmt.Sprintf("%s\x00%d\x00", f, len(data))))
		h.Write(data)
		copied = copied || f == script
	}
	if !copied {
		return "", fmt.Errorf("the skill %q has no script %q now", sk.Name, script)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readWholeSkillFile reads one plain file inside root and says whether it was
// read whole (no larger than maxSkillBytes).
func readWholeSkillFile(root *os.Root, name string) (data []byte, whole bool, err error) {
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a plain file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a plain file", name)
	}
	data, err = io.ReadAll(io.LimitReader(f, maxSkillBytes+1))
	return data, err == nil && len(data) <= maxSkillBytes, err
}

// sweepSkillRuns removes call folders older than skillRunMaxAge: what a daemon
// killed mid-call left behind. Housekeeping from startup; it never fails.
func sweepSkillRuns(now time.Time) {
	root, err := skillRunRoot()
	if err != nil {
		return
	}
	dir, err := os.Open(root)
	if err != nil {
		return
	}
	entries, _ := dir.ReadDir(maxSkillEntriesWalked)
	_ = dir.Close()
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "run-") || !e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > skillRunMaxAge {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
