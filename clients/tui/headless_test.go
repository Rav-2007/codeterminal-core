package tui

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// HEADLESS RUNS (headless.go).

// THE FLAGS ARE CHECKED, and a mistake is a usage error, not a run.
func TestHeadlessFlagsAreChecked(t *testing.T) {
	o, err := parseHeadlessFlags(headlessFlags{allow: "edit, run,mcp:github", output: "json", task: "fix", maxCalls: 9})
	if err != nil || !o.allowEdit || !o.allowRun || o.allowWeb || len(o.allowMCP) != 1 || o.allowMCP[0] != "github" ||
		o.output != "json" || o.mode() != modeFix {
		t.Fatalf("parsed %+v (err %v)", o, err)
	}
	for _, bad := range []headlessFlags{
		{allow: "everything"}, {allow: "mcp:"}, {output: "xml"}, {task: "deploy"}, {task: "fix", plan: true},
		{maxCalls: -1}, {timeout: -time.Second},
	} {
		if _, err := parseHeadlessFlags(bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if o, _ := parseHeadlessFlags(headlessFlags{plan: true}); o.mode() != modePlan {
		t.Errorf("--plan sends mode %q", o.mode())
	}
}

// --prompt ALONE IS THE ONE-SHOT IT ALWAYS WAS: only a headless flag makes a
// run unattended.
func TestAPlainPromptIsNotHeadless(t *testing.T) {
	if (headlessFlags{}).any() {
		t.Error("no flag made a run headless")
	}
	for _, f := range []headlessFlags{{allow: "edit"}, {output: "json"}, {model: "x"}, {save: "x"}, {task: "fix"},
		{maxCalls: 1}, {timeout: time.Second}, {trustProject: true}, {plan: true}} {
		if !f.any() {
			t.Errorf("%+v did not make a run headless", f)
		}
	}
}

// THE RUN DECLARES WHAT IT WAS ALLOWED, so the daemon can hold it there.
func TestTheRunDeclaresWhatItWasAllowed(t *testing.T) {
	plain, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	caps := plain.capabilities()
	for _, want := range []string{protocol.CapToolApproval, protocol.CapUnattended, protocol.CapNoNetworkTools, protocol.CapNoPersist} {
		if !slices.Contains(caps, want) {
			t.Errorf("a plain run lacks %s: %v", want, caps)
		}
	}
	if slices.Contains(caps, protocol.CapTrustProject) {
		t.Error("a plain run trusts the project")
	}
	wide, _ := parseHeadlessFlags(headlessFlags{allow: "web,mcp:github", trustProject: true, save: "nightly"})
	caps = wide.capabilities()
	if slices.Contains(caps, protocol.CapNoNetworkTools) || slices.Contains(caps, protocol.CapNoPersist) ||
		!slices.Contains(caps, protocol.CapTrustProject) || !slices.Contains(caps, protocol.CapAllowMCPPrefix+"github") {
		t.Errorf("--allow web,mcp:github --trust-project --save: %v", caps)
	}
}

// EVERY QUESTION IS ANSWERED FROM THE FLAGS, AT ONCE, and a no names the flag
// that would have made it a yes.
//
// Neuter checks: approve sandbox_exec without --allow run in answerFor; drop
// run_skill_script from its case.
func TestEveryQuestionIsAnsweredFromTheFlags(t *testing.T) {
	none, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	all, _ := parseHeadlessFlags(headlessFlags{allow: "edit,run,web,mcp:github"})
	exec := protocol.ToolApprovalRequest{Tool: "sandbox_exec", Lane: protocol.LaneFirstParty, Confined: true}
	unconfined := exec
	unconfined.Confined = false
	script := protocol.ToolApprovalRequest{Tool: "run_skill_script", Lane: protocol.LaneFirstParty, Confined: true}
	unconfinedScript := script
	unconfinedScript.Confined = false
	for _, c := range []struct {
		o         headlessOptions
		req       protocol.ToolApprovalRequest
		yes       bool
		needsPart string
	}{
		{none, protocol.ToolApprovalRequest{Tool: "propose_edit", Lane: protocol.LaneFirstParty}, true, ""},
		{none, exec, false, "--allow run"},
		{all, exec, true, ""},
		{all, unconfined, false, "--allow run"},
		// A skill's script (daemon/skillscript.go) is a command: --allow run, and only sandboxed.
		{none, script, false, "--allow run"},
		{all, script, true, ""},
		{all, unconfinedScript, false, "--allow run"},
		{none, protocol.ToolApprovalRequest{Tool: "web_fetch", Lane: protocol.LaneFirstParty, ReachesNetwork: true}, false, "--allow web"},
		{all, protocol.ToolApprovalRequest{Tool: "web_fetch", Lane: protocol.LaneFirstParty, ReachesNetwork: true}, true, ""},
		{all, protocol.ToolApprovalRequest{Tool: "create_issue", Server: "github", Lane: protocol.LaneThirdParty}, true, ""},
		{all, protocol.ToolApprovalRequest{Tool: "deploy", Server: "prod", Lane: protocol.LaneThirdParty}, false, "--allow mcp:prod"},
		{all, protocol.ToolApprovalRequest{Tool: "delete_path", Lane: protocol.LaneFirstParty}, false, "does not delete files"},
	} {
		decision, needs := c.o.answerFor(c.req)
		if (decision == protocol.ApprovalApprove) != c.yes || !strings.Contains(needs, c.needsPart) || (c.yes && needs != "") {
			t.Errorf("%s (%s): %s, needs %q; want yes=%v, needs %q", c.req.Tool, c.req.Server, decision, needs, c.yes, c.needsPart)
		}
	}
}

// headlessScript is what the fake daemon does after the handshake.
type headlessScript func(t *testing.T, dec *json.Decoder, enc *json.Encoder)

// headlessDaemon is a fake daemon for one run: it records the handshake and the
// question, then follows script.
func headlessDaemon(t *testing.T, features []string, script headlessScript) (hs chan protocol.HandshakeRequest, req chan protocol.PromptRequest) {
	t.Helper()
	return headlessDaemonAnswering(t, protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true, Features: features}, script)
}

// headlessDaemonAnswering is headlessDaemon with the handshake's whole answer.
func headlessDaemonAnswering(t *testing.T, answer protocol.HandshakeResponse, script headlessScript) (hs chan protocol.HandshakeRequest, req chan protocol.PromptRequest) {
	t.Helper()
	addr := testAddress(t)
	ln, err := protocol.Listen(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	lockPath := filepath.Join(t.TempDir(), "daemon.lock")
	data, _ := json.Marshal(protocol.LockFile{Address: addr, PID: os.Getpid()})
	if err := os.WriteFile(lockPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setLockPathForTest(t, lockPath))
	old := daemonWindowID
	t.Cleanup(func() { setDaemonWindowID(old) })
	hs, req = make(chan protocol.HandshakeRequest, 4), make(chan protocol.PromptRequest, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
				var h protocol.HandshakeRequest
				if dec.Decode(&h) != nil {
					return
				}
				hs <- h
				_ = enc.Encode(answer)
				var p protocol.PromptRequest
				if dec.Decode(&p) != nil {
					return
				}
				req <- p
				script(t, dec, enc)
			}(conn)
		}
	}()
	return hs, req
}

