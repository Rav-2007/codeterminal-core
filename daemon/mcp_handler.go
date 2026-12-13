package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// The daemon side of `/mcp-server`: say what tools THIS daemon offers, and take
// or drop a server the user adds.
//
// WHY THE DAEMON ANSWERS AND NOT A SECOND COPY OF ITSELF (FOUND 2026-10-11). The
// terminal client used to answer /mcp-server by running `mochiii-daemon mcp
// list` as a new process. That process loaded a config for itself -- the one
// beside the binary, else ./models.json -- which need not be the one the
// running daemon was started with. Under run-tui.sh it was not: the daemon ran
// models.agent.json with its tools on, the second copy read ./models.json, and
// the user was told "Agent mode is OFF". The owner's report was "MCP is not
// working in the CLI"; what was not working was the question.
//
// The only process that knows what this daemon offers is this daemon, so it is
// asked, over the socket it already serves.

// isMCPRequest recognises the request by its discriminator, like every other
// typed request on this socket.
func isMCPRequest(raw json.RawMessage) bool {
	fields, ok := requestFields(raw)
	if !ok {
		return false
	}
	return hasBoolKey(fields, "mcp")
}

// mcpListGrace is added to the configured connect timeout to bound a whole
// list: every server gets its handshake, and then there is this long to ask
// them all what they offer.
const mcpListGrace = 15 * time.Second

// handleMCP answers an MCPRequest.
func (s *Server) handleMCP(ctx context.Context, enc *json.Encoder, req protocol.MCPRequest) {
	resp := s.mcpResult(ctx, req)
	resp.ProtocolVersion = protocol.ProtocolVersion
	if err := enc.Encode(resp); err != nil {
		s.logger.Printf("mcp response encode error: %v", err)
	}
}

// mcpResult is the whole decision, apart from the encoding, so each branch is
// testable without a socket.
func (s *Server) mcpResult(ctx context.Context, req protocol.MCPRequest) protocol.MCPResponse {
	if s.cfg == nil {
		return protocol.MCPResponse{Error: "this daemon has no configuration loaded"}
	}
	// A sign-in's waits never hold the admin lock: they wait on a browser, and
	// every other MCP request -- the sidebar's refresh included -- would wait
	// behind them (mcpoauth.go).
	switch req.Action {
	case protocol.MCPActionAuthWait:
		return s.mcpAuthWait(req)
	case protocol.MCPActionAuthComplete:
		return s.mcpAuthComplete(req)
	case protocol.MCPActionAuthCancel:
		return s.mcpAuthCancel(req)
	}

	s.mcpAdminMu.Lock()
	defer s.mcpAdminMu.Unlock()
	s.refreshMCPSecrets()

	// A server changed, paused or removed: its last start no longer describes it.
	// Forgotten BEFORE the action, not after it: an update or an enable starts
	// the server once to say what it offers (tryStoredServer), and that start
	// IS what describes it now. Forgetting it afterwards (a defer, until
	// 2026-11-09) made the list say "Not started" right under a toast saying
	// "It started and offers 3 tool(s)" (UI report, 2026-11-08).
	switch req.Action {
	case protocol.MCPActionUpdate, protocol.MCPActionEnable, protocol.MCPActionDisable, protocol.MCPActionRemove:
		s.mcpStates.forget(strings.TrimSpace(req.Name))
		s.stopKept(req.Name, "the user ran /mcp-server "+req.Action+" on it") // its block or its place changed (mcpkeep.go)
	}

	switch req.Action {
	case "", protocol.MCPActionList:
		return s.mcpList(ctx)
	case protocol.MCPActionServers:
		cfg, problems := s.agentConfig()
		return protocol.MCPResponse{Ok: true, AgentMode: cfg.MCP.Enabled, Servers: s.serverInfos(cfg), Notes: problems}
	case protocol.MCPActionTools:
		return s.mcpTools(ctx)
	case protocol.MCPActionAdd:
		return s.mcpStore(ctx, req, false)
	case protocol.MCPActionUpdate:
		return s.mcpStore(ctx, req, true)
	case protocol.MCPActionRemove:
		return s.mcpRemove(req)
	case protocol.MCPActionEnable:
		return s.mcpSetDisabled(ctx, req, false)
	case protocol.MCPActionDisable:
		return s.mcpSetDisabled(ctx, req, true)
	case protocol.MCPActionSetEnv:
		return s.mcpSetEnv(req)
	case protocol.MCPActionCheck:
		return s.mcpCheck(ctx, req)
	case protocol.MCPActionGet:
		return s.mcpGet(req)
	case protocol.MCPActionAddJSON:
		return s.mcpAddJSON(ctx, req)
	case protocol.MCPActionAuthStart:
		return s.mcpAuthStart(req)
	case protocol.MCPActionSignOut:
		return s.mcpSignOut(req)
	case protocol.MCPActionApprove:
		return s.mcpApprove(req, protocol.MCPApprovalApproved)
	case protocol.MCPActionReject:
		return s.mcpApprove(req, protocol.MCPApprovalRejected)
	case protocol.MCPActionKeep, protocol.MCPActionKeepOff:
		return s.mcpKeepAction(req, req.Action == protocol.MCPActionKeep)
	}
	return protocol.MCPResponse{Error: fmt.Sprintf("unknown mcp action %q; the actions are %s", truncateForClient(req.Action, 32),
		strings.Join([]string{protocol.MCPActionList, protocol.MCPActionServers, protocol.MCPActionTools, protocol.MCPActionAdd,
			protocol.MCPActionUpdate, protocol.MCPActionRemove, protocol.MCPActionEnable, protocol.MCPActionDisable,
			protocol.MCPActionSetEnv, protocol.MCPActionCheck, protocol.MCPActionGet, protocol.MCPActionAddJSON,
			protocol.MCPActionKeep, protocol.MCPActionKeepOff}, ", "))}
}

