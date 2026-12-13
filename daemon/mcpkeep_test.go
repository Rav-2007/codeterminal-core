package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// KEEPING A SERVER RUNNING BETWEEN A CHAT'S MESSAGES (mcpkeep.go,
// docs/MCP_KEEP_RUNNING_DESIGN.md). Each test runs real server processes
// (testdata/badserver's scripted mode, whose `pid` tool says which process
// answered) through the same buildRegistry a turn uses.

// keepTestServer is a daemon with the named servers added by the user and
// marked keep_running (keep false: added but not kept). It returns the file
// every process start is logged to.
func keepTestServer(t *testing.T, keep bool, names ...string) (*Server, string) {
	t.Helper()
	s := mcpAdminTestServer(t)
	startLog := filepath.Join(t.TempDir(), "starts")
	t.Setenv("BADSERVER_START_LOG", startLog)
	t.Setenv("KEEPTEST_KEY", "first-value")
	servers := map[string]MCPServerConfig{}
	for _, name := range names {
		servers[name] = MCPServerConfig{
			Command: buildBadServer(t), Args: []string{"scripted"},
			Env:                    []string{"BADSERVER_START_LOG", "KEEPTEST_KEY"},
			AcknowledgedUnconfined: true, KeepRunning: keep,
		}
	}
	if err := saveUserMCPServers(s.userServersPath, servers); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stopAllKept)
	return s, startLog
}

func chat(session, conversation string) context.Context {
	return withKeepScope(context.Background(), session, conversation)
}

// openTurn builds a turn's registry, as agentturn.go does, and asks each named
// server which process it is. The caller closes the registry: the turn's end.
func openTurn(t *testing.T, s *Server, ctx context.Context, mode string, names ...string) (*mcp.Registry, map[string]int) {
	t.Helper()
	registry, errs := s.buildRegistry(ctx, s.logger, &proposalSink{}, mode)
	if len(errs) != 0 {
		_ = registry.Close()
		t.Fatalf("building the registry: %v", errs)
	}
	return registry, pidsOf(t, registry, names...)
}

func pidsOf(t *testing.T, registry *mcp.Registry, names ...string) map[string]int {
	t.Helper()
	pids := map[string]int{}
	for _, name := range names {
		res, err := registry.Call(context.Background(), name+"__pid", json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("calling %s's pid tool: %v", name, err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(res.Content))
		if err != nil {
			t.Fatalf("%s's pid tool said %q", name, res.Content)
		}
		pids[name] = pid
	}
	return pids
}

// turn is one whole turn: open, ask, close.
func turn(t *testing.T, s *Server, ctx context.Context, names ...string) map[string]int {
	t.Helper()
	registry, pids := openTurn(t, s, ctx, "", names...)
	if err := registry.Close(); err != nil {
		t.Fatalf("closing the turn's registry: %v", err)
	}
	return pids
}

func starts(t *testing.T, startLog string) int {
	t.Helper()
	data, err := os.ReadFile(startLog)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "start pid=")
}

// waitGone fails unless the process ends within a few seconds.
func waitGone(t *testing.T, pid int, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%s: process %d is still running", what, pid)
}

func mustRun(t *testing.T, pid int, what string) {
	t.Helper()
	if !processAlive(pid) {
		t.Errorf("%s: process %d is not running", what, pid)
	}
}

// THE FEATURE: two turns of one chat are answered by one process when the
// server is kept, and by two when it is not.
//
// Neuter check: make connectStdio ignore srv.KeepRunning -- the kept case gets
// two processes.
func TestAKeptServerAnswersEveryTurnOfOneChatFromOneProcess(t *testing.T) {
	s, startLog := keepTestServer(t, true, "bad")
	ctx := chat("session-1", "chat-1")
	first := turn(t, s, ctx, "bad")["bad"]
	mustRun(t, first, "after the first turn ended")
	second := turn(t, s, ctx, "bad")["bad"]
	if first != second {
		t.Errorf("the second turn was answered by process %d, not the kept %d", second, first)
	}
	if n := starts(t, startLog); n != 1 {
		t.Errorf("the server was started %d times for two turns of one chat; want 1", n)
	}
	if got := s.mcpKeep.keptNames(); !slices.Equal(got, []string{"bad"}) {
		t.Errorf("kept %v", got)
	}
	s.stopAllKept()
	waitGone(t, first, "after the daemon stopped")

	t.Run("not kept", func(t *testing.T) {
		s, startLog := keepTestServer(t, false, "bad")
		ctx := chat("session-1", "chat-1")
		first := turn(t, s, ctx, "bad")["bad"]
		waitGone(t, first, "a server that is not kept, after its turn")
		if second := turn(t, s, ctx, "bad")["bad"]; second == first {
			t.Error("a server that is not kept answered two turns from one process")
		}
		if n := starts(t, startLog); n != 2 {
			t.Errorf("started %d times; want 2", n)
		}
	})
}

