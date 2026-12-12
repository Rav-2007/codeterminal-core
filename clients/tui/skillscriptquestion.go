package tui

import (
	"encoding/json"
	"strings"

	"mochiii/protocol"
)

// approvalQuestion is the one line the user is asked: what will happen, in
// words, with the model's own argument text shown in full. A skill's script
// is said as one (daemon/skillscript.go); every other call as
// toolApprovalQuestion says it (chat.go).
func approvalQuestion(req protocol.ToolApprovalRequest) string {
	if q := skillScriptQuestion(req); q != "" {
		return q
	}
	return toolApprovalQuestion(req)
}

// skillScriptQuestion is run_skill_script's question, or "" when the call is
// not one or carries anything beyond its own fields -- then the whole of its
// arguments is shown, as for any other call.
func skillScriptQuestion(req protocol.ToolApprovalRequest) string {
	if req.Tool != "run_skill_script" || (req.Server != "" && req.Server != "builtin") {
		return ""
	}
	var args struct {
		Skill   string   `json:"skill"`
		Script  string   `json:"script"`
		Args    []string `json:"args"`
		Timeout int      `json:"timeout_seconds"`
	}
	dec := json.NewDecoder(strings.NewReader(req.Arguments))
	dec.DisallowUnknownFields()
	if dec.Decode(&args) != nil || args.Skill == "" || args.Script == "" {
		return ""
	}
	where := "in a sandbox without network"
	if !req.Confined {
		where = "NOT in a sandbox"
	}
	q := "Run the skill " + oneLine(sanitizeText(args.Skill)) + "'s script " + oneLine(sanitizeText(args.Script)) +
		" (" + where + ")"
	if len(args.Args) > 0 {
		shown := make([]string, len(args.Args))
		for i, a := range args.Args {
			shown[i] = oneLine(sanitizeText(a))
		}
		q += " with: " + strings.Join(shown, " ")
	}
	return q + " ?"
}