// mcpList reports the tools this daemon would offer the model on its next
// agent turn, in the words `mochiii-daemon mcp list` uses (writeToolReport).
//
// IT STARTS THE CONFIGURED SERVERS TO ASK THEM, exactly as an agent turn does
// and as `mcp list` always has: a tool list read from a config file would be a
// list of what was hoped for. They are shut down again before this returns.
func (s *Server) mcpList(ctx context.Context) protocol.MCPResponse {
	cfg, problems := s.agentConfig()
	resp := protocol.MCPResponse{
		Ok: true, AgentMode: cfg.MCP.Enabled,
		Servers: s.serverInfos(cfg), Notes: problems,
	}

	var report strings.Builder
	fmt.Fprintf(&report, "This daemon's config: %s\n", s.configPathOrDefault())
	if !cfg.MCP.Enabled {
		report.WriteString(agentModeOffReport(s.configPathOrDefault()))
		if n := len(resp.Servers); n > 0 {
			fmt.Fprintf(&report, "%d MCP server(s) are configured and will not run until agent mode is on.\n", n)
		}
		resp.Report = report.String()
		return resp
	}

	lctx, cancel := context.WithTimeout(ctx, listDeadline(cfg))
	defer cancel()
	registry, connectErrs := s.buildRegistry(lctx, s.logger, &proposalSink{}, "")
	defer func() {
		if err := registry.Close(); err != nil {
			s.logger.Printf("shutting down MCP servers after a list: %v", err)
		}
	}()
	report.WriteString("\n")
	_, _ = registry.Advertised(lctx)
	s.mcpStates.listed(registry.Listed())
	resp.Servers = s.serverInfos(cfg)
	writeServerStatus(&report, resp.Servers)
	if err := writeToolReport(lctx, &report, &report, cfg, s.configPathOrDefault(), registry, connectErrs); err != nil {
		return protocol.MCPResponse{Error: "listing the tools: " + err.Error()}
	}
	resp.Report = report.String()
	return resp
}

// mcpTools reports this daemon's own tools and the policy on each, for a
// client that shows them (the VS Code Customize page). Unlike mcpList it
// STARTS NOTHING: the registry holds only the built-ins, and a third-party
// server's tools are left to mcpList, which has to start the server to ask.
func (s *Server) mcpTools(ctx context.Context) protocol.MCPResponse {
	cfg, problems := s.agentConfig()
	resp := protocol.MCPResponse{Ok: true, AgentMode: cfg.MCP.Enabled, Servers: s.serverInfos(cfg), Notes: problems}
	if !cfg.MCP.Enabled {
		resp.Notes = append(resp.Notes, "agent mode is off in "+s.configPathOrDefault()+", so none of these is offered to the model")
	}
	registry := s.builtinRegistry(cfg, s.logger, &proposalSink{}, "")
	defer func() { _ = registry.Close() }()
	tools, _ := registry.Advertised(ctx)
	for _, tool := range tools {
		_, policy, err := registry.Lookup(ctx, tool.QualifiedName())
		if err != nil {
			policy = mcp.PolicyDeny
		}
		resp.Tools = append(resp.Tools, protocol.MCPToolInfo{
			Name: tool.QualifiedName(), Lane: tool.Lane, Confined: confinedLabel(tool),
			Policy: string(policy), Description: firstLine(tool.Description),
		})
	}
	if dropped := registry.Dropped(); len(dropped) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d tool(s) are not offered because mcp.budget.max_advertised_tools is %d: %s",
			len(dropped), cfg.MCP.Budget.resolvedMaxAdvertisedTools(), strings.Join(dropped, ", ")))
	}
	return resp
}

