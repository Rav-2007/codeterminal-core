package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mochiii/protocol"
)

// The headless leftovers (2026-12-07): --max-tokens, --max-usd, --output
// stream-json, text piped in, and --keep-daemon.

// THE NEW FLAGS ARE CHECKED, MAKE A RUN HEADLESS, AND ARE DECLARED.
//
// Neuter check: drop the CapMaxUSDMicrosPrefix append in capabilities.
func TestTheSpendFlagsAreCheckedAndDeclared(t *testing.T) {
	for _, f := range []headlessFlags{{maxTokens: -1}, {maxUSD: -0.5}, {maxUSD: math.NaN()}, {maxUSD: math.Inf(1)},
		{maxUSD: 1e-9}, {output: "yaml"}} {
		if _, err := parseHeadlessFlags(f); err == nil {
			t.Errorf("%+v was accepted", f)
		}
	}
	for _, f := range []headlessFlags{{maxTokens: 5}, {maxUSD: 0.5}, {keepDaemon: true}} {
		if !f.any() {
			t.Errorf("%+v does not make a run headless", f)
		}
	}
	o, err := parseHeadlessFlags(headlessFlags{maxTokens: 200000, maxUSD: 0.25, output: "stream-json"})
	if err != nil {
		t.Fatal(err)
	}
	caps := o.capabilities()
	for _, want := range []string{protocol.CapMaxTokensPrefix + "200000", protocol.CapMaxUSDMicrosPrefix + "250000"} {
		if !slices.Contains(caps, want) {
			t.Errorf("capabilities %v lack %q", caps, want)
		}
	}
	if !o.machine() || o.output != "stream-json" {
		t.Errorf("stream-json read as %+v", o)
	}
}

// A CAP, OR TEXT PIPED IN, IS NEVER SENT TO A DAEMON THAT WOULD IGNORE IT: the
// run would be uncapped, or the text silently dropped.
//
// Neuter checks: drop the FeatureUnattendedSpend check; drop the
// FeatureAttachedOutput check.
func TestAnOlderDaemonIsNotTrustedWithCapsOrPipedText(t *testing.T) {
	for name, o := range map[string]headlessOptions{
		"--max-tokens": {output: "json", maxTokens: 10},
		"--max-usd":    {output: "json", maxUSD: 1},
		"piped text":   {output: "json", piped: "FAIL TestX"},
	} {
		t.Run(name, func(t *testing.T) {
			headlessDaemon(t, []string{protocol.FeatureUnattended}, aRunThatAsksToBuildThenProposesAnEdit(make(chan protocol.ToolApprovalResponse, 1)))
			code, res, _ := runInto(t, realTempDir(t), o)
			if code != exitError || res.Stop != "error:daemon" || !strings.Contains(res.Error, "older") {
				t.Errorf("exit %d, %+v", code, res)
			}
		})
	}
}

// PIPED TEXT GOES WITH THE QUESTION, as /stdin.
//
// Neuter check: drop Attached from runHeadless's PromptRequest.
func TestPipedTextGoesWithTheQuestion(t *testing.T) {
	_, req := headlessDaemon(t, []string{protocol.FeatureUnattended, protocol.FeatureAttachedOutput},
		aRunThatAsksToBuildThenProposesAnEdit(make(chan protocol.ToolApprovalResponse, 1)))
	runInto(t, realTempDir(t), headlessOptions{output: "json", piped: "--- FAIL: TestX"})
	if p := <-req; len(p.Attached) != 1 || p.Attached[0].Command != "/stdin" || p.Attached[0].Output != "--- FAIL: TestX" {
		t.Errorf("attached %+v", p.Attached)
	}
}

// --output stream-json IS ONE JSON OBJECT PER LINE, in the order things
// happened, the result last -- also when the run fails -- and nothing else on
// stdout.
//
// Neuter checks: drop stream.tool from the activity case; drop the
// stream-json case from finish.
func TestStreamJSONIsOneEventPerLine(t *testing.T) {
	headlessDaemon(t, []string{protocol.FeatureUnattended}, aRunThatAsksToBuildThenProposesAnEdit(make(chan protocol.ToolApprovalResponse, 1)))
	var out, errOut bytes.Buffer
	o, _ := parseHeadlessFlags(headlessFlags{allow: "run", output: "stream-json"})
	code := runHeadless("fix it", o, realTempDir(t), oneShotIO{out: &out, err: &errOut})
	var types []string
	var last map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("a line is not JSON: %q (%v)", line, err)
		}
		types = append(types, ev["type"].(string))
		last = ev
	}
	want := "start tool tool text text result"
	if got := strings.Join(types, " "); got != want {
		t.Errorf("events %q, want %q", got, want)
	}
	if last["stop"] != "done" || last["result"] != "Fixed the typo." || code != exitDone {
		t.Errorf("the result line %v, exit %d", last, code)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr was written: %q", errOut.String())
	}

	// A run that fails still ends with its result line.
	out.Reset()
	code = runHeadless("fix it", headlessOptions{output: "stream-json", maxTokens: 5}, realTempDir(t), oneShotIO{out: &out, err: &errOut})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if code != exitError || !strings.Contains(lines[len(lines)-1], `"type":"result"`) || !strings.Contains(lines[len(lines)-1], `"stop":"error:daemon"`) {
		t.Errorf("a failed run: exit %d, %q", code, out.String())
	}
}

