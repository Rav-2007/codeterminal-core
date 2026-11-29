package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// What threading a context into the request path actually buys, pinned as
// measurements rather than left as an assumption.
//
// The assumption worth disproving is that threading a context makes a slow
// query stoppable. It does not, and the difference is not in the plumbing --
// modernc.org/sqlite wires sqlite3_interrupt to ctx.Done (interruptOnDone,
// sqlite.go:800) and that mechanism works. It is that sqlite3_interrupt is
// polled in the VDBE loop, and an FTS5 trigram match over a huge quoted phrase
// spends its time somewhere that never polls it.
//
// Both halves are asserted, in opposite directions, so the boundary between
// them cannot move without a test noticing.
//
// THE RETRIEVAL BOUND SITS IN FRONT OF SearchTurns, so a test that wants to
// observe ENGINE behaviour must go around it. When maxLexicalQueryChars landed,
// all three tests below still used a 200,000-character query and two of them
// went on PASSING -- for the wrong reason, because the bound refused the query
// in 171 microseconds and no FTS5 match ever ran. One failed loudly and that is
// the only reason the other two were looked at. Queries here are therefore
// either deliberately UNDER the bound (when the point is cancellation) or issued
// straight against the database (when the point is what SQLite does).
//
// EVERY DURATION HERE IS WALL-CLOCK and the bounds are deliberately loose:
// each compares an interrupted run against a cancel point an order of magnitude
// away, so machine speed cannot decide the outcome.

// The plumbing half. An already-cancelled context must stop a search before it
// starts, which is what makes daemon shutdown able to reach this work at all --
// it previously ran on context.Background() and could not be reached.
// alreadyCancelledCeiling bounds a call made with a context that was cancelled
// BEFORE it started. There is no work to interrupt: the driver should observe
// the dead context and return, so anything approaching a second means it ran
// the query first and checked afterwards.
//
// A stated constant rather than a derivation, because there is nothing to derive
// from -- no timeout, no delay, no server. What it protects is the difference
// between "checked the context" and "ran, then noticed", and two seconds is
// roughly 30x the measured return while staying far below the multi-second cost
// of actually executing these queries.
const alreadyCancelledCeiling = 2 * time.Second

// cteCancelAfter is when the recursive-CTE test cancels; the ceiling below is a
// multiple of it, so moving one moves the other.
const cteCancelAfter = 500 * time.Millisecond

func TestSQLiteCancellation_ACancelledContextStopsASearchBeforeItRuns(t *testing.T) {
	mem, _ := openTestMemoryStore(t)
	if err := mem.AppendTurn(t.Context(), tscope("/ws"), "user", "hello goroutines"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// UNDER the bound on purpose: an over-bound query is refused before the
	// context is ever consulted, which would make this pass without the
	// cancellation it claims to test.
	start := time.Now()
	_, err := mem.SearchTurns(ctx, tscope("/ws"), strings.Repeat("x", maxLexicalQueryChars/2), 5)
	elapsed := time.Since(start)

	if errors.Is(err, errLexicalQueryTooLong) {
		t.Fatal("this query is over the lexical bound, so it never reached the driver; " +
			"the test is measuring the bound rather than cancellation")
	}
	if err == nil {
		t.Fatal("a search on a cancelled context returned no error; the context is not reaching the driver")
	}
	// THE PROPERTY, NOT THE CLOCK. "It returned fast" is satisfied by a driver
	// that failed for an unrelated reason. Only the error identity says the
	// cancellation is what stopped it.
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled -- something other than the context ended this query", err)
	}
	if elapsed > alreadyCancelledCeiling {
		t.Errorf("a search on an already-cancelled context still took %s; the query ran anyway", elapsed)
	}
}

// The half that works. sqlite3_interrupt is polled in the VDBE loop, so a
// recursive CTE abandons its work promptly.
func TestSQLiteCancellation_ReachesTheVDBELoop(t *testing.T) {
	mem, _ := openTestMemoryStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(cteCancelAfter); cancel() }()

	start := time.Now()
	var n int
	err := mem.db.QueryRowContext(ctx,
		`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 2000000000)
		 SELECT count(*) FROM c`).Scan(&n)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("a two-billion-row recursive CTE completed; it was supposed to be cancelled")
	}
	// Uncancelled this runs for minutes. Measured 511 ms when cancelled at 500 ms,
	// so 20x the cancel point separates "the interrupt worked" from "it did not"
	// without asserting how fast any particular machine is.
	if elapsed > 20*cteCancelAfter {
		t.Errorf("cancelled at 500ms, the CTE ran for %s; sqlite3_interrupt is no longer reaching "+
			"the VDBE loop, and every claim about cancellation in serveConn depends on it", elapsed)
	}
}