// serverInfos lists the third-party servers configured, config file's first,
// each marked with where it came from.
func (s *Server) serverInfos(cfg *Config) []protocol.MCPServerInfo {
	var out []protocol.MCPServerInfo
	for _, name := range sortedServerNames(cfg.MCP.Servers) {
		srv := cfg.MCP.Servers[name]
		source := protocol.MCPSourceUser
		if _, fromConfig := s.cfg.MCP.Servers[name]; fromConfig {
			source = protocol.MCPSourceConfig
		} else if srv.project != "" {
			source = protocol.MCPSourceProject
		}
		state := s.mcpStates.get(name)
		if state.state == "" && !srv.Disabled && srv.approval != protocol.MCPApprovalPending && srv.approval != protocol.MCPApprovalRejected {
			// NOT STARTED, AND CANNOT BE: said now, not after a Check or a turn.
			if why := programMissing(srv); why != "" {
				state = mcpServerState{state: protocol.MCPStateFailed, detail: why}
			}
		}
		var headerNames, headersMissing []string
		if srv.remote() {
			headerNames = sortedStringKeys(srv.Headers)
			_, headersMissing = s.remoteHeaders(name, srv)
		}
		info := protocol.MCPServerInfo{
			Transport: strings.ToLower(srv.Type), Headers: headerNames, HeadersMissing: headersMissing,
			Name: name, Command: commandLine(srv), Source: source, Disabled: srv.Disabled,
			Program: srv.Command, Args: maskArgKeys(srv.Args), Env: maskedEnvNames(srv.Env), Cwd: srv.Cwd,
			EnvOptional: maskedEnvNames(srv.EnvOptional),
			EnvMissing:  maskedEnvNames(s.keysMissing(name, srv)), EnvStored: s.mcpSecrets.storedNames(name, srv.Env),
			Warnings: append(missingTemplateWarnings(s.templateMissing(name, srv)),
				argKeyWarning(name, s.serverFile(source, srv), srv.Args)...),
			State: state.state, StateDetail: state.detail, ToolCount: state.tools, ToolsError: state.toolsErr,
			ToolsListed: state.counted,
			SignedIn:    srv.remote() && s.mcpSecrets.oauthOf(name, srv.URL) != nil,
		}
		if srv.remote() {
			info.URL = shownURL(srv.URL)
		}
		if srv.project != "" {
			info.Approval, info.Digest, info.ProjectFile = srv.approval, srv.digest, srv.project
		}
		if srv.KeepRunning && !srv.remote() && srv.project == "" {
			running, idle := s.mcpKeep.status(name)
			info.KeepRunning, info.Kept, info.KeptIdleSeconds = true, running, int(idle/time.Second)
		}
		info.StatusLine = mcpStatusLine(info) + keptNote(info) // mcpkeep.go
		out = append(out, info)
	}
	return out
}

// commandLine is a server's program and arguments as one line, for a person.
func commandLine(srv MCPServerConfig) string {
	if srv.remote() {
		return strings.ToLower(srv.Type) + " " + shownURL(srv.URL)
	}
	// A key on the command line is masked: this string is shown and logged
	// (mcpargkeys.go). The stored block keeps what was written.
	return strings.TrimSpace(srv.Command + " " + strings.Join(maskArgKeys(srv.Args), " "))
}

// serverFile names the file a server's block is kept in, for a message.
func (s *Server) serverFile(source string, srv MCPServerConfig) string {
	switch source {
	case protocol.MCPSourceConfig:
		return s.configPathOrDefault()
	case protocol.MCPSourceProject:
		if srv.project != "" {
			return srv.project
		}
		return "the project's .mcp.json"
	}
	return "~/.mochiii/mcp-servers.json"
}

// unconfinedWarning is what a user is agreeing to when they add a server. It is
// the same fact models.json's acknowledged_unconfined gate states, said at the
// moment someone is about to accept it rather than in a validation error.
func unconfinedWarning(name string, srv MCPServerConfig) string {
	return grantWarning(fmt.Sprintf("Adding %q", name), srv)
}

// changeWarning is unconfinedWarning for an update: changing what a server
// runs is agreeing to the new program, so it is said the same way.
func changeWarning(name string, srv MCPServerConfig) string {
	return grantWarning(fmt.Sprintf("Changing %q", name), srv)
}