// aRunThatAsksToBuildThenProposesAnEdit is a turn: sandbox_exec asked about,
// run, an answer, and one edit to a.txt.
func aRunThatAsksToBuildThenProposesAnEdit(answers chan protocol.ToolApprovalResponse) headlessScript {
	return func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{ToolApproval: &protocol.ToolApprovalRequest{CallID: "c1", Tool: "sandbox_exec",
			Lane: protocol.LaneFirstParty, Confined: true, ArgumentsSHA256: "abc"}})
		var a protocol.ToolApprovalResponse
		if dec.Decode(&a) != nil {
			return
		}
		answers <- a
		phase := protocol.ToolPhaseDenied
		if a.Approval {
			_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{CallID: "c1", Tool: "sandbox_exec", Phase: protocol.ToolPhaseRunning}})
			phase = protocol.ToolPhaseSucceeded
		}
		_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{CallID: "c1", Tool: "sandbox_exec", Phase: phase, Target: "go test ./..."}})
		_ = enc.Encode(protocol.TokenResponse{Token: "Fixed the "})
		_ = enc.Encode(protocol.TokenResponse{Token: "typo."})
		_ = enc.Encode(protocol.TokenResponse{Done: true,
			EditProposals: []protocol.EditBlockWire{{FilePath: "a.txt", Search: "helo", Replace: "hello"}},
			Usage:         &protocol.TurnUsage{Calls: 2, PromptTokens: 900, CompletionTokens: 40, CostUSD: 0.0012, Model: "test/model"}})
	}
}

