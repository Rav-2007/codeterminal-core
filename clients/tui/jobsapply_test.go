package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// `mochiii jobs apply` (jobsapply.go): a person at a terminal writes the last
// run's proposed changes, one typed y at a time, through the edit path with a
// backup; stale and outside changes are refused; a record is gone through once.

// applyTest is a job whose last run proposed the given changes, in a project
// holding files.
func applyTest(t *testing.T, input string, terminal bool, files map[string]string, proposals ...protocol.EditBlockWire) *cliTest {
	t.Helper()
	c := newCLITest(t, input, terminal)
	for name, content := range files {
		writeTempFile(t, c.root, name, content)
	}
	if _, err := saveJob(aJob("nightly", c.root)); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.Local)
	end := at.Add(time.Minute)
	r := jobRun{Schema: jobRunSchema, Job: "nightly", Stamp: runStamp(at), By: jobByTimer, Started: at, Ended: &end,
		State: runDone, Result: &headlessResult{Result: "Fixed.", Edits: []headlessEdit{{File: "a.txt", Diff: "- x\n+ y"}}},
		Proposals: proposals}
	if err := writeRun("nightly", r); err != nil {
		t.Fatal(err)
	}
	return c
}

func lastApplied(t *testing.T) *jobApplied {
	t.Helper()
	r, ok, err := latestRun("nightly")
	if !ok || err != nil {
		t.Fatalf("no record: %v", err)
	}
	return r.Applied
}

var (
	fixA = protocol.EditBlockWire{FilePath: "a.txt", Search: "helo", Replace: "hello"}
	fixB = protocol.EditBlockWire{FilePath: "b.txt", Search: "wrld", Replace: "world"}
)