// grantWarning is the text both warnings share, after their first words.
func grantWarning(lead string, srv MCPServerConfig) string {
	if srv.remote() {
		return remoteWarning(lead, srv)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s will make this daemon run:\n\n    %s\n\n", lead, commandLine(srv))
	b.WriteString("as an ordinary program with YOUR full privileges. Mochiii cannot confine an external MCP server: " +
		"it can read and write anything you can, and the edit pipeline's gates do not apply to it. " +
		"What protects you is that each of its tools asks before it runs, and every call is in the audit log.")
	if len(srv.Env) > 0 {
		fmt.Fprintf(&b, "\n\nIt will be given these variables from the daemon's environment: %s.", strings.Join(srv.Env, ", "))
	}
	if len(srv.EnvMap) > 0 {
		var parts []string
		for _, k := range sortedStringKeys(srv.EnvMap) {
			parts = append(parts, k+" = "+srv.EnvMap[k])
		}
		fmt.Fprintf(&b, "\n\nIt will also be given: %s.", strings.Join(parts, ", "))
	}
	b.WriteString("\n\n" + startsWhere(srv))
	b.WriteString("\n\nOnly add a server whose program you trust.")
	return b.String()
}

// mcpStore stores a server the user asked for: a new one (add), or new parts
// for one they added before (update, replace=true).
//
// TWO STEPS, AND THE FIRST STORES NOTHING. Without the acknowledgement the
// answer is the warning; the client shows it and the user types the server's
// name to go on. models.json's rule is that nobody arrives at an unconfined
// server by copying a snippet -- they arrive by typing the word -- and a
// command that added one in a single keystroke would have quietly repealed it.
//
// AN UPDATE ASKS THE SAME QUESTION, because it is the same grant. The name is
// all that stays: the program may be a different one, and what the user agreed
// to run before is not what they are agreeing to now. It keeps the server
// paused if it was, and it does NOT keep per-tool policies -- an `allow` written
// for the old program's tool would otherwise pass, unasked, to whatever the new
// program calls by that name.
//
// THEN IT IS TRIED. A stored server that does not start is discovered, without
// this, in the middle of the user's next question, as a tool that is not
// there. So the server is started once here, asked what it offers, and shut
// down, and the answer says which of "it works" and "it is saved but did not
// start" is true -- the same honesty /connect owes a key.
func (s *Server) mcpStore(ctx context.Context, req protocol.MCPRequest, replace bool) protocol.MCPResponse {
	srv := MCPServerConfig{
		Command: strings.TrimSpace(req.Command), Args: req.Args, Env: req.Env, EnvOptional: req.EnvOptional,
		AcknowledgedUnconfined: true, Cwd: strings.TrimSpace(req.Cwd),
		ConnectTimeoutSeconds: req.ConnectTimeoutSeconds,
	}
	var headerValues map[string]string
	if strings.TrimSpace(req.URL) != "" {
		kind := strings.ToLower(strings.TrimSpace(req.Transport))
		if kind == "" {
			kind = "http"
		}
		srv = MCPServerConfig{Type: kind, URL: strings.TrimSpace(req.URL), AcknowledgedUnconfined: true,
			ConnectTimeoutSeconds: req.ConnectTimeoutSeconds}
		if req.Command != "" || len(req.Args) > 0 || len(req.Env) > 0 {
			return protocol.MCPResponse{Error: "a server is either a URL or a command, not both"}
		}
		srv.Headers, headerValues = splitHeaders(req.Headers)
	}
	return s.mcpStoreBlockWith(ctx, strings.TrimSpace(req.Name), srv, req.EnvValues, headerValues, req.AcknowledgedUnconfined, replace)
}

// splitHeaders keeps a header's ${VAR} template in the block and takes any
// other value out of it, to be kept as a key.
func splitHeaders(given map[string]string) (block, values map[string]string) {
	for _, name := range sortedStringKeys(given) {
		v := strings.TrimSpace(given[name])
		if block == nil {
			block = map[string]string{}
		}
		if strings.Contains(v, "${") || v == "" {
			block[name] = v
			continue
		}
		block[name] = ""
		if values == nil {
			values = map[string]string{}
		}
		values[name] = v
	}
	return block, values
}

// mcpStoreBlockWith is mcpStore for a block already built: from a request's
// parts, or from another client's JSON entry (mcpjson.go). headerValues are a
// remote server's header values, kept as keys on the acknowledged step.
func (s *Server) mcpStoreBlockWith(ctx context.Context, name string, srv MCPServerConfig, envValues, headerValues map[string]string,
	acknowledged, replace bool) protocol.MCPResponse {
	req := protocol.MCPRequest{EnvValues: envValues, AcknowledgedUnconfined: acknowledged}
	nothing, done := "; nothing was added", "Added"
	if replace {
		nothing, done = "; nothing was changed", "Changed"
	}
	if strings.TrimSpace(s.userServersPath) == "" {
		return protocol.MCPResponse{Error: "this daemon has nowhere to store an added server"}
	}
	if err := validateUserServer(name, srv); err != nil {
		return protocol.MCPResponse{Error: err.Error() + nothing}
	}
	// Here, on a request, and not in validateUserServer: that also runs when
	// the file is loaded, and a server already stored with a key in its
	// arguments must go on starting (it is masked and warned about instead).
	if !srv.remote() {
		if err := refuseArgKeys(name, srv.Args); err != nil {
			return protocol.MCPResponse{Error: err.Error() + nothing}
		}
	}
	if err := validEnvValues(srv.Env, req.EnvValues); err != nil {
		return protocol.MCPResponse{Error: err.Error() + nothing}
	}
	for _, h := range sortedStringKeys(headerValues) {
		if err := mcp.ValidateHeader(h, headerValues[h]); err != nil {
			return protocol.MCPResponse{Error: err.Error() + nothing}
		}
		if err := validMCPEnvValue(headerValues[h]); err != nil {
			return protocol.MCPResponse{Error: h + ": " + err.Error() + nothing}
		}
	}
	if _, inConfig := s.cfg.MCP.Servers[name]; inConfig {
		if replace {
			return protocol.MCPResponse{Error: fmt.Sprintf("%s is defined in %s, not added with this command. "+
				"Change its block there and restart the daemon", name, s.configPathOrDefault())}
		}
		return protocol.MCPResponse{Error: fmt.Sprintf("a server named %s is already defined in %s; choose another name",
			name, s.configPathOrDefault())}
	}
	user, _, err := loadUserMCPServers(s.userServersPath)
	if err != nil {
		return protocol.MCPResponse{Error: err.Error() + nothing}
	}
	old, exists := user[name]
	switch {
	case exists && !replace:
		return protocol.MCPResponse{Error: fmt.Sprintf("a server named %s is already added; remove it first to change it", name)}
	case !exists && replace:
		return protocol.MCPResponse{Error: fmt.Sprintf("no server named %s has been added; /mcp-server lists them", name)}
	}
	srv.Disabled, srv.KeepRunning = old.Disabled, old.KeepRunning
	// An update that does not say which variables are optional -- the edit
	// form, which has no such field -- keeps what the server was added with,
	// for the names it still reads. Otherwise editing a catalog server's
	// arguments would bring back "Needs a key" for a variable it runs without.
	if replace && srv.EnvOptional == nil {
		for _, opt := range old.EnvOptional {
			if slices.Contains(srv.Env, opt) {
				srv.EnvOptional = append(srv.EnvOptional, opt)
			}
		}
	}

	if !req.AcknowledgedUnconfined {
		warning := unconfinedWarning(name, srv)
		if replace {
			warning = changeWarning(name, srv)
		}
		if given := append(sortedStringKeys(req.EnvValues), sortedStringKeys(headerValues)...); len(given) > 0 {
			warning += fmt.Sprintf("\n\nThe values you gave for %s are kept for this server only, in a file only you "+
				"can read, and are never shown to the model.", strings.Join(given, ", "))
		}
		return protocol.MCPResponse{
			Ok: false, AgentMode: s.cfg.MCP.Enabled, NeedsAcknowledgement: true, Detail: warning,
			Preview: s.previewInfo(name, srv, req.EnvValues, headerValues),
		}
	}

	if user == nil {
		user = make(map[string]MCPServerConfig)
	}
	user[name] = srv
	if err := saveUserMCPServers(s.userServersPath, user); err != nil {
		return protocol.MCPResponse{Error: "saving the server: " + err.Error()}
	}
	// Its own values, only now that it is agreed to. An update also drops a
	// value for a variable the server no longer reads.
	if err := s.storeServerEnv(name, srv.Env, req.EnvValues); err != nil {
		return protocol.MCPResponse{Error: fmt.Sprintf("%s was saved, but its keys were not: %v. Set them with Set key", name, err)}
	}
	for _, h := range sortedStringKeys(headerValues) {
		if err := s.mcpSecrets.setHeader(name, h, headerValues[h]); err != nil {
			return protocol.MCPResponse{Error: fmt.Sprintf("%s was saved, but its %s header was not: %v. Set it with Set key", name, h, err)}
		}
	}
	if len(headerValues) > 0 {
		s.rebuildCredScrubber()
	}
	s.logger.Printf("mcp: server %s %s by the user (lane=third_party, unconfined): %s",
		name, strings.ToLower(done), commandLine(srv))

	resp := protocol.MCPResponse{Ok: true, AgentMode: s.cfg.MCP.Enabled}
	if srv.Disabled {
		// Trying it would say nothing: a turn does not start a paused server,
		// and neither does the registry this would build.
		resp.Detail = fmt.Sprintf("%s %s. It is disabled, so it was not started; enable it to use it.", done, name)
	} else {
		resp.Detail, resp.Notes = s.tryStoredServer(ctx, done, name, srv)
	}
	// The list as the trial left it, so it says what the answer says.
	cfg, _ := s.agentConfig()
	resp.Servers = s.serverInfos(cfg)
	if len(old.Tools) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("the per-tool policies %s had were for the program it ran before, "+
			"so they were dropped: each of its tools asks again", name))
	}
	if !s.cfg.MCP.Enabled {
		resp.Notes = append(resp.Notes, agentModeOffNote(s.configPathOrDefault()))
	}
	return resp
}