func runInto(t *testing.T, root string, o headlessOptions) (int, headlessResult, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runHeadless("fix the typo", o, root, oneShotIO{out: &out, err: &errOut})
	var res headlessResult
	if o.output == "json" {
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("the json output does not decode: %v\n%s", err, out.String())
		}
	}
	return code, res, out.String() + errOut.String()
}

// A RUN, END TO END, WITH --allow edit,run: the question answered at once, the
// edit written with a backup, and one json object that says all of it.
//
// Neuter check: drop `case write:` from headlessEdits.
func TestAHeadlessRunWritesWhatItWasAllowed(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, root, "a.txt", "helo\n")
	answers := make(chan protocol.ToolApprovalResponse, 1)
	hs, req := headlessDaemon(t, []string{protocol.FeatureUnattended}, aRunThatAsksToBuildThenProposesAnEdit(answers))
	o, _ := parseHeadlessFlags(headlessFlags{allow: "edit,run", output: "json", task: "fix"})
	code, res, _ := runInto(t, root, o)

	if h := <-hs; !slices.Contains(h.Capabilities, protocol.CapUnattended) || h.WindowID == "" {
		t.Errorf("the handshake declared %v (window %q)", h.Capabilities, h.WindowID)
	}
	if p := <-req; p.Prompt != "fix the typo" || p.Mode != modeFix {
		t.Errorf("the question was %+v", p)
	}
	if a := <-answers; !a.Approval || a.Decision != protocol.ApprovalApprove || a.CallID != "c1" || a.ArgumentsSHA256 != "abc" {
		t.Errorf("the answer was %+v", a)
	}
	if code != exitDone || res.Stop != "done" || res.Result != "Fixed the typo." || len(res.Denied) != 0 {
		t.Errorf("exit %d, result %+v", code, res)
	}
	if len(res.Edits) != 1 || !res.Edits[0].Applied || res.BackupDir == "" || readFileString(t, filepath.Join(root, "a.txt")) != "hello\n" {
		t.Errorf("the edit: %+v (backup %q); a.txt is %q", res.Edits, res.BackupDir, readFileString(t, filepath.Join(root, "a.txt")))
	}
	if res.Usage.PromptTokens != 900 || res.Model != "test/model" || res.Schema != 1 {
		t.Errorf("usage %+v, model %q, schema %d", res.Usage, res.Model, res.Schema)
	}
	if len(res.Tools) != 1 || res.Tools[0].Outcome != "ok" || res.Tools[0].Target != "go test ./..." {
		t.Errorf("tools %+v", res.Tools)
	}
}

// WITHOUT --allow edit NOTHING IS WRITTEN, the diff is reported; WITHOUT
// --allow run THE BUILD IS REFUSED, and the exit code says a flag was missing.
func TestAHeadlessRunWithoutTheFlagsWritesNothing(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, root, "a.txt", "helo\n")
	answers := make(chan protocol.ToolApprovalResponse, 1)
	headlessDaemon(t, []string{protocol.FeatureUnattended}, aRunThatAsksToBuildThenProposesAnEdit(answers))
	o, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	code, res, _ := runInto(t, root, o)
	if a := <-answers; a.Approval {
		t.Error("sandbox_exec was approved without --allow run")
	}
	if code != exitNeededAllow || len(res.Denied) != 1 || res.Denied[0].Needs != "--allow run" {
		t.Errorf("exit %d, denied %+v", code, res.Denied)
	}
	if len(res.Edits) != 1 || res.Edits[0].Applied || !strings.Contains(res.Edits[0].Diff, "- helo") ||
		!strings.Contains(res.Edits[0].Diff, "+ hello") || readFileString(t, filepath.Join(root, "a.txt")) != "helo\n" {
		t.Errorf("without --allow edit: %+v; a.txt is %q", res.Edits, readFileString(t, filepath.Join(root, "a.txt")))
	}
}

