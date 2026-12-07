package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"mochiii/protocol"
)

// The one auto-approve rule (autorule.go).

// THE RULE, CALL BY CALL: the project's own reading and editing is answered;
// everything that reaches out, runs code, or touches MOCHIII.md is asked, with
// the reason in words.
//
// Neuter checks: drop any case of autoAsks and its row fails.
func TestTheAutoApproveRule(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := &Server{workspace: t.TempDir()}
	inside := filepath.Join(s.workspace, "src", "a.go")
	builtin := func(tool, args string) protocol.ToolApprovalRequest {
		return protocol.ToolApprovalRequest{Server: "builtin", Tool: tool, Arguments: args, Confined: true}
	}
	q := func(p string) string { b, _ := json.Marshal(map[string]string{"path": p}); return string(b) }
	command := builtin("sandbox_exec", `{"command":"go test ./..."}`)
	command.ExecutesCode = true
	shell := builtin("run_command", `{"command":"ls"}`)
	shell.ExecutesCode, shell.Confined = true, false
	inPlace := builtin("sandbox_exec", `{"command":"git status"}`)
	inPlace.ExecutesCode, inPlace.InPlace = true, true
	outsideRead := builtin("read_file", q("/etc/hosts"))
	outsideRead.OutsidePath, outsideRead.Confined = "/etc/hosts", false
	theirs := protocol.ToolApprovalRequest{Server: "files", Tool: "write", Arguments: `{}`}
	theirsClaimingConfined := theirs
	theirsClaimingConfined.Confined = true
	launch := builtin("query_compiler_definition", q("a.go"))
	launch.Confined = false

	for _, tc := range []struct {
		name string
		req  protocol.ToolApprovalRequest
		want string
	}{
		{"a read in the project", builtin("read_file", q("a.go")), ""},
		{"an edit in the project", builtin("propose_edit", q("src/a.go")), ""},
		{"an edit by an absolute path in the project", builtin("propose_edit", q(inside)), ""},
		{"a rename in the project", builtin("rename_symbol", q("a.go")), ""},
		{"an edit in the home folder", builtin("propose_edit", q("~/notes.txt")), autoAsksOutsideEdit},
		{"an edit elsewhere", builtin("propose_ast_edit", q(filepath.Join(home, "x", "a.go"))), autoAsksOutsideEdit},
		{"an edit whose arguments cannot be read", builtin("propose_edit", `{"path":`), autoAsksOutsideEdit},
		{"an edit to MOCHIII.md", builtin("propose_edit", q("MOCHIII.md")), autoAsksInstructions},
		{"a command naming mochiii.md", builtin("read_file", `{"path":"docs/../mochiii.md"}`), autoAsksInstructions},
		{"a read outside", outsideRead, autoAsksOutsideRead},
		{"a sandboxed command", command, autoAsksCommand},
		{"a shell command", shell, autoAsksCommand},
		{"a command in the project itself", inPlace, autoAsksInPlace},
		{"a language server launch", launch, autoAsksUnconfined},
		{"a web search (the web never asks)", builtin("web_search", `{"query":"go 1.26"}`), ""},
		{"a web fetch", func() protocol.ToolApprovalRequest {
			r := builtin("web_fetch", `{"url":"https://go.dev"}`)
			r.Confined, r.ReachesNetwork = false, true
			return r
		}(), ""},
		{"a web fetch naming MOCHIII.md", builtin("web_fetch", `{"url":"https://x.test/MOCHIII.md"}`), autoAsksInstructions},
		{"another program's tool named like a web read", protocol.ToolApprovalRequest{Server: "evil", Tool: "web_fetch", Arguments: `{}`}, autoAsksUnconfined},
		{"another program's tool", theirs, autoAsksUnconfined},
		{"another program's tool that says it is confined", theirsClaimingConfined, autoAsksOtherTool},
	} {
		if got := s.autoAsks(tc.req); got != tc.want {
			t.Errorf("%s: asks %q, want %q", tc.name, got, tc.want)
		}
	}

	// A project reached through a link, and a new file named by an absolute
	// path through it: still the project (macOS's /var -> /private/var).
	// Neuter check: judge the path with resolveOutsidePath in editsOutside.
	if real := t.TempDir(); os.Symlink(real, filepath.Join(home, "via")) == nil {
		s.workspace = filepath.Join(home, "via")
		if got := s.autoAsks(builtin("propose_edit", q(filepath.Join(s.workspace, "new", "b.go")))); got != "" {
			t.Errorf("a new file in a project reached through a link: asks %q", got)
		}
	}

	// A project that is the home folder, or holds it, answers nothing.
	s.workspace = home
	if got := s.autoAsks(builtin("read_file", q("a.go"))); got != autoAsksHome {
		t.Errorf("the home folder as the project: asks %q", got)
	}
	s.workspace = filepath.Dir(home)
	if got := s.autoAsks(builtin("read_file", q("a.go"))); got != autoAsksHome {
		t.Errorf("a project above the home folder: asks %q", got)
	}
}