// previewInfo is srv as the acknowledged add would store it, in parts, for a
// client to show before the user agrees -- several servers side by side, when
// they were pasted together. Names only: a given value is said to be given
// (EnvStored), never repeated.
func (s *Server) previewInfo(name string, srv MCPServerConfig, envValues, headerValues map[string]string) *protocol.MCPServerInfo {
	info := &protocol.MCPServerInfo{
		Name: name, Command: commandLine(srv), Source: protocol.MCPSourceUser, Transport: strings.ToLower(srv.Type),
		Program: srv.Command, Args: maskArgKeys(srv.Args), Env: maskedEnvNames(srv.Env), Cwd: srv.Cwd,
		EnvOptional: maskedEnvNames(srv.EnvOptional),
	}
	if srv.remote() {
		info.URL = shownURL(srv.URL)
		info.Headers = sortedStringKeys(srv.Headers)
		for _, h := range info.Headers {
			if _, given := headerValues[h]; given || srv.Headers[h] != "" {
				continue
			}
			if _, stored := s.mcpSecrets.header(name, h); !stored {
				info.HeadersMissing = append(info.HeadersMissing, h)
			}
		}
	}
	for _, n := range srv.Env {
		if _, given := envValues[n]; given {
			info.EnvStored = append(info.EnvStored, n)
		}
	}
	for _, n := range s.keysMissing(name, srv) {
		if _, given := envValues[n]; !given {
			info.EnvMissing = append(info.EnvMissing, n)
		}
	}
	info.EnvStored, info.EnvMissing = maskedEnvNames(info.EnvStored), maskedEnvNames(info.EnvMissing)
	info.StatusLine = mcpStatusLine(*info)
	return info
}