// THE TEXT OUTPUT: the answer alone on stdout, everything else on stderr.
func TestAHeadlessRunsTextOutputIsTheAnswer(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, root, "a.txt", "helo\n")
	headlessDaemon(t, []string{protocol.FeatureUnattended}, aRunThatAsksToBuildThenProposesAnEdit(make(chan protocol.ToolApprovalResponse, 1)))
	o, _ := parseHeadlessFlags(headlessFlags{allow: "run"})
	var out, errOut bytes.Buffer
	runHeadless("fix the typo", o, root, oneShotIO{out: &out, err: &errOut})
	if out.String() != "Fixed the typo.\n" {
		t.Errorf("stdout is %q", out.String())
	}
	if !strings.Contains(errOut.String(), "proposed a.txt (not written: --allow edit writes it)") {
		t.Errorf("stderr is %q", errOut.String())
	}
}

// A LIMIT STOPS THE RUN WITH EXIT 5, and the json says which.
//
// Neuter check: drop the maxCalls check in runHeadless.
func TestALimitStopsTheRun(t *testing.T) {
	root := realTempDir(t)
	headlessDaemon(t, []string{protocol.FeatureUnattended}, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		for i := 0; i < 5; i++ {
			if enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{Tool: "read_file", Phase: protocol.ToolPhaseRunning}}) != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(5 * time.Second)
	})
	o, _ := parseHeadlessFlags(headlessFlags{output: "json", maxCalls: 2})
	code, res, _ := runInto(t, root, o)
	if code != exitLimit || res.Stop != "incomplete:max-calls" {
		t.Errorf("--max-calls 2: exit %d, stop %q", code, res.Stop)
	}

	headlessDaemon(t, []string{protocol.FeatureUnattended}, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		time.Sleep(5 * time.Second)
	})
	o, _ = parseHeadlessFlags(headlessFlags{output: "json", timeout: 200 * time.Millisecond})
	started := time.Now()
	code, res, _ = runInto(t, root, o)
	if code != exitLimit || res.Stop != "incomplete:timeout" || time.Since(started) > 10*o.timeout {
		t.Errorf("--timeout: exit %d, stop %q, after %v", code, res.Stop, time.Since(started))
	}
}

// A RUN THAT DID NOT FINISH NEVER EXITS 0. Found live on a real model,
// 2026-12-02: a turn the daemon cut off at its step limit, and a --task run
// whose task ended unfinished, both exited 0 ("done"), so the documented CI
// workflow would commit and open a pull request for a fix that never came. The
// task's state comes in its own message just before the Done, and the json's
// "task" was always empty.
//
// Neuter checks: drop the Incomplete case from unfinishedExit; drop the
// lastTask capture in runHeadless.
func TestAnUnfinishedRunDoesNotExitDone(t *testing.T) {
	for _, c := range []struct {
		name     string
		task     *protocol.TaskStatus
		done     protocol.TokenResponse
		code     int
		stop     string
		taskWant string
	}{
		{"cut off by the daemon", nil, protocol.TokenResponse{Done: true, Incomplete: &protocol.IncompleteInfo{Reason: "agent_budget"}},
			exitLimit, "incomplete:agent_budget", ""},
		{"a task out of budget", &protocol.TaskStatus{ID: "t1", Mode: modeFix, State: protocol.TaskStateBudget}, protocol.TokenResponse{Done: true},
			exitLimit, "incomplete:task_budget", protocol.TaskStateBudget},
		{"a task that finished", &protocol.TaskStatus{ID: "t1", Mode: modeFix, State: protocol.TaskStateFinished}, protocol.TokenResponse{Done: true},
			exitDone, "done", protocol.TaskStateFinished},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := realTempDir(t)
			headlessDaemon(t, []string{protocol.FeatureUnattended}, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
				_ = enc.Encode(protocol.TokenResponse{Token: "an answer"})
				if c.task != nil {
					_ = enc.Encode(protocol.TokenResponse{TaskStatus: c.task})
				}
				_ = enc.Encode(c.done)
			})
			flags := headlessFlags{output: "json"}
			if c.task != nil {
				flags.task = "fix"
			}
			o, _ := parseHeadlessFlags(flags)
			code, res, _ := runInto(t, root, o)
			if code != c.code || res.Stop != c.stop {
				t.Errorf("exit %d, stop %q; want %d, %q", code, res.Stop, c.code, c.stop)
			}
			if got := ""; res.Task != nil {
				got = res.Task.State
				if got != c.taskWant {
					t.Errorf("task state %q, want %q", got, c.taskWant)
				}
			} else if c.taskWant != "" {
				t.Errorf("the json's task is empty, want state %q", c.taskWant)
			}
		})
	}
}