// WHAT EACH PLATFORM WAS MEASURED TO DO -- not what SQLite is assumed to do.
//
// The comment below says a failure here is good news, and it was written with
// TIME in mind: a newer SQLite or driver would start polling the interrupt, the
// test would fire ONCE, and somebody would reconcile it. That is right, and the
// baseline it compared against was global when the behaviour is PER PLATFORM.
// On a platform axis an unconditional assertion does not fire once -- it fires
// on every run of the platform where the premise is false, forever, and nobody
// can "fix" SQLite being better.
//
// Measured on CI run 35179379541, 2026-09-17, the first macOS execution this
// line of work ever had: darwin returned a genuine context.Canceled after
// 227.709625 ms against a 1 s bar. Linux returns after seconds and does not.
//
// A GOOS that is ABSENT skips with instructions rather than borrowing a
// default. An unmeasured platform is not evidence for either behaviour, and
// picking one would reintroduce exactly the error this map fixes.
var fts5InterruptHonoured = map[string]bool{
	"linux":  false, // ~3.6 s uncancelled; the VDBE loop never polls inside the phrase match
	"darwin": true,  // 227.709625 ms, a genuine context.Canceled -- once; see fts5InterruptVaries
	// windows is deliberately absent rather than false: it refuses a
	// 200,000-character phrase before the interrupt is relevant at all, so the
	// errors.Is check below skips it and this map is never consulted there.
}

// WHERE ONE SAMPLE WAS NOT A MEASUREMENT. modernc.org/sqlite checks the
// interrupt only between VDBE steps, so a cancel that lands inside the phrase
// match waits for the match to end; where the 200 ms cancel lands depends on how
// fast the runner is. darwin honoured it once (227 ms, run 35179379541), then
// crossed the 1 s bar about one run in three (docs/A_DELIVER_2026-09-20.md),
// and took 1.86 s on macOS CI on 2026-11-29 (PR #145), when macOS began running
// on every push. On a platform listed here the test still requires a genuine
// context.Canceled, but it LOGS the timing instead of asserting it -- with the
// same query's uncancelled time when the bar was crossed, which is what tells
// "cut short, slowly" from "ran to the end". linux stays strict: there the match
// ignores the interrupt every time, the behaviour serveConn's cancellation
// comment is written against. Keep darwin's entry above: the floor test below
// requires it, and it is the measurement this note qualifies.
var fts5InterruptVaries = map[string]bool{"darwin": true}

// A VACUITY FLOOR ON THE BASELINE MAP ITSELF.
//
// The skip in the phrase-match test is the right answer for a GOOS nobody has
// measured. It is the WRONG answer to somebody deleting a measurement, and the
// two are indistinguishable at the point of the skip. Found by this test's own
// neuter arm: deleting the linux entry took the phrase-match test from PASS to
// SKIP at exit 0 -- green, and characterising nothing.
//
// These two platforms have been measured on this repository's CI, so a missing
// entry is a LOST MEASUREMENT rather than an unmeasured platform. That is a
// statement about recorded facts, not an enumeration of policy: it says what has
// been observed, and observations are exactly the thing that may be enumerated.
func TestFTS5InterruptBaselineHasNotBeenEmptied(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		if _, ok := fts5InterruptHonoured[goos]; !ok {
			t.Errorf("fts5InterruptHonoured has no entry for %q. Both platforms were measured on this "+
				"repository's own CI, so a missing entry is a DELETED measurement and not an unmeasured "+
				"platform -- and the phrase-match test would SKIP at exit 0 rather than fail, which is "+
				"how a characterisation quietly stops characterising. If a platform genuinely stopped "+
				"being built, drop it from this floor in the same commit and say why.", goos)
		}
	}
}

