package tui

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"mochiii/editapply"
)

// `mochiii jobs` (docs/SCHEDULER.md). daemon/jobscmd.go routes the one
// binary's `jobs` here.
//
//	mochiii jobs                    every job: project, schedule, next run, last run
//	mochiii jobs add <name> --schedule "weekdays 09:00" -p "..." [--allow ...]
//	mochiii jobs run <name>         run it now (the timer adds --timer)
//	mochiii jobs show <name> [--diff]   the last run's answer, or its proposed changes
//	mochiii jobs apply <name>       write the last run's changes, a typed y for each (jobsapply.go)
//	mochiii jobs remove <name>      take its timer away, then its files
//
// `add` and `remove` change what the system runs, and `apply` writes your
// files, so they need a person at a terminal and a typed y; nothing a model
// drives has one (docs/SCHEDULER.md).

// jobsEnv is what the commands use, passed in so tests use fakes.
type jobsEnv struct {
	in       io.Reader
	out, err io.Writer
	terminal bool // stdin is a person's terminal
	timer    jobTimer
	now      func() time.Time
	program  func() (string, error) // the mochiii the timer will run
	environ  func() []string
	runner   func(by string, errOut io.Writer) jobRunner
	applyEnv func(env []string) error
}

// JobsMain is `mochiii jobs`; it returns the exit code.
func JobsMain(args []string) int {
	return jobsMain(args, jobsEnv{
		in: os.Stdin, out: os.Stdout, err: os.Stderr, terminal: isatty.IsTerminal(os.Stdin.Fd()),
		timer: systemJobTimer(runCommand), now: time.Now, program: resolvedExecutable, environ: os.Environ,
		runner: newJobRunner, applyEnv: applyJobEnv,
	})
}

// resolvedExecutable is this program's path with its symlinks resolved: what
// a timer starts must not change when a link is pointed elsewhere.
func resolvedExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

const jobsUsage = `Usage:
  mochiii jobs                         list your scheduled jobs
  mochiii jobs add <name> --schedule "weekdays 09:00" -p "question" [flags]
  mochiii jobs run <name>              run a job now
  mochiii jobs show <name> [--diff]    its last answer, or the changes it proposed
  mochiii jobs apply <name>            write those changes, after a y for each
  mochiii jobs remove <name>           remove a job and its timer

Schedules: hourly, every 2h (3h, 4h, 6h, 8h, 12h), daily 09:00, weekdays 09:00, weekly mon 09:00.
A job reads and proposes; it never writes your files itself. See docs/SCHEDULER.md.
`

func jobsMain(args []string, env jobsEnv) int {
	if !jobsOnThisSystem && (len(args) == 0 || !slices.Contains([]string{"help", "-h", "--help"}, args[0])) {
		say(env.err, "mochiii jobs: %v\n", errJobsNotHere)
		return exitError
	}
	if len(args) == 0 {
		return jobsList(env)
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "list", "ls":
		return jobsList(env)
	case "add":
		return jobsAdd(rest, env)
	case "run":
		return jobsRun(rest, env)
	case "show":
		return jobsShow(rest, env)
	case "apply":
		return jobsApply(rest, env)
	case "remove", "rm":
		return jobsRemove(rest, env)
	case "help", "-h", "--help":
		say(env.out, "%s", jobsUsage)
		return exitDone
	default:
		say(env.err, "mochiii jobs: %q is not a jobs command\n\n%s", cmd, jobsUsage)
		return exitUsage
	}
}

// jobsAddFlags is `jobs add`'s flag set: headless's flags, less the ones a job
// cannot have, which are defined only to be refused by name.
type jobsAddFlags struct {
	fs                          *flag.FlagSet
	schedule, prompt, workspace string
	hf                          headlessFlags
	refused                     map[string]*string
	keepDaemon                  bool
}