// agentModeOffNote says that a stored server will not run yet, and why.
func agentModeOffNote(configPath string) string {
	return fmt.Sprintf("agent mode is off in %s, so no tool runs at all yet. Start the daemon "+
		"with agent mode on (./run-tui.sh does) and this server's tools are offered.", configPath)
}

// mcpSetDisabled pauses (disabled=true) or resumes a server the user added. The
// server stays stored either way, with its acknowledgement: its program does not
// change, so resuming it is not a new grant and does not ask again.
//
// A RESUMED SERVER IS TRIED, for add's reason: the user is about to rely on it,
// and a server that no longer starts -- uninstalled, a version gone from the
// package registry -- is better found now than mid-question.
func (s *Server) mcpSetDisabled(ctx context.Context, req protocol.MCPRequest, disabled bool) protocol.MCPResponse {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return protocol.MCPResponse{Error: "say which server to " + req.Action}
	}
	user, _, err := loadUserMCPServers(s.userServersPath)
	if err != nil {
		return protocol.MCPResponse{Error: err.Error() + "; nothing was changed"}
	}
	srv, added := user[name]
	if !added {
		if _, inConfig := s.cfg.MCP.Servers[name]; inConfig {
			return protocol.MCPResponse{Error: fmt.Sprintf("%s is defined in %s, not added with this command. "+
				"Set \"disabled\": %v on its block there and restart the daemon.", name, s.configPathOrDefault(), disabled)}
		}
		return protocol.MCPResponse{Error: fmt.Sprintf("no server named %s has been added; /mcp-server lists them", name)}
	}

	resp := protocol.MCPResponse{Ok: true, AgentMode: s.cfg.MCP.Enabled}
	if srv.Disabled == disabled {
		cfg, _ := s.agentConfig()
		resp.Servers = s.serverInfos(cfg)
		resp.Detail = fmt.Sprintf("%s is already %s.", name, map[bool]string{true: "disabled", false: "enabled"}[disabled])
		return resp
	}
	srv.Disabled = disabled
	user[name] = srv
	if err := saveUserMCPServers(s.userServersPath, user); err != nil {
		return protocol.MCPResponse{Error: "saving the change: " + err.Error()}
	}
	if disabled {
		cfg, _ := s.agentConfig()
		resp.Servers = s.serverInfos(cfg)
		s.logger.Printf("mcp: server %s disabled by the user", name)
		resp.Detail = fmt.Sprintf("Disabled %s. It is not started again until you enable it; a turn already running "+
			"keeps the copy it started until it ends.", name)
		return resp
	}
	s.logger.Printf("mcp: server %s enabled by the user", name)
	resp.Detail, resp.Notes = s.tryStoredServer(ctx, "Enabled", name, srv)
	// The list as the trial left it, so it says what the answer says.
	cfg, _ := s.agentConfig()
	resp.Servers = s.serverInfos(cfg)
	if !s.cfg.MCP.Enabled {
		resp.Notes = append(resp.Notes, agentModeOffNote(s.configPathOrDefault()))
	}
	return resp
}

