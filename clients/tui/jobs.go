package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"mochiii/protocol"
)

// SCHEDULED JOBS (2026-12-10; docs/SCHEDULER.md, roadmap P2 "Scheduler").
//
// A job is a headless run (headless.go) that the operating system's own timer
// starts: a systemd user timer on Linux, a launchd agent on macOS, a Task
// Scheduler task on Windows (jobtimer_*.go). `mochiii jobs add` makes one
// (jobscli.go), the timer runs `mochiii jobs run <name> --timer` (jobsrun.go),
// and each run leaves a record the launch line and /jobs read (jobsview.go).
//
// ONLY A PERSON AT A TERMINAL CREATES A JOB. No tool, MCP surface or daemon
// request reaches this code; `add` needs a terminal and a typed y; jobs live
// in the state folder, which the agent never reads (daemon/outsideread.go);
// and the programs that install timers are refused to sandbox_exec by name
// (daemon/mcpconfig.go). docs/SCHEDULER.md has the threat model.
//
// A JOB PROPOSES AND NEVER WRITES: --allow edit is refused for one (nobody
// reviews a change made at 3 a.m., in a checkout that may hold work in
// progress). Its proposed changes are kept as diffs in the run's record.
//
// THE STORE, under the state folder (stateDir, daemonstart.go):
//
//	jobs/<name>/job.json             the job (0600, written atomically)
//	jobs/<name>/runs/<stamp>.json    one record per run, the newest 50 kept
//	jobs/<name>/seen                 the newest run the chat's launch has shown
//	jobs/<name>/lock                 held by the job's run (jobsrun.go)
//	jobs/<name>/mochiii-job-<name>.{service,timer}   the systemd units (Linux)
//	jobs/.projects/<tag>.lock        one job at a time per project
//
// Everything is read bounded, and refused when it is a symlink, someone
// else's, or writable by others: a job file names a program the timer runs.

// jobVersion is job.json's version.
const jobVersion = 1

// jobNamePattern is what a job's name may be: it becomes a folder, a unit
// name and a launchd label, so it is checked before any path is built.
var jobNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// projectLocks is the folder of the project locks, in the jobs folder. A job's
// name cannot start with a dot, so no job can be given this folder, and the
// list of jobs never reads it as one.
const projectLocks = ".projects"

// The limits every run is held to (docs/SCHEDULER.md): a job runs unattended,
// so it always has a token cap and a time limit, and the time limit has a
// ceiling.
const (
	jobDefaultMaxTokens = 500_000
	jobDefaultTimeout   = 30 * time.Minute
	jobMaxTimeout       = 2 * time.Hour
	jobPromptMaxBytes   = 16 << 10
	jobRunsKept         = 50
	jobFileMaxBytes     = 1 << 20
	jobRunMaxBytes      = 8 << 20
)

// job is one scheduled job, as job.json keeps it.
type job struct {
	Version  int    `json:"version"`
	Name     string `json:"name"`
	Root     string `json:"root"`     // the project, symlink-resolved
	Schedule string `json:"schedule"` // as parseSchedule reads it
	Prompt   string `json:"prompt"`
	// The headless flags the job runs with, checked by parseHeadlessFlags when
	// it is added and again at every run.
	Allow        string  `json:"allow,omitempty"`
	Model        string  `json:"model,omitempty"`
	Task         string  `json:"task,omitempty"`
	Plan         bool    `json:"plan,omitempty"`
	Skill        string  `json:"skill,omitempty"`
	TrustProject bool    `json:"trust_project,omitempty"`
	MaxCalls     int     `json:"max_calls,omitempty"`
	MaxTokens    int     `json:"max_tokens,omitempty"`
	MaxUSD       float64 `json:"max_usd,omitempty"`
	TimeoutSec   int64   `json:"timeout_sec"`
	// Program is the mochiii the timer starts, symlink-resolved when the job
	// was added; Env is the whole environment it runs with (jobEnv).
	Program string    `json:"program"`
	Env     []string  `json:"env"`
	Created time.Time `json:"created"`
}

// flags are the job's headless flags; output is always json, which the run
// keeps in its record.
func (j job) flags() headlessFlags {
	return headlessFlags{allow: j.Allow, output: "json", model: j.Model, task: j.Task, plan: j.Plan, skill: j.Skill,
		trustProject: j.TrustProject, maxCalls: j.MaxCalls, maxTokens: j.MaxTokens, maxUSD: j.MaxUSD,
		timeout: j.timeout()}
}

func (j job) timeout() time.Duration { return time.Duration(j.TimeoutSec) * time.Second }

