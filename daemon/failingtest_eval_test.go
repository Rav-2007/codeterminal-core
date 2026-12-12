//go:build eval

package main

import (
	"path/filepath"
	"testing"
)

// TestNoLocateQuestionFollowsAFailingTest is H7's fourth bar
// (docs/RETRIEVAL_EVAL_TREND.md, 2026-12-12): following a failing test's calls
// must start only on a reference into a _test.go file, never on a question of
// the locate eval (TestRerankEvalRetrievalRanking). That eval delivers with no
// direct spans at all, so its own count cannot show the step; this does, by
// running every one of its questions through the step against this checkout.
func TestNoLocateQuestionFollowsAFailingTest(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	started := 0
	for i, q := range rerankEvalQueries {
		if got := followFailingTests(resolveRefs(q.query, root, nil), root); len(got) > 0 {
			started++
			t.Errorf("locate question %d starts the step (%d declarations): %q", i, len(got), truncateEval(q.query, 120))
		}
	}
	t.Logf("%d of %d locate questions start the step", started, len(rerankEvalQueries))
}
