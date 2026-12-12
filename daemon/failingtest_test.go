package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// followFailingTests on a small package written for the test: what it follows,
// in what order, and what it leaves alone.

const followCalc = `package calc

import "strings"

// Sum is what the test calls.
func Sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t = add(t, x)
	}
	return clamp(t) + strings.Count("", "")
}

func add(a, b int) int { return a + b }

func clamp(n int) int {
	if n > 100 {
		return 100
	}
	return n
}

type acc struct{ n int }

func (a *acc) Push(x int) { a.n = add(a.n, x) }

func unrelated() int { return 7 }
`

const followOther = `package calc

func Mean(xs []int) int { return Sum(xs) / len(xs) }

func elsewhere() int { return farAway() }

func farAway() int { return 1 }

type other struct{}

func (other) Close() error { return nil }

type second struct{}

func (second) Close() error { return nil }
`

const followTest = `package calc

import "testing"

func TestSum(t *testing.T) {
	var a acc
	a.Push(1)
	if got := mean3(); got != 2 {
		t.Errorf("got %d", got)
	}
	var o other
	_ = o.Close()
}

func mean3() int { return Mean([]int{1, 2, 3}) }
`

func followWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "calc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"calc.go": followCalc, "other.go": followOther, "calc_test.go": followTest} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func followedNames(chunks []Chunk) []string {
	var out []string
	for _, c := range chunks {
		head, _, _ := strings.Cut(c.Content, "{") // the signature
		out = append(out, c.FilePath+" "+strings.TrimSpace(head))
	}
	return out
}

// Neuter checks: drop the look-through of test helpers (Mean and its callees
// go); drop hop 2 (add, clamp go); match methods by name without the
// one-declaration rule (Close comes in).
func TestFollowingAFailingTestsCalls(t *testing.T) {
	root := followWorkspace(t)
	refs := resolveRefs("--- FAIL: TestSum (0.00s)\n    calc_test.go:9: got 3\nFAIL\n", root, nil)
	if len(refs) != 1 || refs[0].RelPath != "calc/calc_test.go" {
		t.Fatalf("the reference resolved to %+v", refs)
	}
	got := strings.Join(followedNames(followFailingTests(refs, root)), "\n")
	want := strings.Join([]string{
		// hop 1, in call order: the method Push, then through the helper mean3 to Mean
		"calc/calc.go func (a *acc) Push(x int)",
		"calc/other.go func Mean(xs []int) int",
		// hop 2: what those call in their own files
		"calc/calc.go func add(a, b int) int",
	}, "\n")
	if got != want {
		t.Errorf("followed:\n%s\nwant:\n%s", got, want)
	}
	for _, never := range []string{"unrelated", "farAway", "Close", "mean3", "TestSum"} {
		if strings.Contains(got, never) {
			t.Errorf("followed %s", never)
		}
	}
}

// Sum is reached at hop 2 only from a file it is declared in: Mean (other.go)
// calls Sum (calc.go), a different file, so Sum is not delivered; clamp is
// reached only through Sum. Asking about Sum's own test reaches all of it.
func TestFollowingStopsAtTheSameFileAtHopTwo(t *testing.T) {
	root := followWorkspace(t)
	extra := "package calc\n\nimport \"testing\"\n\nfunc TestSumDirect(t *testing.T) {\n\tif Sum([]int{1}) != 1 {\n\t\tt.Fatal(\"no\")\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(root, "calc", "direct_test.go"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	refs := resolveRefs("direct_test.go:7: no\n", root, nil)
	got := strings.Join(followedNames(followFailingTests(refs, root)), "\n")
	for _, want := range []string{"func Sum(", "func add(", "func clamp("} {
		if !strings.Contains(got, want) {
			t.Errorf("did not follow to %s:\n%s", want, got)
		}
	}
}

func TestFollowingNeedsATestReference(t *testing.T) {
	root := followWorkspace(t)
	if got := followFailingTests(resolveRefs("calc.go:10: something", root, nil), root); len(got) != 0 {
		t.Errorf("a reference into a non-test file was followed: %v", followedNames(got))
	}
	if got := directSpansFollowingTests("why does Sum clamp at 100?", root, nil); len(got) != 0 {
		t.Errorf("a question with no reference got %d span(s)", len(got))
	}
}