// Each thing that ends a kept copy ends it, with no process left.
//
// Neuter checks: drop the scope comparison in borrow ("a new chat" and "another
// client" keep the old process); drop the fingerprint comparison ("a changed
// key" does); make expire return at once ("idle" does).
func TestAKeptCopyEnds(t *testing.T) {
	t.Run("a new chat", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		first := turn(t, s, chat("session-1", "chat-1"), "bad")["bad"]
		second := turn(t, s, chat("session-1", "chat-2"), "bad")["bad"]
		if second == first {
			t.Fatal("a new chat was lent the old chat's copy")
		}
		waitGone(t, first, "the old chat's copy")
		mustRun(t, second, "the new chat's copy")
	})
	t.Run("another client", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		first := turn(t, s, chat("terminal", "chat-1"), "bad")["bad"]
		if second := turn(t, s, chat("vscode", "chat-1"), "bad")["bad"]; second == first {
			t.Fatal("another client's turn was lent this client's copy")
		}
		waitGone(t, first, "the first client's copy")
	})
	t.Run("a changed key", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		ctx := chat("session-1", "chat-1")
		first := turn(t, s, ctx, "bad")["bad"]
		t.Setenv("KEEPTEST_KEY", "second-value")
		if second := turn(t, s, ctx, "bad")["bad"]; second == first {
			t.Fatal("a server whose key changed kept running with the old one")
		}
		waitGone(t, first, "the copy with the old key")
	})
	t.Run("a changed block", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		ctx := chat("session-1", "chat-1")
		first := turn(t, s, ctx, "bad")["bad"]
		servers := storedServers(t, s)
		srv := servers["bad"]
		srv.Env = append(srv.Env, "KEEPTEST_OTHER")
		servers["bad"] = srv
		if err := saveUserMCPServers(s.userServersPath, servers); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KEEPTEST_OTHER", "x")
		if second := turn(t, s, ctx, "bad")["bad"]; second == first {
			t.Fatal("a server whose block changed kept running as it was")
		}
		waitGone(t, first, "the copy of the old block")
	})
	t.Run("keep off", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		first := turn(t, s, chat("session-1", "chat-1"), "bad")["bad"]
		if resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeepOff, "bad")); !resp.Ok {
			t.Fatalf("keep off: %s", resp.Error)
		}
		waitGone(t, first, "after keep off")
		if storedServers(t, s)["bad"].KeepRunning {
			t.Error("keep off left keep_running in the servers file")
		}
	})
	t.Run("remove", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		first := turn(t, s, chat("session-1", "chat-1"), "bad")["bad"]
		if resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionRemove, "bad")); !resp.Ok {
			t.Fatalf("remove: %s", resp.Error)
		}
		waitGone(t, first, "after remove")
	})
	t.Run("disable", func(t *testing.T) {
		s, _ := keepTestServer(t, true, "bad")
		first := turn(t, s, chat("session-1", "chat-1"), "bad")["bad"]
		if resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionDisable, "bad")); !resp.Ok {
			t.Fatalf("disable: %s", resp.Error)
		}
		waitGone(t, first, "after disable")
	})
	t.Run("idle", func(t *testing.T) {
		old := keepIdleUnit
		keepIdleUnit = 150 * time.Millisecond
		t.Cleanup(func() { keepIdleUnit = old })
		s, _ := keepTestServer(t, true, "bad")
		s.cfg.MCP.KeepIdleMinutes = 1
		first := turn(t, s, chat("session-1", "chat-1"), "bad")["bad"]
		waitGone(t, first, "after its idle time")
		if got := s.mcpKeep.keptNames(); len(got) != 0 {
			t.Errorf("still listed as kept: %v", got)
		}
	})
	t.Run("a removed key, while lent", func(t *testing.T) {
		// keep off while a turn has it: that turn finishes with it, then it stops.
		s, _ := keepTestServer(t, true, "bad")
		registry, pids := openTurn(t, s, chat("session-1", "chat-1"), "", "bad")
		if resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeepOff, "bad")); !resp.Ok {
			t.Fatalf("keep off: %s", resp.Error)
		}
		mustRun(t, pids["bad"], "while its turn still runs")
		if again := pidsOf(t, registry, "bad")["bad"]; again != pids["bad"] {
			t.Errorf("the turn's own copy changed under it: %d, then %d", pids["bad"], again)
		}
		_ = registry.Close()
		waitGone(t, pids["bad"], "once its turn ended")
	})
}