func newJobsAddFlags(errOut io.Writer) *jobsAddFlags {
	f := &jobsAddFlags{fs: flag.NewFlagSet("mochiii jobs add", flag.ContinueOnError), refused: map[string]*string{}}
	fs := f.fs
	fs.SetOutput(errOut)
	fs.StringVar(&f.schedule, "schedule", "", `when it runs: hourly, every 2h, daily 09:00, weekdays 09:00, weekly mon 09:00`)
	fs.StringVar(&f.prompt, "p", "", "the question it asks each run")
	fs.StringVar(&f.prompt, "prompt", "", "the question it asks each run")
	fs.StringVar(&f.workspace, "workspace", ".", "the project it runs in")
	fs.StringVar(&f.hf.allow, "allow", "", "what it may do besides read and propose: run, web, mcp:<server> (never edit)")
	fs.StringVar(&f.hf.model, "model", "", "the model tier from models.json to ask")
	fs.StringVar(&f.hf.task, "task", "", "run it as a long task: fix, debug, refactor or hunt")
	fs.BoolVar(&f.hf.plan, "plan", false, "plan only, read-only")
	fs.StringVar(&f.hf.skill, "skill", "", "run this skill for the question")
	fs.BoolVar(&f.hf.trustProject, "trust-project", false, "use this project's MOCHIII.md and skills")
	fs.IntVar(&f.hf.maxCalls, "max-calls", 0, "stop a run after this many tool calls")
	fs.IntVar(&f.hf.maxTokens, "max-tokens", jobDefaultMaxTokens, "stop a run after this many tokens")
	fs.Float64Var(&f.hf.maxUSD, "max-usd", 0, "stop a run after this many dollars, where the provider reports cost")
	fs.DurationVar(&f.hf.timeout, "timeout", jobDefaultTimeout, "stop a run after this long, at most 2h")
	for _, name := range []string{"output", "save"} {
		f.refused[name] = fs.String(name, "", "not for a job")
	}
	fs.BoolVar(&f.keepDaemon, "keep-daemon", false, "not for a job")
	return f
}

// jobsAdd is `mochiii jobs add`.
func jobsAdd(args []string, env jobsEnv) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		say(env.err, "mochiii jobs add: the job's name comes first: mochiii jobs add <name> --schedule ... -p ...\n")
		return exitUsage
	}
	name := args[0]
	f := newJobsAddFlags(env.err)
	if err := f.fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	fail := func(code int, format string, a ...any) int {
		say(env.err, "mochiii jobs add: "+format+"\nNothing was added.\n", a...)
		return code
	}
	switch {
	case f.fs.NArg() > 0:
		return fail(exitUsage, "unexpected %q (quote the question: -p \"...\")", f.fs.Arg(0))
	case *f.refused["output"] != "":
		return fail(exitUsage, "--output is not for a job: every run's result is kept as json in its record")
	case *f.refused["save"] != "":
		return fail(exitUsage, "--save is not for a job: every run is kept in its record (mochiii jobs show)")
	case f.keepDaemon:
		return fail(exitUsage, "--keep-daemon is not for a job: a job stops the background service it started, "+
			"and leaves one that was running")
	case !env.terminal:
		return fail(exitError, "adding a job needs you at a terminal, to read what it will do and type y")
	}
	if err := env.timer.available(); err != nil {
		return fail(exitError, "%v", err)
	}
	root, err := editapply.ResolveRealWorkspaceRoot(f.workspace)
	if err != nil {
		return fail(exitUsage, "%v", err)
	}
	if why := jobRootRefused(root); why != "" {
		return fail(exitUsage, "%s", why)
	}
	program, err := env.program()
	if err != nil {
		return fail(exitError, "this program's own path: %v", err)
	}
	vars, err := jobEnv(env.environ())
	if err != nil {
		return fail(exitError, "%v", err)
	}
	j := job{Version: jobVersion, Name: name, Root: root, Schedule: f.schedule, Prompt: strings.TrimSpace(f.prompt),
		Allow: f.hf.allow, Model: f.hf.model, Task: f.hf.task, Plan: f.hf.plan, Skill: strings.TrimSpace(f.hf.skill),
		TrustProject: f.hf.trustProject, MaxCalls: f.hf.maxCalls, MaxTokens: f.hf.maxTokens, MaxUSD: f.hf.maxUSD,
		TimeoutSec: int64(f.hf.timeout / time.Second), Program: program, Env: vars, Created: env.now().UTC()}
	if strings.TrimSpace(f.schedule) == "" {
		return fail(exitUsage, "a job needs its schedule: --schedule \"weekdays 09:00\" (%s)", scheduleForms)
	}
	o, sched, err := j.check()
	if err != nil {
		return fail(exitUsage, "%v", err)
	}
	j.Schedule = sched.String()
	if dir, err := jobDir(name); err == nil {
		if _, err := os.Lstat(dir); err == nil {
			return fail(exitUsage, "a job named %s already exists (mochiii jobs remove %s first)", name, name)
		}
	}

	say(env.out, "%s", describeJob(j, o, sched, env.timer, env.now()))
	if !confirmed(env.in, env.out, "Add it? [y/N] ") {
		say(env.out, "Not added.\n")
		return exitDone
	}
	dir, err := saveJob(j)
	if err != nil {
		return fail(exitError, "%v", err)
	}
	if err := env.timer.install(j, sched, dir); err != nil {
		_ = os.RemoveAll(dir)
		return fail(exitError, "the timer could not be set: %v", err)
	}
	say(env.out, "Added. It runs next %s; mochiii jobs run %s runs it now.\n",
		sched.next(env.now()).Format("Mon 2 Jan 15:04"), name)
	return exitDone
}