// tryStoredServer starts a just-stored server once and reports what it offers.
// done is the first word of the answer: what was just done to it.
func (s *Server) tryStoredServer(ctx context.Context, done, name string, srv MCPServerConfig) (detail string, notes []string) {
	// Every place a value can come from, not only the environment: a key
	// stored with Set key or `mcp set-key` is the usual one now.
	for _, env := range s.keysMissing(name, srv) {
		notes = append(notes, fmt.Sprintf("Mochiii has no value for %s, so the server starts without it. "+
			"Set it with `mcp set-key %s %s` or Set key in VS Code.", env, name, env))
	}
	if srv.remote() {
		if _, missing := s.remoteHeaders(name, srv); len(missing) > 0 {
			notes = append(notes, fmt.Sprintf("Mochiii has no value for its %s header, so the server will likely refuse it. "+
				"Set it with Set key in VS Code or `mcp set-key %s --header %s`.", strings.Join(missing, ", "), name, missing[0]))
		}
	} else if !filepath.IsAbs(srv.Command) {
		if _, err := lookPath(srv.Command); err != nil {
			s.mcpStates.started(name, fmt.Errorf("%q was not found on this daemon's PATH", srv.Command))
			return fmt.Sprintf("%s %s, but %q was not found on this daemon's PATH, so it cannot start yet. "+
				"Install it, or remove the server and add it again with the program's absolute path.", done, name, srv.Command), notes
		}
	}

	// THE MENU THE NEXT TURN WILL BUILD, built now: the same registry, the same
	// policy, the same cap. Asking the server directly would say what it
	// OFFERS, which is not the question -- seen in the real app (2026-10-11),
	// a server offering four tools was reported as "offers 4 tool(s)" while the
	// model was going to be shown one of them, because this daemon's own tools
	// had taken eleven of the twelve places on the menu.
	trial, _ := s.agentConfig()
	tctx, cancel := context.WithTimeout(ctx, listDeadline(trial))
	defer cancel()
	registry, connectErrs := s.buildRegistry(tctx, s.logger, &proposalSink{}, "")
	defer func() { _ = registry.Close() }()
	for _, err := range connectErrs {
		if strings.HasPrefix(err.Error(), "server "+name+":") {
			// A KEY IT READS HAS NO VALUE: that, not the command, is the likely
			// reason (FOUND 2026-10-31: "fix the command" was said to a user
			// whose command was fine and whose key was missing).
			if missing := s.keysMissing(name, srv); len(missing) > 0 {
				return fmt.Sprintf("%s %s, but it did NOT start when tried: %v. It is saved, and its command is likely "+
					"fine: Mochiii has no value for %s, which it reads. %s", done, name, err,
					strings.Join(missing, ", "), s.setKeyAdvice(name, missing)), notes
			}
			// A SERVER THAT SIGNS ITS USERS IN answered, and asked for a
			// sign-in: it is added and right, and waiting on the user. FOUND
			// 2026-11-01, adding Figma's from its setup page: "fix the command"
			// was said about an address that was correct.
			if strings.Contains(err.Error(), errNeedsSignIn.Error()) {
				return fmt.Sprintf("%s %s. It answered, and needs you to sign in before its tools work: %s", done, name,
					s.signInAdvice(name)), notes
			}
			// A LAUNCHER STILL DOWNLOADING is not a wrong command, and "fix the
			// command" sent people to remove a server that works on the next try.
			if hint := timeoutHint(srv, err); hint != "" {
				return fmt.Sprintf("%s %s, but it was still starting when the wait ran out: %v. It is saved, and "+
					"its command is likely fine. %s", done, name, err, hint), notes
			}
			// In its own words when it left any (mcpfailreason.go): a Node too old is not a wrong command.
			return failedStartText(done, name, err, s.mcpStates.get(name).detail), notes
		}
	}
	tools, listErrs := registry.Advertised(tctx)
	s.mcpStates.listed(registry.Listed())
	var offered, leftOut []string
	for _, tool := range tools {
		if tool.Server == name {
			offered = append(offered, tool.Name)
		}
	}
	for _, qualified := range registry.Dropped() {
		if tool, ok := strings.CutPrefix(qualified, name+"__"); ok {
			leftOut = append(leftOut, tool)
		}
	}
	total := len(offered) + len(leftOut)
	switch {
	case total == 0 && len(connectErrs)+len(listErrs) > 0:
		return fmt.Sprintf("%s %s. It started, but its tools could not be listed: %v.", done, name,
			append(connectErrs, listErrs...)[0]), notes
	case total == 0:
		return fmt.Sprintf("%s %s. It started and offers no tools.", done, name), notes
	case len(leftOut) == 0:
		return fmt.Sprintf("%s %s. It started and offers %d tool(s): %s. They are available from your next question, "+
			"and each asks before it runs.", done, name, total, someNames(offered)), notes
	}

	// NOT "RAISE THE LIMIT" ANY MORE. The tools past the cap are not lost: each
	// turn keeps the ones that fit the question best, and the model can look
	// up the rest with find_tools (toolsearch.go). So the answer says that,
	// and the setting is named only as the optional knob it now is.
	limit := s.cfg.MCP.Budget.resolvedMaxAdvertisedTools()
	return fmt.Sprintf("%s %s. It started and offers %d tool(s). The model is shown at most %d tools at a time, so "+
		"each question gets the ones that fit it best and the model looks up the rest when a task needs them "+
		"(%d are not on the default list: %s). Each asks before it runs. To show more at once, raise "+
		"mcp.budget.max_advertised_tools in %s -- each tool on the list costs tokens on every request.",
		done, name, total, limit, len(leftOut), someNames(leftOut), s.configPathOrDefault()), notes
}