// check is everything a job must be before it is written or run: a job file
// is read again at every run, and a run holds it to the same rules.
func (j job) check() (headlessOptions, schedule, error) {
	if j.Version != jobVersion {
		return headlessOptions{}, schedule{}, fmt.Errorf("job file version %d is not %d", j.Version, jobVersion)
	}
	if !jobNamePattern.MatchString(j.Name) {
		return headlessOptions{}, schedule{}, fmt.Errorf("%q is not a job name: lowercase letters, digits and -, up to 40, starting with a letter or digit", j.Name)
	}
	sched, err := parseSchedule(j.Schedule)
	if err != nil {
		return headlessOptions{}, schedule{}, err
	}
	o, err := parseHeadlessFlags(j.flags())
	switch {
	case err != nil:
		return headlessOptions{}, schedule{}, err
	case o.allowEdit:
		return headlessOptions{}, schedule{}, errors.New("a job never writes your files: --allow edit is refused (its proposed changes are kept with each run)")
	case strings.TrimSpace(j.Prompt) == "":
		return headlessOptions{}, schedule{}, errors.New("a job needs its question: -p \"...\"")
	case len(j.Prompt) > jobPromptMaxBytes:
		return headlessOptions{}, schedule{}, fmt.Errorf("the question is %d bytes; a job's is at most %d", len(j.Prompt), jobPromptMaxBytes)
	case j.TimeoutSec <= 0 || j.timeout() > jobMaxTimeout:
		return headlessOptions{}, schedule{}, fmt.Errorf("a job's --timeout is between 1s and %s", jobMaxTimeout)
	case j.MaxTokens <= 0 && j.MaxUSD <= 0:
		return headlessOptions{}, schedule{}, errors.New("a job needs a spending cap: --max-tokens or --max-usd")
	case !filepath.IsAbs(j.Root) || !filepath.IsAbs(j.Program):
		return headlessOptions{}, schedule{}, errors.New("the job's project and program must be absolute paths")
	case strings.IndexFunc(j.Root+j.Program, unicode.IsControl) >= 0:
		// Both are printed to the terminal, and written into the timer's file.
		return headlessOptions{}, schedule{}, errors.New("the job's project or program has a control character in its path")
	}
	if err := checkJobEnv(j.Env); err != nil {
		return headlessOptions{}, schedule{}, err
	}
	return o, sched, nil
}

// jobEnvKeys are the variables a job runs with, recorded when it is added:
// where home and the state and config folders are, what to run programs from,
// the language and time zone, and how this machine reaches the network. Never
// MOCHIII_* and never a key: a job finds its key where `mochiii connect`
// stored it.
var jobEnvKeys = []string{"HOME", "PATH", "LANG", "LANGUAGE", "TZ", "TMPDIR",
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR",
	"http_proxy", "https_proxy", "no_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY"}

// jobEnvKey reports whether a variable is one a job keeps here (jobenv.go).
func jobEnvKey(k string) bool { return jobEnvKeyOn(runtime.GOOS, k) }

// jobEnv is the part of environ a job keeps, sorted. A value with a control
// character in it is refused rather than dropped: the job would run with a
// different environment from the one shown. jobEnvOn is the same on goos.
func jobEnv(environ []string) ([]string, error) { return jobEnvOn(runtime.GOOS, environ) }

func jobEnvOn(goos string, environ []string) ([]string, error) {
	var out []string
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !jobEnvKeyOn(goos, k) {
			continue
		}
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("%s has a control character in it, which a job cannot carry", k)
		}
		out = append(out, kv)
	}
	slices.Sort(out)
	return out, nil
}

// checkJobEnv holds a job file's environment to what jobEnv keeps.
func checkJobEnv(env []string) error {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !jobEnvKey(k) {
			return fmt.Errorf("the job's environment holds %q, which a job never carries", k)
		}
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return fmt.Errorf("the job's %s has a control character in it", k)
		}
	}
	return nil
}

// --- the store ----------------------------------------------------------------

// jobsDir is the folder that holds every job, made if missing (0700) and
// refused when it is not this user's own private folder.
func jobsDir() (string, error) {
	base, err := stateDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "jobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := checkPrivate(dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

// jobDir is a job's folder. The name is checked first: it is part of a path.
func jobDir(name string) (string, error) {
	if !jobNamePattern.MatchString(name) {
		return "", fmt.Errorf("%q is not a job name: lowercase letters, digits and -, up to 40, starting with a letter or digit", name)
	}
	dir, err := jobsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// fileIsMine is ownedByMe (jobslock_*.go); a test swaps it, since only root
// can make a file another user's.
var fileIsMine = ownedByMe

// checkPrivate refuses a path that is a symlink, is not this user's, or that
// others may write; dir says which kind it must be.
func checkPrivate(path string, dir bool) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symlink, which Mochiii does not follow here", path)
	case dir && !fi.IsDir():
		return fmt.Errorf("%s is not a folder", path)
	case !dir && !fi.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", path)
	case !fileIsMine(path, fi):
		return fmt.Errorf("%s belongs to another user", path)
	case writableByOthers(path, fi) != "":
		return fmt.Errorf("%s may be written by others (%s)", path, writableByOthers(path, fi))
	}
	return nil
}