// Neuter check: drop the character cap.
func TestFollowingIsBounded(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pad   func(i int) int // characters of padding in function i
		count int             // declarations expected
	}{
		{"the characters bind", func(int) int { return 2500 }, maxFollowedChars / 2540},
		{"the count binds", func(int) int { return 10 }, maxFollowedDecls},
		{"one too big is skipped, the next taken", func(i int) int {
			if i == 0 {
				return maxFollowedChars + 1
			}
			return 10
		}, maxFollowedDecls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "big")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			var src, calls strings.Builder
			src.WriteString("package big\n\n")
			for i := 0; i < 20; i++ {
				name := "f" + string(rune('a'+i))
				src.WriteString("func " + name + "() int {\n\treturn 1 // " + strings.Repeat("x", tc.pad(i)) + "\n}\n\n")
				calls.WriteString("\t_ = " + name + "()\n")
			}
			if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(src.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			test := "package big\n\nimport \"testing\"\n\nfunc TestBig(t *testing.T) {\n" + calls.String() + "\tt.Fatal(\"x\")\n}\n"
			if err := os.WriteFile(filepath.Join(dir, "big_test.go"), []byte(test), 0o644); err != nil {
				t.Fatal(err)
			}
			got := followFailingTests(resolveRefs("big_test.go:26: x", root, nil), root)
			total := 0
			for _, c := range got {
				total += len(c.Content)
			}
			if len(got) != tc.count || total > maxFollowedChars {
				t.Errorf("%d declarations (want %d), %d chars; the bounds are %d and %d: %v",
					len(got), tc.count, total, maxFollowedDecls, maxFollowedChars, followedNames(got))
			}
		})
	}
}

// The step is wired where the pre-registration put it: gatherContext's direct
// spans, before any similarity hit, with no index needed.
func TestGatherContextFollowsAFailingTestsCalls(t *testing.T) {
	root := followWorkspace(t)
	s := &Server{
		logger:                  discardLogger(),
		retrievalDisabledReason: "no index found at /nonexistent",
		retrievalTopK:           defaultK,
		contextBudgetChars:      1 << 20,
		workspace:               root,
		cfg:                     &Config{},
	}
	out := s.gatherContext(context.Background(), "--- FAIL: TestSum (0.00s)\n    calc_test.go:9: got 3\nFAIL\n")
	if out.Skipped {
		t.Fatalf("skipped: %s", out.Reason)
	}
	var files []string
	joined := ""
	for _, c := range out.Chunks {
		files = append(files, c.ID)
		joined += c.Content
	}
	for _, want := range []string{"func (a *acc) Push(", "func Mean(", "func add("} {
		if !strings.Contains(joined, want) {
			t.Errorf("the context lacks %s; it holds %v", want, files)
		}
	}
}

// The reference cap stays 3 whatever is followed; followed declarations are
// not counted in it; a span merged from both counts as a reference; and all of
// them together leave one of k to similarity.
func TestFollowedSpansAreCappedApartFromReferences(t *testing.T) {
	span := func(file string, from, to int, followed bool) Chunk {
		var b strings.Builder
		for i := from; i <= to; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		return Chunk{ID: fmt.Sprintf("%s:%d-%d", file, from, to), FilePath: file, StartLine: from, EndLine: to,
			Content: strings.TrimSuffix(b.String(), "\n"), Followed: followed}
	}
	direct := []Chunk{
		span("a.go", 1, 5, false), span("b.go", 1, 5, false), span("c.go", 1, 5, false), span("d.go", 1, 5, false),
		span("e.go", 1, 5, true), span("f.go", 1, 5, true),
		span("a.go", 6, 9, true), // touches a reference: merged into it, and counted as one
	}
	got := directSpansFor(direct, 10)
	if ids := chunkIDs(got); strings.Join(ids, " ") != "a.go:1-9 b.go:1-5 c.go:1-5 e.go:1-5 f.go:1-5" {
		t.Errorf("spans = %v", ids)
	}
	if again := chunkIDs(directSpansFor(got, 10)); strings.Join(again, " ") != strings.Join(chunkIDs(got), " ") {
		t.Errorf("not idempotent: %v", again)
	}
	if got := directSpansFor(direct, 4); len(got) != 3 {
		t.Errorf("k=4 kept %d direct spans, want 3 (one left for similarity)", len(got))
	}
}