// The half that does not work, asserted so it cannot quietly stop being true.
//
// A FAILURE HERE IS GOOD NEWS, not a regression: it means a newer SQLite or
// driver polls the interrupt inside FTS5, and serveConn's comment plus the
// reasoning behind the retrieval bound should be revisited.
func TestSQLiteCancellation_DoesNotReachAnFTS5PhraseMatch(t *testing.T) {
	// SKIPPED ON WINDOWS BEFORE ANYTHING IS OPENED. This test cannot say anything
	// there, and it can fail. fts5InterruptHonoured has no windows entry, so the
	// body below only ever ended as a skip on that platform ("no measured
	// baseline") -- but by then the 200,000-character MATCH is already running,
	// and SQLite does not poll the interrupt inside it, so the query goes on
	// holding memory.db after the context is cancelled. t.TempDir's cleanup then
	// cannot delete the file on Windows ("The process cannot access the file
	// because it is being used by another process") and fails a test that had
	// skipped. Seen on build run #436, job "cross (windows-latest, daemon)".
	//
	// Skipping first means no database is opened and no heavy query is started.
	// Every other platform runs exactly as before. To give Windows a baseline,
	// measure it, add the entry to fts5InterruptHonoured, and make the query's
	// end observable before the store is closed so the file is released.
	if runtime.GOOS == "windows" {
		t.Skip("windows has no measured FTS5 interrupt baseline, and the uninterruptible phrase match " +
			"keeps memory.db open past t.TempDir's cleanup there (build run #436)")
	}
	mem, _ := openTestMemoryStore(t)
	for i := range 50 {
		if err := mem.AppendTurn(t.Context(), tscope("/ws"), "user",
			fmt.Sprintf("turn %d about goroutines and channels", i)); err != nil {
			t.Fatal(err)
		}
	}
	// ISSUED DIRECTLY AGAINST THE DATABASE, not through SearchTurns, because
	// SearchTurns now refuses this length outright. What is characterised here is
	// SQLite, not the daemon's policy in front of it, so the policy is bypassed
	// rather than worked around. The phrase is built exactly as SearchTurns
	// builds one.
	//
	// 200k measured at ~3.6 s uncancelled ON THIS LINUX BOX, which is a
	// wall-clock number about one machine and not a property of SQLite.
	const cancelAfter = 200 * time.Millisecond
	// DERIVED FROM cancelAfter, not chosen. If the interrupt were honoured the
	// query would return within a small multiple of the cancel; requiring 5x
	// separates "ignored the interrupt" from "honoured it slowly" without
	// asserting anything about how fast this particular machine is. The previous
	// form compared against a flat 1500 ms, and that is what broke on Windows.
	const honouredWithin = 5 * cancelAfter
	phrase := `"` + strings.Repeat("x", 200000) + `"`
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(cancelAfter); cancel() }()

	start := time.Now()
	var role string
	err := mem.db.QueryRowContext(ctx,
		`SELECT t.role FROM turns_fts JOIN turns t ON t.id = turns_fts.rowid
		 WHERE turns_fts MATCH ? LIMIT 1`, phrase).Scan(&role)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("the query reported no error at all; database/sql is not observing the context")
	}
	// THE ERROR MUST BE CANCELLATION BEFORE ELAPSED TIME MEANS ANYTHING.
	//
	// This check did not exist, and its absence is what made this test wrong
	// rather than merely fragile. It asserted only that SOME error came back
	// quickly, then concluded SQLite had started honouring the interrupt.
	//
	// Measured on windows-latest in CI 2026-09-09: the query returned an error
	// after 120.2 ms -- BEFORE the 200 ms cancel had even fired, so the error
	// could not possibly have been the interrupt. That platform refuses a
	// 200,000-character phrase for its own reasons, and the test read it as a
	// change in SQLite's behaviour and advised acting on it.
	if !errors.Is(err, context.Canceled) {
		t.Skipf("the query failed after %s for a reason that is not cancellation (%v).\n"+
			"This platform refuses the phrase before the interrupt is relevant, so there is nothing "+
			"to characterise here -- it is NOT evidence that SQLite's interrupt behaviour changed.", elapsed, err)
	}

	// COMPARED AGAINST THIS PLATFORM'S MEASUREMENT, in both directions, so the
	// boundary cannot move on any platform without a test noticing -- which is
	// what the file header claims of every pair in it.
	honoured := elapsed < honouredWithin
	if fts5InterruptVaries[runtime.GOOS] {
		full := "not measured: the bar was met"
		if !honoured { // the same query on the same runner, uncancelled: was this one cut short?
			s := time.Now()
			_ = mem.db.QueryRowContext(context.Background(),
				`SELECT t.role FROM turns_fts JOIN turns t ON t.id = turns_fts.rowid
				 WHERE turns_fts MATCH ? LIMIT 1`, phrase).Scan(&role)
			full = time.Since(s).String()
		}
		t.Logf("%s: cancelled at %s, the FTS5 match returned context.Canceled after %s (within the %s bar: %v; "+
			"the same query uncancelled: %s). Timing varies here (fts5InterruptVaries), so it is recorded, "+
			"not asserted.", runtime.GOOS, cancelAfter, elapsed, honouredWithin, honoured, full)
		return
	}
	want, haveBaseline := fts5InterruptHonoured[runtime.GOOS]
	if !haveBaseline {
		t.Skipf("no measured baseline for GOOS=%s: the query returned a genuine context.Canceled after "+
			"%s against a %s bar, so honoured=%v here. Measure it, then add the entry to "+
			"fts5InterruptHonoured. An unmeasured platform must not borrow another platform's baseline.",
			runtime.GOOS, elapsed, honouredWithin, honoured)
	}
	switch {
	case honoured == want:
		// The recorded behaviour. Nothing to report.
	case honoured:
		t.Errorf("cancelled at %s, the FTS5 match returned after %s (under the %s bar) with a genuine "+
			"context.Canceled -- SQLite now HONOURS the interrupt inside a phrase match on %s, where the "+
			"recorded baseline says it does not.\n"+
			"This is an improvement, not a failure. Re-measure, then update serveConn's cancellation "+
			"comment AND this platform's entry in fts5InterruptHonoured.\n"+
			"IT DOES NOT ON ITS OWN JUSTIFY REMOVING THE LEXICAL BOUND, and an earlier wording of this "+
			"message said it might. Cancellation only helps a client that actually disconnects; the bound "+
			"also covers the caller that waits, and gatherContext, which is not cancelled mid-turn. The "+
			"bound's own assertions live in lexicalbound_test.go and do not depend on this test at all.",
			cancelAfter, elapsed, honouredWithin, runtime.GOOS)
	default:
		t.Errorf("cancelled at %s, the FTS5 match ran for %s (past the %s bar) on %s, where the recorded "+
			"baseline says the interrupt IS honoured. Either cancellation has regressed, or this runner is "+
			"slow enough to cross a bar set at 5x the cancel point. DISTINGUISH THOSE BEFORE EDITING THE "+
			"BASELINE: the first is a real loss of a defence, the second is a wall-clock artefact and "+
			"editing the baseline would bury it.",
			cancelAfter, elapsed, honouredWithin, runtime.GOOS)
	}
}