// PLAN MODE STARTS NOTHING, kept or not (threat row K4).
//
// Neuter check: move the modeWithholdsLaneB return below the connect loop.
func TestPlanModeNeverBorrowsOrStartsAKeptServer(t *testing.T) {
	s, startLog := keepTestServer(t, true, "bad")
	registry, _ := openTurn(t, s, chat("session-1", "chat-1"), modePlan)
	_ = registry.Close()
	if n := starts(t, startLog); n != 0 {
		t.Errorf("plan mode started the server %d time(s)", n)
	}
	if got := s.mcpKeep.keptNames(); len(got) != 0 {
		t.Errorf("plan mode kept %v", got)
	}
}

// A REQUEST WITHOUT A CONVERSATION ID KEEPS NOTHING: an older client, headless,
// a job.
//
// Neuter check: make withKeepScope keep a scope with an empty conversation.
func TestARequestWithoutAChatKeepsNothing(t *testing.T) {
	s, startLog := keepTestServer(t, true, "bad")
	for _, ctx := range []context.Context{context.Background(), chat("session-1", ""), chat("session-1", "   ")} {
		pid := turn(t, s, ctx, "bad")["bad"]
		waitGone(t, pid, "a turn with no chat")
	}
	if got := s.mcpKeep.keptNames(); len(got) != 0 {
		t.Errorf("kept %v", got)
	}
	if n := starts(t, startLog); n != 3 {
		t.Errorf("started %d times for three turns; want 3", n)
	}
}

// ONE TURN AT A TIME: a second turn of the same chat while the copy is lent
// gets a copy of its own, stopped at its end.
//
// Neuter check: drop the e.lent case in borrow -- both turns share one process.
func TestASecondTurnWhileTheCopyIsLentGetsItsOwn(t *testing.T) {
	s, _ := keepTestServer(t, true, "bad")
	ctx := chat("session-1", "chat-1")
	first, firstPids := openTurn(t, s, ctx, "", "bad")
	second, secondPids := openTurn(t, s, ctx, "", "bad")
	if firstPids["bad"] == secondPids["bad"] {
		t.Fatal("two turns at once were lent the same process")
	}
	_ = second.Close()
	waitGone(t, secondPids["bad"], "the second turn's own copy")
	mustRun(t, firstPids["bad"], "the kept copy, still lent")
	_ = first.Close()
	if again := turn(t, s, ctx, "bad")["bad"]; again != firstPids["bad"] {
		t.Errorf("after both turns the chat got process %d, not the kept %d", again, firstPids["bad"])
	}
}

