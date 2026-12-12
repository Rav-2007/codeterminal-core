package main

import (
	"encoding/json"
	"strings"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// ONE AUTO-APPROVE RULE FOR EVERY CLIENT (owner, 2026-12-07: option A).
//
// Auto-approve is the terminal's ctrl+space and VS Code's Auto mode: while it
// is on, the client answers a tool question itself instead of asking. Each
// client used to decide that on its own -- the terminal from the call's facts,
// VS Code by reading the command's text -- and they disagreed: `go test` ran
// unasked in one and was asked in the other, and the text reader could be led
// past its own checks ($(...), a script, a Makefile target). Two copies of one
// decision drift (the VS Code secret list, PR #155, is the lesson).
//
// Now the daemon decides, from what it knows about the call, and every
// question carries the answer (protocol.ApprovalExtras.Auto). A client whose
// auto-approve is on answers yes only where Asks is empty, and asks the person
// otherwise, saying why. A client that gets no verdict asks.
//
// THE RULE: auto-approve answers the project's own reading, searching and
// editing, and asks about anything that
//   - touches this project's instructions (MOCHIII.md): they are the user's;
//   - reads, or edits, a file outside the project;
//   - runs a command (run_command or sandbox_exec): a command can send any
//     file anywhere, and an injected one did, under auto-approve, in the
//     2026-11-30 red-team pass;
//   - runs in the project itself rather than its working copy;
//   - is not confined to the project (another program's tool, a launch);
// and about everything when the project is the home folder, or holds it.
// Mochiii's own web reads (web_search, web_fetch, the read-only github tool)
// are answered: the owner's decision of 2026-11-21 that the web never asks,
// which the terminal's config gives by "allow" and VS Code's Auto by this.
// It can only ask more than the call's policy does: a call the daemon refuses
// is refused before any question, and "allow" in the config skips the
// question altogether.

// Why auto-approve asks, in words for the person.
const (
	autoAsksInstructions = "it touches this project's instructions (" + protocol.InstructionsFile + ")"
	autoAsksHome         = "this project is your home folder, or holds it, so everything in it counts as the project"
	autoAsksOutsideRead  = "it reads outside this project"
	autoAsksOutsideEdit  = "it changes a file outside this project"
	autoAsksInPlace      = "it runs in the project itself, not a copy"
	autoAsksCommand      = "it runs a command, which can send your files anywhere"
	autoAsksUnconfined   = "it runs with access that is not confined to this project"
	autoAsksOtherTool    = "it is another program's tool, not one of Mochiii's own"
)

// webReads are Mochiii's own tools that read the web and change nothing.
var webReads = map[string]bool{"web_search": true, "web_fetch": true, "github": true}

// editToolPaths are the built-in tools that change a file, and the argument
// that names it.
var editToolPaths = map[string]string{"propose_edit": "path", "propose_ast_edit": "path", "rename_symbol": "path"}

// withAutoVerdict stamps a question with the rule's answer (agentloop.go).
func (s *Server) withAutoVerdict(req protocol.ToolApprovalRequest) protocol.ToolApprovalRequest {
	req.Auto = &protocol.AutoVerdict{Asks: s.autoAsks(req)}
	return req
}

// autoAsks is why auto-approve leaves this call to the person, "" when it may
// answer yes. The order only chooses which reason is said.
func (s *Server) autoAsks(req protocol.ToolApprovalRequest) string {
	switch {
	case namesInstructions(req.Arguments):
		return autoAsksInstructions
	case s.projectHoldsHome():
		return autoAsksHome
	case req.OutsidePath != "":
		return autoAsksOutsideRead
	case s.editsOutside(req):
		return autoAsksOutsideEdit
	case req.Server == mcp.BuiltinServerName && webReads[req.Tool] && !req.ExecutesCode:
		return ""
	case req.InPlace:
		return autoAsksInPlace
	case req.ExecutesCode:
		return autoAsksCommand
	case !req.Confined:
		return autoAsksUnconfined
	case req.Server != mcp.BuiltinServerName:
		return autoAsksOtherTool
	}
	return ""
}

// projectHoldsHome says the project is the home folder or above it, where
// "inside the project" means everything the user has. Unknown counts as yes.
func (s *Server) projectHoldsHome() bool {
	root, err := s.realWorkspaceRoot()
	if err != nil || root == "" {
		return true
	}
	home, ok := expandOutsidePath("~")
	if !ok {
		return true
	}
	return isWithin(root, resolveOutsidePath(home))
}

// editsOutside says a built-in edit names a file outside the project: a ~/ or
// absolute path that resolves past it. A relative path is the project's.
func (s *Server) editsOutside(req protocol.ToolApprovalRequest) bool {
	key, ok := editToolPaths[req.Tool]
	if req.Server != mcp.BuiltinServerName || !ok {
		return false
	}
	var args map[string]any
	if json.Unmarshal([]byte(req.Arguments), &args) != nil {
		return true // unreadable: not known to be inside
	}
	p, _ := args[key].(string)
	abs, isPath := expandOutsidePath(strings.TrimSpace(p))
	if !isPath {
		return false
	}
	// The links in the part that exists are followed: a new file's path is
	// judged by its folder, as editapply judges where an edit lands. A project
	// reached through a link (macOS's /var, Windows' short names) is still
	// itself.
	root, err := s.realWorkspaceRoot()
	return err != nil || !isWithin(root, existingPrefixReal(abs))
}

// namesInstructions says a call's arguments name MOCHIII.md anywhere: a path, a
// command, any value. Decoded first, so an escape cannot spell it past this.
func namesInstructions(arguments string) bool {
	var v any
	if err := json.Unmarshal([]byte(arguments), &v); err != nil {
		return strings.Contains(strings.ToLower(arguments), strings.ToLower(protocol.InstructionsFile))
	}
	return valueNamesInstructions(v)
}

func valueNamesInstructions(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.Contains(strings.ToLower(t), strings.ToLower(protocol.InstructionsFile))
	case []any:
		for _, x := range t {
			if valueNamesInstructions(x) {
				return true
			}
		}
	case map[string]any:
		for k, x := range t {
			if valueNamesInstructions(k) || valueNamesInstructions(x) {
				return true
			}
		}
	}
	return false
}
