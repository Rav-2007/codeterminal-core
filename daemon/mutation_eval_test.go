//go:build eval

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// THE EDIT-SHAPED EVAL, REBUILT ON TODAY'S CODE (roadmap B2, H6; 2026-12-12).
//
// Run it explicitly:
//
//	go test -tags eval -run TestMutationEditRetrievalEval -v -timeout 90m .
//
// WHAT IT ASKS: when a test fails, does the context Mochiii hands the model
// contain the line that has to change? That is the core coding action, and the
// query is what the user pastes or the agent sees -- the raw `go test` output,
// which names the TEST, its file and line, and what it expected, but not the
// code under test.
//
// WHY IT REPLACES edit_eval_test.go's approach. That eval rebuilds historical
// bug states from 200-commit-old trees, so it measures a corpus that is no
// longer the product (its own header says so). This one puts a known bug into
// TODAY's tree instead:
//
//   - one checkout of HEAD is indexed once, the way `mochiii index` would;
//   - for each case one line is changed (a realistic one-line bug), and that
//     file is re-indexed by reindexFile, as the daemon does after a file changes,
//     so the index describes the buggy tree the user has;
//   - the case's own package tests are run and their raw output is the query;
//   - the ground truth is exact: the changed line, in the changed file.
//
// THE CASES ARE PRE-REGISTERED. They were chosen, and each checked to be caught
// by an existing test (only `go test`, no retrieval), BEFORE this eval was ever
// run; the commit that adds this file is the record. Two candidates were
// dropped at that check, because no test catches them (they are not bugs: a
// later check still refuses what they let through), not for how retrieval did:
// an SGR colon in clients/tui/sanitize.go and "backup" run together in
// clients/tui/connectbackup.go.
//
// WHAT IS MEASURED, per case:
//   - DELIVERED: the changed line is in what production gives the model --
//     retrieveTopK at defaultK, file:line references resolved from the failure
//     text (resolveRefs), then deliverWithinBudget, all as gatherContext does.
//     This is the primary number.
//   - FILE: any delivered span is from the changed file.
//   - prod rank: the changed line's rank in the retrieved top-k.
//   - full rank (k = every chunk, after rerank) and raw semantic rank (no
//     lexical tier, no reweighting): together they say whether a miss is outside
//     the candidate pool (H6: similarity too low) or fetched and reranked out.
//   - FOLLOWING (H7, added 2026-12-12): DELIVERED again, from the same hits, but
//     with the direct spans gatherContext now builds (directSpansFollowingTests:
//     the references, then the failing test's calls). Both arms' delivered sizes
//     are logged, and the holdout (mutationHoldoutCases) is reported apart.
//
// HOW THE RESULT IS READ (pre-registered). This run decides whether H6 is worth
// work on today's code; it changes no retrieval code.
//   - DELIVERED in 9 or more of 12: edit-shaped retrieval is not where the product
//     is weak; B2 closes as measured, and H6 is recorded as not reproduced.
//   - 8 or fewer: each miss is classified by its semantic rank against the
//     candidate pool (rerankPoolSize(defaultK)): outside it is H6, inside it is
//     the rerank. The next step is proposed from that split, as its own
//     pre-registered change.
//   - Either way the per-case numbers are recorded with the date and commit,
//     never compared against edit_eval_test.go's, which measure another corpus.

type mutationCase struct {
	name string
	file string // repository-relative, forward slashes
	old  string // exact text, present exactly once
	new  string
	dir  string // the module directory go test runs in
	pkg  string // the package argument
	run  string // the -run filter that catches it
}