// AT MOST FOUR: a fifth stops the copy unused longest; with all four in use, a
// fifth is not kept at all.
//
// Neuter check: drop the eviction in keep -- five stay running.
func TestTheFifthKeptServerStopsTheOneIdleLongest(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	s, _ := keepTestServer(t, true, names...)
	cfg, _ := s.agentConfig()
	only := func(names ...string) *Config {
		out := *cfg
		out.MCP.Servers = map[string]MCPServerConfig{}
		for _, n := range names {
			out.MCP.Servers[n] = cfg.MCP.Servers[n]
		}
		return &out
	}
	ctx := chat("session-1", "chat-1")
	pids := map[string]int{}
	for _, name := range names {
		registry, errs := s.buildRegistryFrom(ctx, only(name), s.logger, &proposalSink{}, "")
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		pids[name] = pidsOf(t, registry, name)[name]
		_ = registry.Close()
		time.Sleep(20 * time.Millisecond) // so each is idle a different time
	}
	waitGone(t, pids["a"], "the copy unused longest")
	if got := s.mcpKeep.keptNames(); !slices.Equal(got, []string{"b", "c", "d", "e"}) {
		t.Errorf("kept %v; want b c d e", got)
	}

	t.Run("all four in use", func(t *testing.T) {
		busy, errs := s.buildRegistryFrom(ctx, only("b", "c", "d", "e"), s.logger, &proposalSink{}, "")
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		registry, errs := s.buildRegistryFrom(ctx, only("a"), s.logger, &proposalSink{}, "")
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		pid := pidsOf(t, registry, "a")["a"]
		_ = registry.Close()
		waitGone(t, pid, "a fifth copy while the four kept were in use")
		_ = busy.Close()
		if got := s.mcpKeep.keptNames(); !slices.Equal(got, []string{"b", "c", "d", "e"}) {
			t.Errorf("kept %v; want b c d e", got)
		}
	})
}

// A KEPT COPY FOUND DEAD IS STARTED AGAIN, and the chat goes on with it.
//
// Neuter check: drop the Alive case in borrow -- the turn is lent a dead server
// and its call fails.
func TestAKeptCopyThatDiedIsStartedAgain(t *testing.T) {
	s, startLog := keepTestServer(t, true, "bad")
	ctx := chat("session-1", "chat-1")
	first := turn(t, s, ctx, "bad")["bad"]
	proc, err := os.FindProcess(first)
	if err != nil {
		t.Fatal(err)
	}
	_ = proc.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for s.keptClient("bad").Alive() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	second := turn(t, s, ctx, "bad")["bad"]
	if second == first {
		t.Fatal("the dead copy was lent again")
	}
	if n := starts(t, startLog); n != 2 {
		t.Errorf("started %d times; want 2", n)
	}
	mustRun(t, second, "the copy started again")
}

// keptClient is name's kept copy, for a test to look at.
func (s *Server) keptClient(name string) *mcp.StdioClient {
	s.mcpKeep.mu.Lock()
	defer s.mcpKeep.mu.Unlock()
	if e := s.mcpKeep.kept[name]; e != nil {
		return e.client
	}
	return nil
}