// readPrivate reads a file that checkPrivate accepts, up to limit bytes.
func readPrivate(path string, limit int64) ([]byte, error) {
	if err := checkPrivate(path, false); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return data, nil
}

// writePrivate writes data to path atomically: a 0600 file beside it, then a
// rename over it.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // gone after the rename; the cleanup otherwise
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// saveJob writes a new job's folder and file. It refuses a name in use.
func saveJob(j job) (string, error) {
	if _, _, err := j.check(); err != nil {
		return "", err
	}
	dir, err := jobDir(j.Name)
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("a job named %s already exists (mochiii jobs remove %s first)", j.Name, j.Name)
		}
		return "", err
	}
	if err := os.Mkdir(filepath.Join(dir, "runs"), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return "", err
	}
	return dir, writePrivate(filepath.Join(dir, "job.json"), append(data, '\n'))
}

// loadJob reads and checks a job.
func loadJob(name string) (job, error) {
	dir, err := jobDir(name)
	if err != nil {
		return job{}, err
	}
	if err := checkPrivate(dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return job{}, fmt.Errorf("there is no job named %s (mochiii jobs lists them)", name)
		}
		return job{}, err
	}
	data, err := readPrivate(filepath.Join(dir, "job.json"), jobFileMaxBytes)
	if err != nil {
		return job{}, err
	}
	var j job
	if err := json.Unmarshal(data, &j); err != nil {
		return job{}, fmt.Errorf("the job file for %s does not read: %v", name, err)
	}
	if j.Name != name {
		return job{}, fmt.Errorf("the job file in %s names %q", dir, j.Name)
	}
	if _, _, err := j.check(); err != nil {
		return job{}, fmt.Errorf("the job file for %s: %v", name, err)
	}
	return j, nil
}

// listJobs reads every job. A folder that does not read as a job is reported
// in bad by name, and the others are still listed. With no jobs folder there
// are no jobs, and none is made: the chat's launch asks this every time.
func listJobs() (jobs []job, bad map[string]error, err error) {
	base, err := stateDir()
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(base, "jobs")
	if err := checkPrivate(dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	bad = map[string]error{}
	for _, e := range entries {
		if !e.IsDir() || !jobNamePattern.MatchString(e.Name()) {
			continue // the project locks, and anything else that is not a job's folder
		}
		j, err := loadJob(e.Name())
		if err != nil {
			bad[e.Name()] = err
			continue
		}
		jobs = append(jobs, j)
	}
	return jobs, bad, nil
}

// --- run records ------------------------------------------------------------

// The states a run record holds. A record still "running" whose job lock is
// free belongs to a run that was killed: it reads as interrupted (readRun).
const (
	runRunning     = "running"
	runDone        = "done"        // the turn finished
	runIncomplete  = "incomplete"  // a limit stopped it, or it was interrupted
	runFailed      = "failed"      // an error after the question was sent
	runStopped     = "stopped"     // stopped before the model was asked: nothing spent
	runSkipped     = "skipped"     // the run before it was still going
	runInterrupted = "interrupted" // read only: killed while running
)

// jobRunSchema is a run record's version.
const jobRunSchema = 1

// jobRun is one run's record: what `--output json` printed (Result), when the
// run happened, what started it, and why it ended.
type jobRun struct {
	Schema  int             `json:"schema"`
	Job     string          `json:"job"`
	Stamp   string          `json:"stamp"`
	By      string          `json:"by"` // "timer" or "you"
	Started time.Time       `json:"started"`
	Ended   *time.Time      `json:"ended,omitempty"`
	State   string          `json:"state"`
	Why     string          `json:"why,omitempty"`
	PID     int             `json:"pid,omitempty"`
	Exit    int             `json:"exit"`
	Result  *headlessResult `json:"result,omitempty"`
	// Proposals are the run's proposed changes exactly as the daemon sent
	// them, which Result's printed diffs are not; Applied is set once
	// `mochiii jobs apply` has gone through them (jobsapply.go).
	Proposals []protocol.EditBlockWire `json:"proposals,omitempty"`
	Applied   *jobApplied              `json:"applied,omitempty"`
}

// runStamp names a run's record: UTC to the nanosecond, so the names sort in
// the order the runs started.
func runStamp(t time.Time) string { return t.UTC().Format("20060102T150405.000000000Z") }

var runStampPattern = regexp.MustCompile(`^\d{8}T\d{6}\.\d{9}Z$`)

// writeRun writes a run's record over its earlier state.
func writeRun(name string, r jobRun) error {
	dir, err := jobDir(name)
	if err != nil {
		return err
	}
	if !runStampPattern.MatchString(r.Stamp) {
		return fmt.Errorf("%q is not a run's stamp", r.Stamp)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, "runs", r.Stamp+".json"), append(data, '\n'))
}