// setKeyAdvice is the command that gives server a value for each of keys, in
// the words of the client asking: the CLI's `mcp set-key`, or the chat's
// /mcp-server key, which a VS Code user also has as Set key.
// signInAdvice is setKeyAdvice for a server waiting on a sign-in.
func (s *Server) signInAdvice(server string) string {
	if s.mcpFromCLI {
		return fmt.Sprintf("`mochiii mcp auth %s`, which opens the server's own sign-in page in your browser.", server)
	}
	return fmt.Sprintf("in the terminal, open /mcp and press s on %s (or `/mcp-server sign-in %s`); in VS Code, "+
		"Sign in on the server. Either opens the server's own sign-in page in your browser.", server, server)
}

func (s *Server) setKeyAdvice(server string, keys []string) string {
	cmds := make([]string, len(keys))
	for i, k := range keys {
		if s.mcpFromCLI {
			cmds[i] = fmt.Sprintf("`mochiii mcp set-key %s %s`", server, k)
		} else {
			cmds[i] = fmt.Sprintf("`/mcp-server key %s %s`", server, k)
		}
	}
	advice := map[bool]string{true: "Set it with ", false: "Set them with "}[len(keys) == 1] + strings.Join(cmds, ", then ")
	if !s.mcpFromCLI {
		advice += " (in VS Code, Set key on the server)"
	}
	return advice + "; its next start uses it."
}

// someNames lists names for a sentence, cutting a long list short.
func someNames(names []string) string {
	const show = 8
	if len(names) > show {
		return strings.Join(names[:show], ", ") + fmt.Sprintf(", and %d more", len(names)-show)
	}
	return strings.Join(names, ", ")
}

// mcpRemove drops a server the user added. One the config file defines is not
// this command's to remove, and the answer says where it lives instead.
func (s *Server) mcpRemove(req protocol.MCPRequest) protocol.MCPResponse {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return protocol.MCPResponse{Error: "say which server to remove"}
	}
	user, _, err := loadUserMCPServers(s.userServersPath)
	if err != nil {
		return protocol.MCPResponse{Error: err.Error() + "; nothing was removed"}
	}
	if _, added := user[name]; !added {
		if _, inConfig := s.cfg.MCP.Servers[name]; inConfig {
			return protocol.MCPResponse{Error: fmt.Sprintf("%s is defined in %s, not added with this command. "+
				"Delete its block there, or set \"disabled\": true on it, and restart the daemon.", name, s.configPathOrDefault())}
		}
		return protocol.MCPResponse{Error: fmt.Sprintf("no server named %s has been added; /mcp-server lists them", name)}
	}
	delete(user, name)
	if err := saveUserMCPServers(s.userServersPath, user); err != nil {
		return protocol.MCPResponse{Error: "saving the change: " + err.Error()}
	}
	// Its own keys go with it; values every server reads stay.
	if err := s.mcpSecrets.forgetServer(name); err != nil {
		s.logger.Printf("mcp: removing %s's stored keys: %v", name, err)
	}
	s.rebuildCredScrubber()
	s.logger.Printf("mcp: server %s removed by the user", name)
	cfg, _ := s.agentConfig()
	return protocol.MCPResponse{
		Ok: true, AgentMode: s.cfg.MCP.Enabled, Servers: s.serverInfos(cfg),
		Detail: fmt.Sprintf("Removed %s. It is not started again; a turn already running keeps the copy it started until it ends.", name),
	}
}

// absoluteOrAsGiven makes a path absolute for display, leaving it alone when
// that cannot be done.
func absoluteOrAsGiven(path string) string {
	if path == "" {
		return "" // the built-in models.json, which has no path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// userServersPathOrNone is where a real daemon keeps the user's servers, or ""
// -- with a line in the log -- when the home directory cannot be found.
func userServersPathOrNone(logger *log.Logger) string {
	path, err := defaultUserMCPPath()
	if err != nil {
		logger.Printf("warning: MCP servers added with /mcp-server are unavailable: %v", err)
		return ""
	}
	return path
}

// lookPath is exec.LookPath, as a variable a test can replace.
var lookPath = exec.LookPath

// programMissing says why a local server's program cannot be found, or "" when
// it can (or when that cannot be told without starting it). A server listed as
// "Not started" whose program does not exist was shown like a healthy one --
// and as a green "On" -- until someone pressed Check (UI report, 2026-11-08).
// Only what is certain: an absolute path that is not there, or a bare name
// that is not on this daemon's PATH (what tryStoredServer and a turn use). A
// relative path ("./bin/x") depends on the folder it starts in, and is left.
func programMissing(srv MCPServerConfig) string {
	if srv.remote() || strings.TrimSpace(srv.Command) == "" {
		return ""
	}
	if filepath.IsAbs(srv.Command) {
		if st, err := os.Stat(srv.Command); err != nil || st.IsDir() {
			return fmt.Sprintf("its program %s does not exist", srv.Command)
		}
		return ""
	}
	if strings.ContainsAny(srv.Command, `/\`) {
		return ""
	}
	if _, err := lookPath(srv.Command); err != nil {
		return fmt.Sprintf("%q was not found on this daemon's PATH", srv.Command)
	}
	return ""
}