// The plumbing reaches the handler, not just the store: handleSearch takes the
// connection's context now, so a daemon shutting down does not wait on a search.
func TestHandleSearch_UsesTheContextItIsGiven(t *testing.T) {
	mem, _ := openTestMemoryStore(t)
	if err := mem.AppendTurn(t.Context(), tscope("/ws"), "user", "hello"); err != nil {
		t.Fatal(err)
	}
	srv := &Server{workspace: "/ws", memory: mem, logger: discardLogger()}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// UNDER the bound, for the reason given at the top of this file: an
	// over-bound query is refused before the context matters, and this test would
	// then pass with no context threading at all.
	var buf strings.Builder
	start := time.Now()
	srv.handleSearch(ctx, json.NewEncoder(&buf), protocol.SearchRequest{
		Search: true, Query: strings.Repeat("x", maxLexicalQueryChars/2), Limit: 5,
	})
	elapsed := time.Since(start)

	var resp protocol.SearchResponse
	if err := json.Unmarshal([]byte(buf.String()), &resp); err != nil {
		t.Fatalf("decoding response: %v (raw %q)", err, buf.String())
	}
	if resp.Error == "" {
		t.Error("a search on a cancelled context answered as though it had succeeded")
	}
	if elapsed > alreadyCancelledCeiling {
		t.Errorf("handleSearch ran for %s on an already-cancelled context; it is not using the "+
			"context it was given", elapsed)
	}
}