var mutationCases = []mutationCase{
	{"utf8-cut-splits-rune", "daemon/toolresult.go",
		"for n > 0 && s[n]&0xC0 == 0x80 {", "for n > 0 && s[n]&0xC0 == 0x40 {",
		"daemon", ".", "Truncat|UTF|Render|ToolResult"},
	{"vision-refusal-400-missed", "daemon/images.go",
		"if status != 400 && status != 404 && status != 415 && status != 422 {", "if status != 404 && status != 415 && status != 422 {",
		"daemon", ".", "CannotSee|Image"},
	{"capfield-keeps-newline", "daemon/mcp/session.go",
		"if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {", "if r < 0x09 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {",
		"daemon", "./mcp", "."},
	{"bidi-pdi-passes", "clients/tui/sanitize.go",
		"(r >= 0x2066 && r <= 0x2069)", "(r >= 0x2066 && r <= 0x2068)",
		"clients/tui", ".", "Bidi|Sanitiz"},
	{"frac-upside-down", "clients/tui/latex.go",
		`return texOperand(num) + "/" + texOperand(den)`, `return texOperand(den) + "/" + texOperand(num)`,
		"clients/tui", ".", "TeX|Formula"},
	{"merge-misses-touching-spans", "daemon/chunkmerge.go",
		"if next.StartLine > cur.EndLine+1 {", "if next.StartLine > cur.EndLine {",
		"daemon", ".", "Merge|Splice|Adjacent"},
	{"instructions-name-case-sensitive", "daemon/autorule.go",
		"\tcase string:\n\t\treturn strings.Contains(strings.ToLower(t), strings.ToLower(protocol.InstructionsFile))",
		"\tcase string:\n\t\treturn strings.Contains(t, protocol.InstructionsFile)",
		"daemon", ".", "Auto|Instructions"},
	{"refused-key-no-fallback", "daemon/fallback.go",
		"\tcase me.Class == ClassAuth:\n", "\tcase me.Class == ClassAuth && me.perDay:\n",
		"daemon", ".", "Fallback|Backup"},
	{"zdr-backup-rule-inverted", "daemon/fallback.go",
		"return !usesRoutingDialect(primaryBase) || usesRoutingDialect(backupBase)", "return usesRoutingDialect(backupBase)",
		"daemon", ".", "Fallback|Backup|Retention|ZDR"},
	{"peer-uid-check-only-root", "protocol/peerauth.go",
		"if peerUID != uint32(selfUID) {", "if peerUID == 0 && peerUID != uint32(selfUID) {",
		"protocol", ".", "."},
	{"credential-flag-case", "protocol/argkeys.go",
		`return strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(s))`,
		`return strings.NewReplacer("-", "", "_", "", ".", "").Replace(s)`,
		"protocol", ".", "."},
	{"nvidia-key-unscrubbed", "daemon/scrub.go",
		"{\"nvidia_key\", regexp.MustCompile(`\\bnvapi-[A-Za-z0-9_-]{32,}`)},",
		"{\"nvidia_key\", regexp.MustCompile(`\\bnvapi-[A-Za-z0-9]{32,}`)},",
		"daemon", ".", "Scrub|Secret|Credential|Key"},
}

// mutationHoldoutCases are H7's holdout (docs/RETRIEVAL_EVAL_TREND.md,
// 2026-12-12): chosen by scripts/mutation-holdout.py (seed 20261212) on the
// commit that pre-registers H7, before any of its code existed, and committed
// here on their own, before that code. Nobody studied them: they are what says
// whether the change works beyond the 12 cases above, which it was designed
// from. Taken as the script printed them; none was dropped or edited.
var mutationHoldoutCases = []mutationCase{
	{"turnwriter-48", "daemon/turnwriter.go",
		"\tif err := w.enc.Encode(resp); err != nil {", "\tif err := w.enc.Encode(resp); err == nil {",
		"daemon", ".", "^TestAgentbenchConnectsAndReportsTheDaemonsModelCallCount$"},
	{"socketdir_unix-50", "protocol/socketdir_unix.go",
		"\tif err != nil {", "\tif err == nil {",
		"protocol", ".", "^TestEnsureOwnerOnlyDir_TightensAPermissiveExistingDirectory$"},
	{"github-57", "clients/tui/github.go",
		"\tif err != nil {", "\tif err == nil {",
		"clients/tui", ".", "^TestGitHubConnectTakesTheTokenFromAHiddenBoxAndKeepsNoCopy$"},
	{"chatscope-92", "daemon/chatscope.go",
		"\tif surface == SurfaceTerminal && windowPattern.MatchString(id) {", "\tif surface != SurfaceTerminal && windowPattern.MatchString(id) {",
		"daemon", ".", "^TestWindowFor$"},
	{"pathhazard-94", "editapply/pathhazard.go",
		"\tif err := RejectUnprintablePath(rel); err != nil {", "\tif err := RejectUnprintablePath(rel); err == nil {",
		"editapply", ".", "^TestConfinementConformance_EditapplyRefusesEveryHazardVector$"},
	{"jobtimer_launchd-64", "clients/tui/jobtimer_launchd.go",
		"\tif err != nil {", "\tif err == nil {",
		"clients/tui", ".", "^TestTheLaunchdTimerRunsTheseCommands$"},
	{"memorycompact-30", "daemon/memorycompact.go",
		"\tif mode != 2 { // 2 = INCREMENTAL", "\tif mode == 2 { // 2 = INCREMENTAL",
		"daemon", ".", "^TestClearedHistoryGivesItsSpaceBack$"},
	{"mcp-360", "daemon/mcp/mcp.go",
		"\t\tif mayBeGiven && given != nil {", "\t\tif mayBeGiven && given == nil {",
		"daemon", "./mcp", "^TestAFloodedToolListIsRefusedBeforeItIsAllocated$"},
}