// runStamps are a job's run records' stamps, oldest first.
func runStamps(name string) ([]string, error) {
	dir, err := jobDir(name)
	if err != nil {
		return nil, err
	}
	runs := filepath.Join(dir, "runs")
	if err := checkPrivate(runs, true); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil, err
	}
	var stamps []string
	for _, e := range entries {
		if stamp, ok := strings.CutSuffix(e.Name(), ".json"); ok && runStampPattern.MatchString(stamp) {
			stamps = append(stamps, stamp)
		}
	}
	slices.Sort(stamps)
	return stamps, nil
}

// pruneRuns removes all but the newest jobRunsKept records.
func pruneRuns(name string) error {
	stamps, err := runStamps(name)
	if err != nil || len(stamps) <= jobRunsKept {
		return err
	}
	dir, _ := jobDir(name) // checked by runStamps
	for _, stamp := range stamps[:len(stamps)-jobRunsKept] {
		if err := os.Remove(filepath.Join(dir, "runs", stamp+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// readRun reads one record. A record left "running" by a run that is no
// longer going -- its job's lock is free -- reads as interrupted.
func readRun(name, stamp string) (jobRun, error) {
	dir, err := jobDir(name)
	if err != nil {
		return jobRun{}, err
	}
	if !runStampPattern.MatchString(stamp) {
		return jobRun{}, fmt.Errorf("%q is not a run's stamp", stamp)
	}
	data, err := readPrivate(filepath.Join(dir, "runs", stamp+".json"), jobRunMaxBytes)
	if err != nil {
		return jobRun{}, err
	}
	var r jobRun
	if err := json.Unmarshal(data, &r); err != nil {
		return jobRun{}, fmt.Errorf("the record of %s's run %s does not read: %v", name, stamp, err)
	}
	if r.Job != name || r.Stamp != stamp {
		return jobRun{}, fmt.Errorf("the record %s/%s names another run", name, stamp)
	}
	if r.State == runRunning && !jobLockHeld(filepath.Join(dir, "lock")) {
		r.State = runInterrupted
		r.Why = "it was killed before it ended"
	}
	return r, nil
}

// latestRun is a job's last run: its newest record that is not a skip, or,
// when every record is one, the newest skip; ok is false when it has none. A
// skipped run asked nothing, and is newer than the long run it waited on, so
// a newest-record rule would put "skipped" where that run's answer belongs,
// in /jobs and at launch.
func latestRun(name string) (r jobRun, ok bool, err error) {
	r, _, ok, err = lastRunAndSkips(name)
	return r, ok, err
}

// lastRunAndSkips is latestRun, and how many skipped runs came after it (0
// when r is itself a skip).
func lastRunAndSkips(name string) (r jobRun, skips int, ok bool, err error) {
	stamps, err := runStamps(name)
	if err != nil || len(stamps) == 0 {
		return jobRun{}, 0, false, err
	}
	var newestSkip jobRun
	for i := len(stamps) - 1; i >= 0; i-- {
		rec, err := readRun(name, stamps[i])
		if err != nil {
			return jobRun{}, 0, false, err
		}
		if rec.State != runSkipped {
			return rec, len(stamps) - 1 - i, true, nil
		}
		if newestSkip.Stamp == "" {
			newestSkip = rec
		}
	}
	return newestSkip, 0, true, nil
}

// seenStamp is the newest run the chat's launch has shown for a job ("" for
// none).
func seenStamp(name string) string {
	dir, err := jobDir(name)
	if err != nil {
		return ""
	}
	data, err := readPrivate(filepath.Join(dir, "seen"), 64)
	if err != nil {
		return ""
	}
	if s := strings.TrimSpace(string(data)); runStampPattern.MatchString(s) {
		return s
	}
	return ""
}

// markSeen records that the launch has shown a job's runs up to stamp.
func markSeen(name, stamp string) error {
	dir, err := jobDir(name)
	if err != nil {
		return err
	}
	if !runStampPattern.MatchString(stamp) {
		return fmt.Errorf("%q is not a run's stamp", stamp)
	}
	return writePrivate(filepath.Join(dir, "seen"), []byte(stamp+"\n"))
}