// /mcp-server keep: what it stores, what the list says, and what it refuses.
//
// Neuter checks: drop the srv.remote() refusal; drop KeepRunning from the
// update's carry-over (mcpStoreBlockWith); drop the keptNote from serverInfos.
func TestTheKeepCommand(t *testing.T) {
	s, _ := keepTestServer(t, false, "bad")
	resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeep, "bad"))
	if !resp.Ok {
		t.Fatalf("keep: %s", resp.Error)
	}
	if !storedServers(t, s)["bad"].KeepRunning {
		t.Fatal("keep did not store keep_running")
	}
	info := serverNamed(t, resp.Servers, "bad")
	if !info.KeepRunning || info.Kept || !strings.Contains(info.StatusLine, "kept between messages (not running now)") {
		t.Errorf("before any chat used it the list said %+v", info)
	}
	if !strings.Contains(resp.Detail, "15 minutes") || !strings.Contains(resp.Detail, "keep bad off") {
		t.Errorf("the answer does not say when it stops or how to undo it: %q", resp.Detail)
	}

	turn(t, s, chat("session-1", "chat-1"), "bad")
	list := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionServers, ""))
	if info := serverNamed(t, list.Servers, "bad"); !info.Kept || !strings.Contains(info.StatusLine, "· kept running") {
		t.Errorf("with a copy running the list said %+v", info)
	}

	t.Run("an update keeps it kept", func(t *testing.T) {
		update := protocol.MCPRequest{MCP: true, Action: protocol.MCPActionUpdate, Name: "bad", Command: buildBadServer(t),
			Args: []string{"scripted"}, Env: []string{"BADSERVER_START_LOG", "KEEPTEST_KEY"}, AcknowledgedUnconfined: true}
		if resp := s.mcpResult(context.Background(), update); !resp.Ok {
			t.Fatalf("update: %s", resp.Error)
		}
		if !storedServers(t, s)["bad"].KeepRunning {
			t.Error("an update dropped keep_running")
		}
	})
	t.Run("a server reached at an address", func(t *testing.T) {
		servers := storedServers(t, s)
		servers["far"] = MCPServerConfig{Type: "http", URL: "https://mcp.example.test/mcp", AcknowledgedUnconfined: true}
		if err := saveUserMCPServers(s.userServersPath, servers); err != nil {
			t.Fatal(err)
		}
		resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeep, "far"))
		if resp.Ok || !strings.Contains(resp.Error, "nothing to keep running") {
			t.Errorf("keep on a remote server answered %+v", resp)
		}
	})
	t.Run("a server from the config file", func(t *testing.T) {
		s.cfg.MCP.Servers = map[string]MCPServerConfig{"cfgsrv": {Command: "x", AcknowledgedUnconfined: true}}
		resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeep, "cfgsrv"))
		if resp.Ok || !strings.Contains(resp.Error, `"keep_running": true`) {
			t.Errorf("keep on a config-file server answered %+v", resp)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if resp := s.mcpResult(context.Background(), manageRequest(protocol.MCPActionKeep, "nope")); resp.Ok {
			t.Error("keep on a server nobody added succeeded")
		}
	})
}

func serverNamed(t *testing.T, servers []protocol.MCPServerInfo, name string) protocol.MCPServerInfo {
	t.Helper()
	for _, info := range servers {
		if info.Name == name {
			return info
		}
	}
	t.Fatalf("no server %s in %+v", name, servers)
	return protocol.MCPServerInfo{}
}

// A PROJECT CANNOT KEEP A SERVER RUNNING: keeping a process alive is the user's
// choice, and .mcp.json is someone else's text.
//
// Neuter check: drop srv.KeepRunning from projectServerBlock's reset.
func TestAProjectCannotKeepAServerRunning(t *testing.T) {
	srv, err := projectServerBlock("browser", json.RawMessage(`{"command":"npx","args":["x"],"keep_running":true}`))
	if err != nil {
		// Refusing the field outright is as good as ignoring it.
		return
	}
	if srv.KeepRunning {
		t.Error("a project's .mcp.json set keep_running")
	}
}

func TestKeepIdleMinutesIsChecked(t *testing.T) {
	for _, bad := range []int{-1, maxKeepIdleMinutes + 1} {
		c := &Config{MCP: MCPConfig{KeepIdleMinutes: bad}}
		if err := c.validateMCP(); err == nil {
			t.Errorf("keep_idle_minutes %d was accepted", bad)
		}
	}
	if got := keepIdleMinutes(&Config{}); got != defaultKeepIdleMinutes {
		t.Errorf("the default is %d", got)
	}
}

// The conversation id is a turn's chat; a different one is a different chat.
func TestKeepScopeIsSessionAndConversation(t *testing.T) {
	long := strings.Repeat("c", protocol.MaxSessionIDBytes+10)
	scope, ok := keepScopeFrom(withKeepScope(context.Background(), "s", long))
	if !ok || len(scope.conversation) != protocol.MaxSessionIDBytes {
		t.Errorf("a long id was not clipped: %d bytes", len(scope.conversation))
	}
	if _, ok := keepScopeFrom(withKeepScope(context.Background(), "s", "")); ok {
		t.Error("no conversation still made a scope")
	}
}