// PIPED TEXT KEEPS ITS END, says what was left out, starts on a whole
// character, and a pipe that is slow to start is waited for, saying so once.
//
// Neuter checks: keep the head instead of the tail; drop the waiting line.
func TestPipedTextKeepsItsEnd(t *testing.T) {
	long := strings.Repeat("é line of build output\n", 2000) + "--- FAIL: TestTheEnd\n"
	got := pipedTail(strings.NewReader(long), time.Hour, io.Discard)
	if !strings.HasSuffix(got, "--- FAIL: TestTheEnd\n") || !strings.HasPrefix(got, "[the first ") || len(got) > 8<<10 {
		t.Errorf("kept %d bytes, starting %q", len(got), got[:min(80, len(got))])
	}
	if body := got[strings.Index(got, "\n")+1:]; !utf8.ValidString(body) || strings.HasPrefix(body, "\uFFFD") {
		t.Errorf("the kept part does not start on a whole character: %q", body[:min(24, len(body))])
	}
	// The cut lands inside "é": its second byte is not kept on its own.
	split := pipedTail(strings.NewReader("é"+strings.Repeat("a", pipedKeepBytes-1)), time.Hour, io.Discard)
	if body := split[strings.Index(split, "\n")+1:]; strings.HasPrefix(body, "\uFFFD") || !strings.HasPrefix(body, "aaa") {
		t.Errorf("a character split by the cut: %q", body[:min(8, len(body))])
	}
	if got := pipedTail(strings.NewReader("short\n"), time.Hour, io.Discard); got != "short\n" {
		t.Errorf("a short text came back as %q", got)
	}
	if got := pipedTail(strings.NewReader(" \n\t"), time.Hour, io.Discard); got != "" {
		t.Errorf("blank text came back as %q", got)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	done := make(chan string, 1)
	go func() { done <- pipedTail(r, 20*time.Millisecond, &said) }()
	time.Sleep(100 * time.Millisecond)
	_, _ = w.Write([]byte("late output\n"))
	_ = w.Close()
	if got := <-done; got != "late output\n" {
		t.Errorf("a slow pipe gave %q", got)
	}
	if !strings.Contains(said.String(), "waiting for the text piped") || strings.Count(said.String(), "\n") != 1 {
		t.Errorf("the wait was said as %q", said.String())
	}
}

// ONLY A PIPE OR A FILE IS READ: a device (a terminal, /dev/null) never.
//
// Neuter check: make pipedSource answer true.
func TestOnlyAPipeOrAFileIsRead(t *testing.T) {
	file := writeTempFile(t, realTempDir(t), "log.txt", "from a file\n")
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got := readPipedInput(f, time.Hour, io.Discard); got != "from a file\n" {
		t.Errorf("a file gave %q", got)
	}
	for mode, read := range map[os.FileMode]bool{os.ModeNamedPipe: true, 0o644: true,
		os.ModeDevice | os.ModeCharDevice: false, os.ModeSocket: false, os.ModeDir: false} {
		if pipedSource(mode) != read {
			t.Errorf("mode %v: read %t", mode, !read)
		}
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if got := readPipedInput(null, time.Hour, io.Discard); got != "" {
		t.Errorf("the null device gave %q", got)
	}
}

// A CAPPED --task RUN IS ENDED BY A DAEMON THAT HOLDS TASKS TO ITS LIMITS,
// so its bill is kept; against an older daemon the client still hangs up.
//
// Neuter check: drop the FeatureUnattendedSpend condition from daemonStops.
func TestATaskRunLetsTheDaemonEndItAtItsLimits(t *testing.T) {
	script := func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		for i := 0; i < 3; i++ {
			_ = enc.Encode(protocol.TokenResponse{ToolActivity: &protocol.ToolActivity{CallID: "c", Tool: "read_file", Phase: protocol.ToolPhaseRunning}})
		}
		// The daemon's answer comes after a moment, as a wrap-up call's does: a
		// client that hangs up at its own count has gone by then.
		time.Sleep(150 * time.Millisecond)
		_ = enc.Encode(protocol.TokenResponse{Token: "What was done."})
		_ = enc.Encode(protocol.TokenResponse{Done: true, Incomplete: &protocol.IncompleteInfo{Reason: protocol.IncompleteMaxCalls},
			Usage: &protocol.TurnUsage{Calls: 4, PromptTokens: 800}})
	}
	for _, tc := range []struct {
		features []string
		billed   bool
	}{
		{[]string{protocol.FeatureUnattended, protocol.FeatureUnattendedLimits, protocol.FeatureUnattendedSpend}, true},
		{[]string{protocol.FeatureUnattended, protocol.FeatureUnattendedLimits}, false},
	} {
		headlessDaemon(t, tc.features, script)
		code, res, _ := runInto(t, realTempDir(t), headlessOptions{output: "json", task: modeFix, maxCalls: 1})
		if code != exitLimit || res.Stop != "incomplete:max-calls" || (res.Usage.Calls == 4) != tc.billed {
			t.Errorf("features %v: exit %d, stop %q, usage %+v", tc.features, code, res.Stop, res.Usage)
		}
	}
}

// A RUN STOPS THE DAEMON IT STARTED, unless kept; never one it did not start;
// and a stop that fails is said, not fatal.
//
// Neuter check: drop `!started ||` from afterRun.
func TestARunStopsOnlyTheDaemonItStarted(t *testing.T) {
	for _, tc := range []struct {
		started, keep, stops bool
	}{{true, false, true}, {true, true, false}, {false, false, false}} {
		stopped := false
		afterRun(tc.started, tc.keep, func(io.Writer) error { stopped = true; return nil }, io.Discard)
		if stopped != tc.stops {
			t.Errorf("started %t keep %t: stopped %t", tc.started, tc.keep, stopped)
		}
	}
	var said bytes.Buffer
	afterRun(true, false, func(io.Writer) error { return errors.New("it would not stop") }, &said)
	if !strings.Contains(said.String(), "was not stopped: it would not stop") {
		t.Errorf("a failed stop said %q", said.String())
	}
}
