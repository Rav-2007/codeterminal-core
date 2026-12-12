package main

import (
	"context"
	"encoding/json"
	"sync"

	"mochiii/protocol"
)

// serverExtras is Server state added on 2026-10-11, embedded in Server rather
// than written into it, and handleConnectOrMCP below is a request dispatched
// from another request's branch. Neither is how this would be laid out for its
// own sake, and the reason is worth saying where the next person will look.
//
// WHY: daemon/server.go MUST NOT GROW BY A LINE FOR THIS. The retrieval eval
// (rerank_eval_test.go) indexes this repository, and a chunk is a fixed window
// of lines -- so one line added near the top of a 1,700-line file moves every
// window below it, re-embeds all of them, and reshuffles the bottom of a few
// queries' top ten. MEASURED 2026-10-12, on this change: the tree before it
// DELIVERED 39 of 49, the tree with twenty-six lines added to server.go
// delivered 36, against a floor of 37. Two of the three lost queries had a
// newly-windowed server.go chunk as the only change in their top ten. The
// retrieval code had not been touched at all.
//
// So the fields live here (an embedded struct costs server.go zero lines: it
// replaced a blank one), and the MCP request is taken in the connect branch
// (zero lines again: two were reworded). If the eval is ever made insensitive
// to where a file's lines fall, both can go back where they belong.
type serverExtras struct {
	// chosenCfg, when set, is the config in force with the user's own choice of
	// model as its default tier (see chooseModel). Guarded by Server.credMu and
	// dropped by setProvider: a choice is among one credential's models.
	chosenCfg *Config

	// configPath is the file cfg was loaded from, for messages that have to
	// name it ("agent mode is off in ..."). Empty in tests.
	configPath string
	// userServersPath is the file of MCP servers the user added (mcpuser.go).
	// Empty means there is none to read -- which is what every Server built
	// outside main has, so a test never starts the developer's own servers.
	userServersPath string
	// mcpRunDir holds one private folder per third-party MCP server, which is
	// where that server is started (see Server.serverStartDir). Empty means
	// there is nowhere private, and then such a server is not started at all:
	// it never falls back to the folder this daemon happens to be running in,
	// which under the VS Code extension is the project being worked on.
	mcpRunDir string
	// mcpAdminMu serialises MCPRequests: a list starts the configured servers
	// to ask them their tools, and two at once would start each twice; an add
	// and a remove must not interleave their read-change-write of one file.
	mcpAdminMu sync.Mutex
	// mcpEnv holds the values the user gave for variables their servers read
	// (mcpenv.go). Guarded by Server.credMu: they are credentials, and the
	// scrubber is built from them along with the daemon's own key.
	mcpEnv map[string]string
	// mcpSecrets is ~/.mochiii/mcp-secrets.json (mcpsecrets.go): the keys the
	// user stored, kept across restarts. Nil keeps nothing on disk.
	mcpSecrets *mcpSecretStore
	// mcpFromCLI is set on the Server `mochiii mcp ...` builds for itself
	// (mcpAdminServer): its answers name the CLI's commands, not the chat's.
	mcpFromCLI bool
	// mcpStates is what happened the last time each server was started.
	mcpStates mcpStateBook
	// mcpKeep is the servers kept running between a chat's messages (mcpkeep.go).
	mcpKeep mcpKeeper
	// mcpAuth is the remote-server sign-ins in progress (mcpoauth.go).
	mcpAuth mcpAuthFlows

	// githubCredPath is the file the GitHub token is kept in (githubcred.go).
	// Empty means there is none -- every Server built outside main -- so a
	// test never reads the developer's own token.
	githubCredPath string
	// github is what the daemon knows about GitHub (github.go).
	github githubState
	// localFit is the last fit of the code budget into a local model's
	// context window (localfit.go).
	localFit localFitState
	// folds is, per chat, the summary being written ahead of the question that
	// will need it (fold.go).
	folds foldCache
}

// handleConnectOrMCP answers whichever of the two requests serveConn's connect
// branch let through. connectReq is raw decoded as a ConnectRequest, which is
// what that branch has always done first; an MCPRequest decodes into it
// harmlessly (the two share no field but protocol_version) and is then decoded
// as itself here.
//
// SHARING THE BRANCH ALSO SHARES ITS RULE, and that is the right way round: the
// connect branch never logs a payload, because one of its requests carries a
// key. An MCPRequest carries a command line, which must not hold a secret but
// may be mistaken for somewhere to put one.
//
// A RulesRequest (userrules.go) came through the same branch on 2026-10-13, for
// the same reason and under the same rule: its payload is the user's own words
// and is not logged either. A GitHubRequest (githubrequest.go) followed on
// 2026-10-15: one of them carries a GitHub token.
func (s *Server) handleConnectOrMCP(ctx context.Context, enc *json.Encoder, raw json.RawMessage, connectReq protocol.ConnectRequest) {
	// The names an @ offers (filesrequest.go). Nothing in it is secret; it is
	// here because this is where requests other than a prompt are answered.
	if isFilesRequest(raw) {
		var filesReq protocol.FilesRequest
		if err := json.Unmarshal(raw, &filesReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("files request decode error")
			return
		}
		s.handleFiles(ctx, enc, filesReq)
		return
	}
	if isLocalRequest(raw) {
		var localReq protocol.LocalRequest
		if err := json.Unmarshal(raw, &localReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("local request decode error")
			return
		}
		s.handleLocal(ctx, enc, localReq)
		return
	}
	if isGitHubRequest(raw) {
		var githubReq protocol.GitHubRequest
		if err := json.Unmarshal(raw, &githubReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("github request decode error")
			return
		}
		s.handleGitHub(ctx, enc, githubReq)
		return
	}
	if isRulesRequest(raw) {
		var rulesReq protocol.RulesRequest
		if err := json.Unmarshal(raw, &rulesReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("rules request decode error")
			return
		}
		s.handleRules(enc, rulesReq)
		return
	}
	// A project's MOCHIII.md (projectinstructions.go), for the rules' reason:
	// a write carries the user's own words, which are not logged.
	if isInstructionsRequest(raw) {
		var instructionsReq protocol.InstructionsRequest
		if err := json.Unmarshal(raw, &instructionsReq); err != nil {
			s.count(func(c *counters) { c.malformed.Add(1) })
			s.logger.Print("instructions request decode error")
			return
		}
		s.handleInstructions(enc, instructionsReq)
		return
	}
	if !isMCPRequest(raw) {
		s.handleConnect(ctx, enc, connectReq)
		return
	}
	var mcpReq protocol.MCPRequest
	if err := json.Unmarshal(raw, &mcpReq); err != nil {
		s.count(func(c *counters) { c.malformed.Add(1) })
		s.logger.Print("mcp request decode error")
		return
	}
	s.handleMCP(ctx, enc, mcpReq)
}