// Confinement: the step reads the package as fileref.go would read a file. A
// symlinked file (here pointing outside the workspace) and a gitignored file
// are never parsed, so what they declare is never delivered, even when the
// failing test calls it.
func TestFollowingReadsNoSymlinkAndNoIgnoredFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "calc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "leak.go")
	files := map[string]string{
		outside:                            "package calc\n\nfunc Leaked() int { return 1 }\n",
		filepath.Join(dir, "ignored.go"):   "package calc\n\nfunc Ignored() int { return 2 }\n",
		filepath.Join(dir, "shown.go"):     "package calc\n\nfunc Shown() int { return 3 }\n",
		filepath.Join(dir, "leak_test.go"): "package calc\n\nimport \"testing\"\n\nfunc TestLeak(t *testing.T) {\n\tif Leaked()+Ignored()+Shown() != 0 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n",
		filepath.Join(root, ".gitignore"):  "calc/ignored.go\n",
	}
	for p, src := range files {
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak.go")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	got := strings.Join(followedNames(followFailingTests(resolveRefs("--- FAIL: TestLeak\n    leak_test.go:7: x\n", root, nil), root)), "\n")
	if !strings.Contains(got, "func Shown()") {
		t.Fatalf("the plain file was not followed, so this proves nothing: %q", got)
	}
	for _, never := range []string{"Leaked", "Ignored"} {
		if strings.Contains(got, never) {
			t.Errorf("followed %s:\n%s", never, got)
		}
	}
}

// A call through an imported package is that package's, even when this package
// declares exactly one method of the same name; and a file the build leaves out
// here (a //go:build ignore file, sorted first) is not where a function is.
func TestFollowingSkipsImportsAndFilesTheBuildLeavesOut(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "calc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"a_ignored.go": "//go:build ignore\n\npackage calc\n\nfunc Pick() int { return 0 /* left out */ }\n",
		"pick.go":      "package calc\n\nfunc Pick() int { return 1 /* built */ }\n\ntype joiner struct{}\n\nfunc (joiner) Join(a []string, sep string) string { return \"\" }\n",
		"pick_test.go": "package calc\n\nimport (\n\t\"strings\"\n\t\"testing\"\n)\n\nfunc TestPick(t *testing.T) {\n\tif Pick() != 2 || strings.Join(nil, \"\") != \"\" {\n\t\tt.Fatal(\"x\")\n\t}\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := followFailingTests(resolveRefs("--- FAIL: TestPick\n    pick_test.go:10: x\n", root, nil), root)
	names := strings.Join(followedNames(got), "\n")
	if len(got) != 1 || !strings.Contains(got[0].Content, "built") {
		t.Errorf("want only the built Pick, got:\n%s", names)
	}
}

// Helpers are looked through once: a helper's helper is a _test.go declaration,
// so it is neither delivered nor looked through; what it alone calls stays out.
func TestFollowingLooksThroughOneHelperOnly(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "calc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"calc.go":      "package calc\n\nfunc Near() int { return 1 }\n\nfunc Deep() int { return 2 }\n",
		"calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestNear(t *testing.T) {\n\tif outer() != 0 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n\nfunc outer() int { return Near() + inner() }\n\nfunc inner() int { return Deep() }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(followedNames(followFailingTests(resolveRefs("--- FAIL: TestNear\n    calc_test.go:7: x\n", root, nil), root)), "\n")
	if got != "calc/calc.go func Near() int" {
		t.Errorf("followed:\n%s\nwant only Near", got)
	}
}