// EACH CHANGE IS ASKED FOR: n skips it, y writes it, and the backup holds what
// the written file was. The no comes first, so a reader that lost the typed-
// ahead answers would read the y as no answer at all.
func TestApplyingAJobsChangesAsksForEachOne(t *testing.T) {
	c := applyTest(t, "n\ny\n", true, map[string]string{"a.txt": "helo\n", "b.txt": "wrld\n"}, fixA, fixB)
	if code := c.jobs("apply", "nightly"); code != exitDone {
		t.Fatalf("exit %d: %s%s", code, c.out, c.err)
	}
	if got := readFileString(t, filepath.Join(c.root, "a.txt")); got != "helo\n" {
		t.Errorf("a.txt, answered n, is %q", got)
	}
	if got := readFileString(t, filepath.Join(c.root, "b.txt")); got != "world\n" {
		t.Errorf("b.txt, answered y, is %q", got)
	}
	a := lastApplied(t)
	if a == nil || !slices.Equal(a.Written, []string{"b.txt"}) || a.Skipped != 1 || a.Refused != 0 || a.Backup == "" {
		t.Fatalf("the record says %+v", a)
	}
	if strings.Count(c.out.String(), "Apply this one?") != 2 || !strings.Contains(c.out.String(), "mochiii edits undo") {
		t.Errorf("the conversation:\n%s", c.out)
	}
	found := false
	_ = filepath.WalkDir(a.Backup, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if data, _ := os.ReadFile(p); string(data) == "wrld\n" {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Errorf("the backup %s does not hold b.txt as it was", a.Backup)
	}
}

// A PROJECT THAT MOVED is not written at its old path; nothing is asked.
func TestApplyingToAProjectThatMovedWritesNothing(t *testing.T) {
	c := applyTest(t, "y\n", true, map[string]string{"a.txt": "helo\n"}, fixA)
	moved := c.root + "-moved"
	if err := os.Rename(c.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, c.root); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if code := c.jobs("apply", "nightly"); code != exitError || !strings.Contains(c.err.String(), "gone or has moved") {
		t.Fatalf("exit %d: %s", code, c.err)
	}
	if got := readFileString(t, filepath.Join(moved, "a.txt")); got != "helo\n" {
		t.Errorf("a.txt is %q", got)
	}
}

// NO TERMINAL, NOTHING WRITTEN, whatever is piped in; the record stays open.
func TestApplyingAJobsChangesNeedsATerminal(t *testing.T) {
	c := applyTest(t, "y\ny\n", false, map[string]string{"a.txt": "helo\n", "b.txt": "wrld\n"}, fixA, fixB)
	if code := c.jobs("apply", "nightly"); code != exitError || !strings.Contains(c.err.String(), "needs you at a terminal") {
		t.Fatalf("exit %d: %s", code, c.err)
	}
	if readFileString(t, filepath.Join(c.root, "a.txt")) != "helo\n" || readFileString(t, filepath.Join(c.root, "b.txt")) != "wrld\n" {
		t.Error("a file was written with no terminal")
	}
	if a := lastApplied(t); a != nil {
		t.Errorf("the record was closed: %+v", a)
	}
}

// A STALE CHANGE IS REFUSED, for its file only, and before it is asked about:
// the one y goes to the change that still fits.
func TestAStaleChangeIsRefusedForItsFileOnly(t *testing.T) {
	c := applyTest(t, "y\n", true, map[string]string{"a.txt": "edited since\n", "b.txt": "wrld\n"}, fixA, fixB)
	c.jobs("apply", "nightly")
	if got := readFileString(t, filepath.Join(c.root, "a.txt")); got != "edited since\n" {
		t.Errorf("the stale change was written: a.txt is %q", got)
	}
	if got := readFileString(t, filepath.Join(c.root, "b.txt")); got != "world\n" {
		t.Errorf("b.txt is %q", got)
	}
	if a := lastApplied(t); a == nil || a.Refused != 1 || !slices.Equal(a.Written, []string{"b.txt"}) {
		t.Errorf("the record says %+v", a)
	}
	if strings.Count(c.out.String(), "Apply this one?") != 1 {
		t.Errorf("a refused change was asked about:\n%s", c.out)
	}
}

// A CHANGE OUTSIDE THE PROJECT IS NEVER WRITTEN, even when the record was
// edited by hand to hold one and the person says y.
func TestAJobsChangeOutsideTheProjectIsNeverWritten(t *testing.T) {
	c := applyTest(t, "y\ny\n", true, nil)
	outside := filepath.Join(filepath.Dir(c.root), "outside.txt")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _, _ := latestRun("nightly")
	r.Proposals = []protocol.EditBlockWire{
		{FilePath: "../outside.txt", Search: "keep", Replace: "gone"},
		{FilePath: outside, Search: "keep", Replace: "gone"},
	}
	if err := writeRun("nightly", r); err != nil {
		t.Fatal(err)
	}
	c.jobs("apply", "nightly")
	if got := readFileString(t, outside); got != "keep\n" {
		t.Fatalf("a file outside the project was written: %q", got)
	}
	if a := lastApplied(t); a == nil || a.Refused != 2 || len(a.Written) != 0 {
		t.Errorf("the record says %+v", a)
	}
}

// EMPTY OR NO ANSWER SKIPS.
func TestAnEmptyOrMissingAnswerSkips(t *testing.T) {
	c := applyTest(t, "\n", true, map[string]string{"a.txt": "helo\n", "b.txt": "wrld\n"}, fixA, fixB)
	c.jobs("apply", "nightly")
	if readFileString(t, filepath.Join(c.root, "a.txt")) != "helo\n" || readFileString(t, filepath.Join(c.root, "b.txt")) != "wrld\n" {
		t.Error("a change was written without a y")
	}
	if a := lastApplied(t); a == nil || a.Skipped != 2 || a.Backup != "" {
		t.Errorf("the record says %+v", a)
	}
}

// A RECORD IS GONE THROUGH ONCE: the second apply asks nothing and writes
// nothing, and says what the first did.
func TestAJobsChangesAreGoneThroughOnce(t *testing.T) {
	c := applyTest(t, "y\n", true, map[string]string{"a.txt": "helo\n"}, fixA)
	c.jobs("apply", "nightly")
	writeTempFile(t, c.root, "a.txt", "helo\n") // as if the person put it back by hand
	again := newCLITestSameHome(t, c, "y\n")
	if code := again.jobs("apply", "nightly"); code != exitDone {
		t.Fatalf("exit %d: %s", code, again.err)
	}
	if strings.Contains(again.out.String(), "Apply this one?") || !strings.Contains(again.out.String(), "were gone through") {
		t.Errorf("the second apply said:\n%s", again.out)
	}
	if got := readFileString(t, filepath.Join(c.root, "a.txt")); got != "helo\n" {
		t.Errorf("the second apply wrote a.txt: %q", got)
	}
}

// `jobs show --diff` says how to apply, and afterwards that it was done; the
// usage lists the command.
func TestShowSaysHowToApply(t *testing.T) {
	c := applyTest(t, "y\n", true, map[string]string{"a.txt": "helo\n"}, fixA)
	c.jobs("show", "nightly", "--diff")
	if !strings.Contains(c.out.String(), "mochiii jobs apply nightly") {
		t.Errorf("show --diff before:\n%s", c.out)
	}
	c.jobs("apply", "nightly")
	after := newCLITestSameHome(t, c, "")
	after.jobs("show", "nightly", "--diff")
	if !strings.Contains(after.out.String(), "were gone through") {
		t.Errorf("show --diff after:\n%s", after.out)
	}
	if !strings.Contains(jobsUsage, "mochiii jobs apply <name>") {
		t.Error("the usage does not list apply")
	}
}

// A JOB'S RUN KEEPS ITS EXACT CHANGES, and `--output json` stays as it was:
// the exact search text is in the record, never in the json a script reads.
func TestAJobsRunKeepsItsExactChanges(t *testing.T) {
	_, _, runner, _ := jobRunTest(t, nil)
	answers := make(chan protocol.ToolApprovalResponse, 1)
	build := aRunThatAsksToBuildThenProposesAnEdit(answers)
	headlessDaemon(t, jobFeatures, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) { build(t, dec, enc) })
	_, rec := runner.run("nightly")
	<-answers
	want := []protocol.EditBlockWire{{FilePath: "a.txt", Search: "helo", Replace: "hello"}}
	if !slices.Equal(rec.Proposals, want) {
		t.Errorf("the run kept %+v", rec.Proposals)
	}
	if stored, ok, err := latestRun("nightly"); !ok || err != nil || !slices.Equal(stored.Proposals, want) {
		t.Errorf("the stored record kept %+v (%v)", stored.Proposals, err)
	}
	out, err := json.Marshal(rec.Result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"search"`) || strings.Contains(string(out), `"proposals"`) {
		t.Errorf("--output json changed: %s", out)
	}
}