// jobRootRefused says why a folder cannot be a job's project: the home folder,
// or one that holds it, would put everything the user has inside "the
// project"; Mochiii's state folder holds the jobs themselves.
func jobRootRefused(root string) string {
	sep := string(filepath.Separator)
	inside := func(path, dir string) bool {
		return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, sep)+sep)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if real, err := filepath.EvalSymlinks(home); err == nil {
			home = real
		}
		if inside(home, root) {
			return root + " is your home folder or holds it, and a job's project is everything it may read: run it in a project folder"
		}
	}
	if state, err := stateDir(); err == nil {
		if real, err := filepath.EvalSymlinks(state); err == nil {
			state = real
		}
		if inside(root, state) {
			return root + " is inside Mochiii's own state folder, which holds the jobs"
		}
	}
	return ""
}

// describeJob is what `add` shows before it asks.
func describeJob(j job, o headlessOptions, s schedule, timer jobTimer, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "A job for %s:\n", shortPath(j.Root))
	row := func(label, text string) { fmt.Fprintf(&b, "  %-13s  %s\n", label, text) }
	row(j.Name, fmt.Sprintf("%s (next: %s)", s.describe(), s.next(now).Format("Mon 2 Jan 15:04")))
	row("asks", fmt.Sprintf("%q", oneLineGoal(j.Prompt)))
	may := []string{"read and search the project", "propose changes"}
	switch {
	case o.task != "":
		may[0] = "work on it as a /" + o.task + " task: " + may[0]
	case o.plan:
		may = []string{"read and search the project, and plan"}
	}
	if o.allowRun {
		may = append(may, "run its build and tests in a private copy, sandboxed")
	}
	if o.allowWeb {
		may = append(may, "search and read the web")
	}
	for _, s := range o.allowMCP {
		may = append(may, "use "+s+"'s tools")
	}
	row("may", strings.Join(may, ", "))
	row("never", "change your files, run a shell, read outside the project")
	limits := fmt.Sprintf("%s tokens", groupThousands(j.MaxTokens))
	if j.MaxTokens <= 0 {
		limits = ""
	}
	if j.MaxUSD > 0 {
		limits = strings.TrimPrefix(limits+fmt.Sprintf(", $%.2f", j.MaxUSD), ", ")
	}
	row("each run", "stops at "+limits+" or "+waitText(j.timeout())+", and within today's limit")
	row("started by", timer.describe(j.Name)+", while you are logged in")
	b.WriteString("                 (a run missed while the computer was asleep happens once when it wakes)\n")
	return b.String()
}