func init() {
	// It holds every case's bug, word for word: indexed, it would be the answer.
	evalSelfReferenceFiles["daemon/mutation_eval_test.go"] = true
}

// mutationAnchors is the changed lines of a mutated file, in its own numbering.
func mutationAnchors(file, mutated, inserted string) map[string][]int {
	at := strings.Index(mutated, inserted)
	first := strings.Count(mutated[:at], "\n") + 1
	var lines []int
	for i := 0; i <= strings.Count(strings.TrimSuffix(inserted, "\n"), "\n"); i++ {
		lines = append(lines, first+i)
	}
	return map[string][]int{file: lines}
}

type mutationResult struct {
	set, name                string
	delivered, fileDelivered bool
	// H7's second arm: the same hits, with the failing test's calls followed.
	deliveredFollowing           bool
	followed                     int // declarations the step added
	chars, charsFollowing        int // delivered context, each arm
	prodRank, fullRank, semRank  int
	refs                         int
	deliveredSpans, corpusChunks int
}

func TestMutationEditRetrievalEval(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping eval test in -short mode")
	}
	ctx := context.Background()
	logger := log.New(os.Stderr, "mutation-eval: ", log.LstdFlags)

	embedder, err := sharedEvalEmbedder()
	if err != nil {
		t.Fatalf("starting the embedder: %v", err)
	}
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	head, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-parse: %v", err)
	}

	// A checkout of HEAD, never the working tree: the cases change files.
	wt := filepath.Join(t.TempDir(), "head")
	if out, err := exec.Command("git", "-C", repoRoot, "worktree", "add", "--detach", "-q", wt, "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("git", "-C", repoRoot, "worktree", "remove", "--force", wt).CombinedOutput(); err != nil {
			t.Logf("git worktree remove: %v\n%s", err, out)
		}
	})

	indexDir := filepath.Join(t.TempDir(), "index")
	store, err := NewChromemStore(indexDir)
	if err != nil {
		t.Fatal(err)
	}
	lexicalStore, err := NewFTSChunkStore(indexDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lexicalStore.Close()
	scan, err := indexRepoExcludingSelfReference(ctx, wt, embedder, store, lexicalStore, logger)
	if err != nil {
		t.Fatalf("indexing HEAD: %v", err)
	}
	// The daemon's own path for a changed file.
	srv := &Server{embedder: embedder, store: store, lexicalStore: lexicalStore}

	displayK := defaultK
	var results []mutationResult
	type setCase struct {
		set string
		c   mutationCase
	}
	var cases []setCase
	for _, c := range mutationCases {
		cases = append(cases, setCase{"B2", c})
	}
	for _, c := range mutationHoldoutCases {
		cases = append(cases, setCase{"holdout", c})
	}
	for _, sc := range cases {
		c := sc.c
		t.Run(sc.set+"/"+c.name, func(t *testing.T) {
			path := filepath.Join(wt, filepath.FromSlash(c.file))
			orig, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(orig), c.old); n != 1 {
				t.Fatalf("%s: the text to change occurs %d times, want 1", c.file, n)
			}
			mutated := strings.Replace(string(orig), c.old, c.new, 1)
			if err := os.WriteFile(path, []byte(mutated), 0o644); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(path, orig, 0o644); err != nil {
					t.Fatalf("restoring %s: %v", c.file, err)
				}
				if err := srv.reindexFile(ctx, wt, c.file); err != nil {
					t.Fatalf("re-indexing restored %s: %v", c.file, err)
				}
			}()
			if err := srv.reindexFile(ctx, wt, c.file); err != nil {
				t.Fatalf("re-indexing %s: %v", c.file, err)
			}

			cmd := exec.Command("go", "test", "-count=1", "-run", c.run, c.pkg)
			cmd.Dir = filepath.Join(wt, filepath.FromSlash(c.dir))
			out, err := cmd.CombinedOutput()
			query := strings.TrimSpace(string(out))
			if err == nil || !strings.Contains(query, "--- FAIL") {
				t.Fatalf("the bug was not caught by its tests, so there is no failure to ask with:\n%s", query)
			}

			anchors := mutationAnchors(c.file, mutated, c.new)
			prodHits, err := retrieveTopK(ctx, query, displayK, embedder, store, lexicalStore, true)
			if err != nil {
				t.Fatal(err)
			}
			fullHits, err := retrieveTopK(ctx, query, len(scan.Chunks), embedder, store, lexicalStore, true)
			if err != nil {
				t.Fatal(err)
			}
			semHits, err := retrieveTopK(ctx, query, len(scan.Chunks), embedder, store, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			refs := resolveRefs(query, wt, logger)
			direct := make([]Chunk, len(refs))
			for i, r := range refs {
				direct[i] = r.Span
			}
			delivered := deliverWithinBudget(direct, prodHits, wt, defaultExpandPolicy,
				displayK, defaultContextBudgetChars, false).Chunks
			// H7's arm: gatherContext's direct spans as it now builds them.
			withFollowing := directSpansFollowingTests(query, wt, logger)
			deliveredFollowing := deliverWithinBudget(withFollowing, prodHits, wt, defaultExpandPolicy,
				displayK, defaultContextBudgetChars, false).Chunks

			r := mutationResult{
				set: sc.set, name: c.name, prodRank: rankOfAnchor(prodHits, anchors),
				fullRank: rankOfAnchor(fullHits, anchors), semRank: rankOfAnchor(semHits, anchors),
				delivered: rankOfAnchor(delivered, anchors) != 0, refs: len(refs),
				deliveredSpans: len(delivered), corpusChunks: len(scan.Chunks),
				deliveredFollowing: rankOfAnchor(deliveredFollowing, anchors) != 0,
				followed:           len(withFollowing) - len(direct),
				chars:              chunkChars(delivered), charsFollowing: chunkChars(deliveredFollowing),
			}
			for _, d := range delivered {
				if d.FilePath == c.file {
					r.fileDelivered = true
				}
			}
			results = append(results, r)

			t.Logf("\n=== %s === changed %s lines %v\nquery (%d bytes, raw go test output):\n%s",
				c.name, c.file, anchors[c.file], len(query), truncateEval(query, 1500))
			t.Logf("DELIVERED=%t file-delivered=%t prod-rank=%d full-rank=%d semantic-rank=%d (pool %d, corpus %d) refs=%d",
				r.delivered, r.fileDelivered, r.prodRank, r.fullRank, r.semRank, rerankPoolSize(displayK), len(scan.Chunks), r.refs)
			for i, h := range prodHits {
				t.Logf("  retrieved #%d %s", i+1, chunkID(h))
			}
			for i, d := range delivered {
				t.Logf("  delivered #%d %s", i+1, chunkID(d))
			}
			t.Logf("FOLLOWING: DELIVERED=%t, %d declaration(s) followed, %d -> %d chars delivered",
				r.deliveredFollowing, r.followed, r.chars, r.charsFollowing)
			for _, f := range withFollowing[len(direct):] {
				t.Logf("  followed %s", chunkID(f))
			}
		})
	}

	var b strings.Builder
	fmt.Fprintf(&b, "\nMUTATION EDIT EVAL at %s (k=%d, pool %d):\n", strings.TrimSpace(string(head)), displayK, rerankPoolSize(displayK))
	for _, set := range []string{"B2", "holdout"} {
		delivered, files, following := 0, 0, 0
		var lost []string
		n := 0
		fmt.Fprintf(&b, "%s:\n%-34s %-9s %-9s %-5s %5s %6s %6s %4s %13s\n", set, "case", "DELIVERED", "FOLLOWING", "file", "prod", "full", "sem", "fol", "chars")
		for _, r := range results {
			if r.set != set {
				continue
			}
			n++
			if r.delivered {
				delivered++
			}
			if r.deliveredFollowing {
				following++
			}
			if r.delivered && !r.deliveredFollowing {
				lost = append(lost, r.name)
			}
			if r.fileDelivered {
				files++
			}
			fmt.Fprintf(&b, "%-34s %-9t %-9t %-5t %5d %6d %6d %4d %6d->%-6d\n", r.name, r.delivered, r.deliveredFollowing,
				r.fileDelivered, r.prodRank, r.fullRank, r.semRank, r.followed, r.chars, r.charsFollowing)
		}
		fmt.Fprintf(&b, "%s: DELIVERED %d/%d, FOLLOWING %d/%d (gain %d), lost %v, file delivered %d/%d\n",
			set, delivered, n, following, n, following-delivered, lost, files, n)
	}
	t.Log(b.String())
	fmt.Println(b.String())
}

// chunkChars is the delivered context's size, in characters of code.
func chunkChars(cs []Chunk) int {
	n := 0
	for _, c := range cs {
		n += len(c.Content)
	}
	return n
}