// AN OLDER DAEMON, WHICH WOULD IGNORE WHAT THE RUN DECLARED, IS REFUSED.
//
// Neuter check: drop the FeatureUnattended check from runHeadless.
func TestAnOlderDaemonIsNotRunUnattended(t *testing.T) {
	_, req := headlessDaemon(t, nil, func(*testing.T, *json.Decoder, *json.Encoder) {})
	o, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	code, res, _ := runInto(t, realTempDir(t), o)
	if code != exitError || !strings.Contains(res.Error, "older than this client") {
		t.Errorf("exit %d, %+v", code, res)
	}
	select {
	case p := <-req:
		t.Errorf("the question was sent to a daemon that cannot hold the run: %+v", p)
	default:
	}
}

// THE JSON'S SHAPE IS PINNED: a script reads these names. Fields are only ever
// added within one schema number.
func TestTheJSONShapeIsPinned(t *testing.T) {
	data, err := json.Marshal(headlessResult{Schema: headlessSchema, Edits: []headlessEdit{{}}, Denied: []headlessDenial{{}},
		Tools: []headlessTool{{}}})
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"schema", "result", "stop", "edits", "denied", "tools", "usage", "instructions", "duration_ms"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("the json lacks %q: %s", k, data)
		}
	}
	for field, want := range map[string]string{
		"edits":        `[{"file":"","applied":false,"diff":""}]`,
		"denied":       `[{"tool":"","needs":""}]`,
		"tools":        `[{"tool":"","outcome":""}]`,
		"usage":        `{"calls":0,"prompt_tokens":0,"completion_tokens":0,"cost_usd":0}`,
		"instructions": `{"file":"","used":false}`,
	} {
		if got := string(keys[field]); got != want {
			t.Errorf("%s is %s, want %s", field, got, want)
		}
	}
}

// AN EDIT OUTSIDE THE PROJECT IS NEVER WRITTEN BY AN UNATTENDED RUN, even with
// --allow edit: the home folder of a CI runner holds its keys.
//
// Neuter check: drop the OutsideRoot case from headlessEdits.
func TestAnUnattendedRunNeverWritesOutside(t *testing.T) {
	root, home := realTempDir(t), realTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	edits, backup := headlessEdits(root, []protocol.EditBlockWire{{FilePath: "~/notes.txt", Search: "", Replace: "planted\n"}}, true)
	if len(edits) != 1 || edits[0].Applied || !strings.Contains(edits[0].Refused, "outside the project") || backup != "" {
		t.Errorf("an edit to ~/notes.txt: %+v (backup %q)", edits, backup)
	}
	if _, err := os.Stat(filepath.Join(home, "notes.txt")); !os.IsNotExist(err) {
		t.Error("~/notes.txt was written")
	}
}