// THE WHOLE PATH: prompts over the wire, as a client sends them, carry the
// chat's id to the turn, and the turn is lent the chat's kept server. Three
// prompts: two of one chat (one process) and one of a new chat (another).
//
// Neuter check: build the turn's registry from ctx without withKeepScope in
// agentturn.go -- every prompt starts its own process.
func TestAgentTurnLendsTheChatsKeptServer(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "bad__pid", `{}`), textSSE("one"),
		toolCallSSE("c2", "bad__pid", `{}`), textSSE("two"),
		toolCallSSE("c3", "bad__pid", `{}`), textSSE("three"),
	)
	s, startLog := keepTestServer(t, true, "bad")
	servers := storedServers(t, s)
	srv := servers["bad"]
	srv.Tools = map[string]string{"pid": PolicyAllow}
	servers["bad"] = srv
	if err := saveUserMCPServers(s.userServersPath, servers); err != nil {
		t.Fatal(err)
	}
	s.apiBase, s.apiKey = base, "k"

	pidAfter := func(prompt, conversation, call string) int {
		t.Helper()
		agentPromptTurn(t, s, protocol.PromptRequest{Prompt: prompt, Session: "session-1", Conversation: conversation})
		text := toolMessages(t, bodies)[call] // <lane_b_output server="bad">\nPID\n</lane_b_output>
		if i := strings.Index(text, ">"); i >= 0 {
			text = text[i+1:]
		}
		text, _, _ = strings.Cut(text, "<")
		pid, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			t.Fatalf("the model was not sent %s's pid: %v %v", call, toolMessages(t, bodies), err)
		}
		return pid
	}
	first := pidAfter("open it", "chat-1", "c1")
	second := pidAfter("and now?", "chat-1", "c2")
	if first != second {
		t.Errorf("two prompts of one chat were answered by processes %d and %d", first, second)
	}
	third := pidAfter("new chat", "chat-2", "c3")
	if third == first {
		t.Error("a new chat was lent the old chat's server")
	}
	waitGone(t, first, "the old chat's server")
	if n := starts(t, startLog); n != 2 {
		t.Errorf("started %d times for two chats; want 2", n)
	}
}

// agentPromptTurn is runPromptTurn from a client that can answer an approval,
// which is what engages agent mode (agentModeEngaged).
func agentPromptTurn(t *testing.T, srv *Server, req protocol.PromptRequest) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		srv.serveConn(serverConn)
		serverConn.Close()
		close(done)
	}()
	enc, dec := json.NewEncoder(clientConn), json.NewDecoder(clientConn)
	if err := enc.Encode(protocol.HandshakeRequest{ProtocolVersion: protocol.ProtocolVersion, ClientName: "test",
		Capabilities: []string{protocol.CapToolApproval}}); err != nil {
		t.Fatal(err)
	}
	var hs protocol.HandshakeResponse
	if err := dec.Decode(&hs); err != nil {
		t.Fatal(err)
	}
	req.ProtocolVersion = protocol.ProtocolVersion
	sent := sendAside(enc, req)
	for {
		var tr protocol.TokenResponse
		if err := dec.Decode(&tr); err != nil || tr.Done {
			break
		}
	}
	clientConn.Close()
	<-done
	if err := <-sent; err != nil {
		t.Fatalf("sending the prompt: %v", err)
	}
}

// A NEW CHAT WHILE THE OLD CHAT'S TURN STILL HAS THE COPY: the old turn keeps
// it to the end, the new chat gets its own, and the old copy stops when its
// turn gives it back -- it is not left kept for a chat that is over.
//
// Neuter check: drop e.retire from giveBack's stop condition -- the old copy
// stays kept.
func TestANewChatRetiresTheOldChatsCopyWhenItsTurnEnds(t *testing.T) {
	s, _ := keepTestServer(t, true, "bad")
	old, oldPids := openTurn(t, s, chat("session-1", "chat-1"), "", "bad")
	newer := turn(t, s, chat("session-1", "chat-2"), "bad")["bad"]
	if newer == oldPids["bad"] {
		t.Fatal("the new chat was lent the copy another turn was using")
	}
	waitGone(t, newer, "the new chat's copy for a turn that could not borrow")
	mustRun(t, oldPids["bad"], "the old chat's copy, while its turn runs")
	_ = old.Close()
	waitGone(t, oldPids["bad"], "the old chat's copy, once its turn ended")
	if got := s.mcpKeep.keptNames(); len(got) != 0 {
		t.Errorf("still kept: %v", got)
	}
}