// groupThousands is 500000 as 500,000.
func groupThousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// confirmed asks question and reports whether the answer is y or yes.
func confirmed(in io.Reader, out io.Writer, question string) bool {
	say(out, "%s", question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		say(out, "\n")
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// jobsList is `mochiii jobs`.
func jobsList(env jobsEnv) int {
	jobs, bad, err := listJobs()
	if err != nil {
		say(env.err, "mochiii jobs: %v\n", err)
		return exitError
	}
	if len(jobs) == 0 && len(bad) == 0 {
		say(env.out, "No jobs yet. mochiii jobs add <name> --schedule \"weekdays 09:00\" -p \"...\" adds one (mochiii jobs help).\n")
		return exitDone
	}
	now := env.now()
	for _, j := range jobs {
		s, _ := parseSchedule(j.Schedule)
		say(env.out, "%s  %s\n", j.Name, shortPath(j.Root))
		say(env.out, "    %s · next %s\n", s.describe(), s.next(now).Format("Mon 2 Jan 15:04"))
		if r, ok, err := latestRun(j.Name); err != nil {
			say(env.out, "    last run: %v\n", err)
		} else if ok {
			say(env.out, "    last run %s: %s\n", runWhen(r, now), runSummary(r))
		} else {
			say(env.out, "    no run yet\n")
		}
		if !isRegularFile(j.Program) {
			say(env.out, "    ⚠ the program this job starts is gone (%s): remove the job and add it again\n", j.Program)
		}
		if ok, err := env.timer.installed(j.Name); err == nil && !ok {
			say(env.out, "    ⚠ its timer is not set: remove the job and add it again\n")
		}
	}
	for name, err := range bad {
		say(env.out, "%s\n    ⚠ %v\n", name, err)
	}
	return exitDone
}

// jobsRun is `mochiii jobs run <name> [--timer]`.
func jobsRun(args []string, env jobsEnv) int {
	name, timer, err := nameAndFlag(args, "--timer")
	if err != nil {
		say(env.err, "mochiii jobs run: %v\n", err)
		return exitUsage
	}
	j, err := loadJob(name)
	if err != nil {
		say(env.err, "mochiii jobs run: %v\n", err)
		return exitError
	}
	// The run sees the job's recorded environment and nothing else, whether
	// the timer started it or you did: a run from your shell is the run the
	// timer would make.
	if err := env.applyEnv(j.Env); err != nil {
		say(env.err, "mochiii jobs run: %v\n", err)
		return exitError
	}
	by := jobByYou
	if timer {
		by = jobByTimer
	} else {
		say(env.err, "Running %s now in %s (it stops at %s)…\n", name, shortPath(j.Root), j.timeout())
	}
	code, rec := env.runner(by, env.err).run(name)
	if rec.Stamp == "" {
		return code
	}
	if timer {
		say(env.err, "mochiii job %s: %s\n", name, runSummary(rec))
		return code
	}
	say(env.out, "%s\n", jobShowText(name, false, env.now()))
	return code
}

// jobsShow is `mochiii jobs show <name> [--diff]`.
func jobsShow(args []string, env jobsEnv) int {
	name, diff, err := nameAndFlag(args, "--diff")
	if err != nil {
		say(env.err, "mochiii jobs show: %v\n", err)
		return exitUsage
	}
	if _, err := loadJob(name); err != nil {
		say(env.err, "mochiii jobs show: %v\n", err)
		return exitError
	}
	say(env.out, "%s\n", jobShowText(name, diff, env.now()))
	return exitDone
}

// jobsRemove is `mochiii jobs remove <name>`: the timer first, so nothing
// starts a job whose files are going, then the folder.
func jobsRemove(args []string, env jobsEnv) int {
	name, _, err := nameAndFlag(args, "")
	if err != nil {
		say(env.err, "mochiii jobs remove: %v\n", err)
		return exitUsage
	}
	dir, err := jobDir(name)
	if err != nil {
		say(env.err, "mochiii jobs remove: %v\n", err)
		return exitUsage
	}
	if err := checkPrivate(dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			say(env.err, "mochiii jobs remove: there is no job named %s\n", name)
			return exitError
		}
		say(env.err, "mochiii jobs remove: %v\n", err)
		return exitError
	}
	if !env.terminal {
		say(env.err, "mochiii jobs remove: removing a job needs you at a terminal, to type y. Nothing was removed.\n")
		return exitError
	}
	what := name
	if j, err := loadJob(name); err == nil {
		s, _ := parseSchedule(j.Schedule)
		what = fmt.Sprintf("%s (%s, in %s)", name, s.describe(), shortPath(j.Root))
	}
	stamps, _ := runStamps(name)
	if !confirmed(env.in, env.out, fmt.Sprintf("Remove the job %s and its %d run record%s? [y/N] ", what, len(stamps), plural(len(stamps)))) {
		say(env.out, "Not removed.\n")
		return exitDone
	}
	if err := env.timer.remove(name); err != nil {
		say(env.err, "mochiii jobs remove: its timer was not removed, so its files are kept: %v\n", err)
		return exitError
	}
	if err := os.RemoveAll(dir); err != nil {
		say(env.err, "mochiii jobs remove: the timer is gone, the files are not: %v\n", err)
		return exitError
	}
	say(env.out, "Removed %s.\n", name)
	return exitDone
}

// nameAndFlag reads "<name> [flag]".
func nameAndFlag(args []string, flagName string) (name string, set bool, err error) {
	for _, a := range args {
		switch {
		case flagName != "" && a == flagName:
			set = true
		case strings.HasPrefix(a, "-"):
			return "", false, fmt.Errorf("%q is not a flag here", a)
		case name != "":
			return "", false, fmt.Errorf("one job at a time, not %q and %q", name, a)
		default:
			name = a
		}
	}
	if name == "" {
		return "", false, errors.New("which job? (mochiii jobs lists them)")
	}
	if !jobNamePattern.MatchString(name) {
		return "", false, fmt.Errorf("%q is not a job name", name)
	}
	return name, set, nil
}