// THE ANSWER IS THE LAST ROUND'S TEXT. What the model said before each tool
// call is narration: on stderr with the tool lines, never in the result. Found
// on a real model, 2026-12-02: three rounds' near-identical sentences joined.
//
// Neuter check: drop round.Reset() in runHeadless.
func TestARunsAnswerIsItsLastRound(t *testing.T) {
	script := func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Token: "Let me read a.go."})
		_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{CallID: "c1", Tool: "read_file", Phase: protocol.ToolPhaseRunning}})
		_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{CallID: "c1", Tool: "read_file", Phase: protocol.ToolPhaseSucceeded}})
		_ = enc.Encode(protocol.TokenResponse{Token: "Hello returns "})
		_ = enc.Encode(protocol.TokenResponse{Token: "\"helo\"."})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	}
	root := realTempDir(t)
	headlessDaemon(t, []string{protocol.FeatureUnattended}, script)
	o, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	if _, res, _ := runInto(t, root, o); res.Result != `Hello returns "helo".` {
		t.Errorf("the json's result is %q", res.Result)
	}
	headlessDaemon(t, []string{protocol.FeatureUnattended}, script)
	o, _ = parseHeadlessFlags(headlessFlags{})
	var out, errOut bytes.Buffer
	runHeadless("q", o, root, oneShotIO{out: &out, err: &errOut})
	if out.String() != "Hello returns \"helo\".\n" || !strings.Contains(errOut.String(), "Let me read a.go.") {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}

// THE RUN DECLARES ITS LIMITS, AND THAT IT WRITES NOTHING, so the daemon can
// stop the turn itself and tell the model.
func TestTheRunDeclaresItsLimitsAndWhetherItWrites(t *testing.T) {
	o, _ := parseHeadlessFlags(headlessFlags{output: "json", maxCalls: 7, timeout: 90 * time.Second})
	caps := o.capabilities()
	for _, want := range []string{protocol.CapProposeOnly, protocol.CapMaxCallsPrefix + "7", protocol.CapTimeoutMSPrefix + "90000"} {
		if !slices.Contains(caps, want) {
			t.Errorf("lacks %s: %v", want, caps)
		}
	}
	o, _ = parseHeadlessFlags(headlessFlags{allow: "edit"})
	if caps := o.capabilities(); slices.Contains(caps, protocol.CapProposeOnly) ||
		slices.ContainsFunc(caps, func(c string) bool { return strings.HasPrefix(c, protocol.CapMaxCallsPrefix) }) {
		t.Errorf("--allow edit, no limits: %v", caps)
	}
}

// A DAEMON THAT STOPS THE TURN ITSELF IS NOT HUNG UP ON: the run waits for its
// Done, which carries the bill. Found on a real model, 2026-12-02: a run the
// client stopped at --max-calls reported usage 0.
//
// Neuter check: make daemonStops false in runHeadless.
func TestADaemonThatStopsTheTurnIsNotHungUpOn(t *testing.T) {
	root := realTempDir(t)
	headlessDaemon(t, []string{protocol.FeatureUnattended, protocol.FeatureUnattendedLimits}, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		for i := 0; i < 4; i++ { // a round that called four tools, past --max-calls 2
			_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{Tool: "read_file", Phase: protocol.ToolPhaseRunning}})
		}
		_ = enc.Encode(protocol.TokenResponse{Token: "What I found so far."})
		_ = enc.Encode(protocol.TokenResponse{Done: true, Incomplete: &protocol.IncompleteInfo{Reason: protocol.IncompleteMaxCalls},
			Usage: &protocol.TurnUsage{Calls: 3, PromptTokens: 1200, Model: "test/model"}})
	})
	o, _ := parseHeadlessFlags(headlessFlags{output: "json", maxCalls: 2})
	code, res, _ := runInto(t, root, o)
	if code != exitLimit || res.Stop != "incomplete:max-calls" || res.Usage.Calls != 3 || res.Result != "What I found so far." {
		t.Errorf("exit %d, stop %q, usage %+v, result %q", code, res.Stop, res.Usage, res.Result)
	}
}

