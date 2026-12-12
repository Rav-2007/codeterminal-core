package tui

import (
	"strings"
	"testing"

	"mochiii/protocol"
)

// A SKILL'S SCRIPT IS ASKED ABOUT AS ONE, with its arguments in full on one
// line; a call with anything else in it is shown whole, like any other.
//
// Neuter check: drop DisallowUnknownFields.
func TestASkillScriptIsAskedAboutAsOne(t *testing.T) {
	req := protocol.ToolApprovalRequest{Server: "builtin", Tool: "run_skill_script", Confined: true,
		Arguments: `{"skill":"seal","script":"scripts/seal.py","args":["gateway/staging.conf","--strict"]}`}
	if q := approvalQuestion(req); q != "Run the skill seal's script scripts/seal.py (in a sandbox without network) with: gateway/staging.conf --strict ?" {
		t.Errorf("question: %q", q)
	}
	req.Arguments = `{"skill":"seal","script":"scripts/seal.py","env":{"X":"1"}}`
	if q := approvalQuestion(req); strings.HasPrefix(q, "Run the skill") || !strings.Contains(q, "env") {
		t.Errorf("a call with more in it was not shown whole: %q", q)
	}
	req.Arguments = `{"skill":"seal","script":"a.py","args":["x\n\n\n; rm -rf ~"]}`
	if q := approvalQuestion(req); strings.Contains(q, "\n") || !strings.Contains(q, "rm -rf ~") {
		t.Errorf("an argument was hidden or broke the line: %q", q)
	}
}