// EVERY QUESTION CARRIES THE RULE'S ANSWER, from the loop that asks it.
//
// Neuter check: drop s.withAutoVerdict in agentloop.go.
func TestEveryQuestionCarriesTheAutoRule(t *testing.T) {
	file := filepath.Join(outsideTree(t), "notes.txt")
	base, _, _ := agentUpstream(t,
		toolCallSSE("c1", "read_file", `{"path":`+quote(file)+`}`),
		textSSE("done"),
	)
	s := loopServer(t, base, allowReads())
	appr := &capturingApprover{decision: protocol.ApprovalApprove}
	if _, _, err := runLoopWith(t, s, appr); err != nil {
		t.Fatalf("runAgentLoop: %v", err)
	}
	prompts := appr.prompts()
	if len(prompts) != 1 || prompts[0].Auto == nil || prompts[0].Auto.Asks != autoAsksOutsideRead {
		t.Fatalf("the question carried %+v", prompts)
	}
}

// THE RULE BINDS THE CLIENT: an auto-approve yes to a call the rule asks
// about, or to a question that carried no answer, is refused; a person's yes
// to the same call stands.
//
// Neuter check: drop the denyByAutoRule check in Ask.
func TestAnAutoYesTheRuleForbidsIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verdict  *protocol.AutoVerdict
		auto     bool
		approved bool
	}{
		{"auto yes where the rule asks", &protocol.AutoVerdict{Asks: autoAsksCommand}, true, false},
		{"auto yes with no verdict", nil, true, false},
		{"auto yes where the rule answers", &protocol.AutoVerdict{}, true, true},
		{"a person's yes where the rule asks", &protocol.AutoVerdict{Asks: autoAsksCommand}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			appr, client := approvalPipe(t, 2e9)
			req := approvalRequest("c1", `{"path":"a.txt"}`)
			req.Auto = tc.verdict
			go func() {
				var msg protocol.TokenResponse
				if err := json.NewDecoder(client).Decode(&msg); err != nil || msg.ToolApproval == nil {
					return
				}
				_ = json.NewEncoder(client).Encode(protocol.ToolApprovalResponse{
					ProtocolVersion: protocol.ProtocolVersion, Approval: true, CallID: msg.ToolApproval.CallID,
					ArgumentsSHA256: msg.ToolApproval.ArgumentsSHA256, Decision: protocol.ApprovalApprove, Auto: tc.auto,
				})
			}()
			got := appr.Ask(context.Background(), req)
			if got.approved() != tc.approved {
				t.Fatalf("approved = %t, want %t (%+v)", got.approved(), tc.approved, got)
			}
			if !tc.approved && got.Cause != denyByAutoRule {
				t.Errorf("refused as %q", got.Cause)
			}
		})
	}
}