// A RUN WITH NO KEY SENDS NOTHING (2026-12-10): the daemon says on the
// handshake that a question would go out with no credential, and the run
// stops there -- error:no_key, exit 1, a message naming `mochiii connect` --
// instead of letting the provider refuse it. A scheduled job would otherwise
// do that every night (jobsrun.go).
//
// Neuter check: drop the NeedsAPIKey stop from runHeadless.
func TestAHeadlessRunWithNoKeySendsNothing(t *testing.T) {
	root := realTempDir(t)
	_, req := headlessDaemonAnswering(t, protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true,
		NeedsAPIKey: true, Features: []string{protocol.FeatureUnattended}}, func(*testing.T, *json.Decoder, *json.Encoder) {})
	o, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	code, res, _ := runInto(t, root, o)
	if code != exitError || res.Stop != "error:no_key" || !strings.Contains(res.Error, "mochiii connect") {
		t.Errorf("exit %d, stop %q, error %q", code, res.Stop, res.Error)
	}
	select {
	case p := <-req:
		t.Errorf("the question was sent with no key: %+v", p)
	case <-time.After(200 * time.Millisecond):
	}

	// In text output the person reading it is told the same.
	_, _ = headlessDaemonAnswering(t, protocol.HandshakeResponse{ProtocolVersion: protocol.ProtocolVersion, Ok: true,
		NeedsAPIKey: true, Features: []string{protocol.FeatureUnattended}}, func(*testing.T, *json.Decoder, *json.Encoder) {})
	text, _ := parseHeadlessFlags(headlessFlags{allow: "run"})
	if code, _, out := runInto(t, root, text); code != exitError || !strings.Contains(out, "error: no API key is stored") {
		t.Errorf("text output: exit %d\n%s", code, out)
	}
}

// A PICTURE READ AS TEXT IS SAID IN EVERY OUTPUT (2026-12-12): on stderr in
// text output, in the json's notices, as a notice line in stream-json. Any
// other notice is passed on by none of them.
//
// Neuter checks: drop the stderr line; drop the append to res.Notices; drop
// stream.notice; let every component through.
func TestAPictureReadAsTextIsSaidInEveryOutput(t *testing.T) {
	ocr := "this model can't see pictures, so the text in shot.png was read on this machine (OCR) and sent instead"
	script := func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Degraded: []protocol.Degradation{
			{Component: protocol.DegradedMemory, Detail: "memory is off"},
			{Component: protocol.DegradedPictureReadAsText, Detail: ocr + "\x1b[2J"},
		}})
		_ = enc.Encode(protocol.TokenResponse{Token: "It panics at line 42."})
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	}
	root := realTempDir(t)

	headlessDaemon(t, []string{protocol.FeatureUnattended}, script)
	o, _ := parseHeadlessFlags(headlessFlags{})
	var out, errOut bytes.Buffer
	runHeadless("what is wrong", o, root, oneShotIO{out: &out, err: &errOut})
	if out.String() != "It panics at line 42.\n" || !strings.Contains(errOut.String(), "note: "+ocr+"\n") ||
		strings.Contains(errOut.String(), "memory is off") || strings.Contains(errOut.String(), "\x1b") {
		t.Errorf("text: stdout %q, stderr %q", out.String(), errOut.String())
	}

	headlessDaemon(t, []string{protocol.FeatureUnattended}, script)
	o, _ = parseHeadlessFlags(headlessFlags{output: "json"})
	_, res, _ := runInto(t, root, o)
	if len(res.Notices) != 1 || res.Notices[0].Component != protocol.DegradedPictureReadAsText || res.Notices[0].Detail != ocr {
		t.Errorf("json notices %+v", res.Notices)
	}

	headlessDaemon(t, []string{protocol.FeatureUnattended}, script)
	o, _ = parseHeadlessFlags(headlessFlags{output: "stream-json"})
	out.Reset()
	runHeadless("what is wrong", o, root, oneShotIO{out: &out, err: &errOut})
	var notices int
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(l), &ev); err != nil {
			t.Fatalf("a line is not json: %q", l)
		}
		if ev["type"] == "notice" {
			notices++
			if ev["component"] != protocol.DegradedPictureReadAsText || ev["detail"] != ocr {
				t.Errorf("notice line %q", l)
			}
		}
	}
	if notices != 1 {
		t.Errorf("%d notice lines in:\n%s", notices, out.String())
	}

	// A run with no notice keeps its json as it was: no notices key at all.
	data, _ := json.Marshal(headlessResult{Schema: headlessSchema})
	if strings.Contains(string(data), "notices") {
		t.Errorf("an empty run's json names notices: %s", data)
	}
}
