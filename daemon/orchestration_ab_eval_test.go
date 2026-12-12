//go:build eval

// DOES THE PIPELINE EARN ITS COST?
//
// Every measurement so far established that orchestration WORKS: phases run,
// scoping holds, nobody's output is discarded. None of it established that the
// answers are BETTER, and a four-phase turn takes 6-7 minutes and roughly four
// times the model calls of a single agent. A feature that is correct and not
// worth its price is still not worth its price.
//
// THE DESIGN PROBLEM THIS HARNESS EXISTS TO AVOID. The naive A/B -- pipeline
// against a single agent on default settings -- is rigged and would flatter the
// pipeline. The single agent gets max_iterations; the pipeline gets
// max_iterations PER PHASE. Any win it showed could be "more compute produces
// better answers", which is uninteresting and tells you nothing about whether
// the STRUCTURE is worth anything.
//
// So the single-agent arm is BUDGET-MATCHED: it gets the pipeline's whole-turn
// ceiling as its own max_iterations. Both arms may then spend the same number of
// model calls, and the only remaining difference is how the work is organised.
//
// A third arm runs a two-phase pipeline, because "four phases is too much but
// two earns it" is an actionable answer and a straight win/lose verdict is not.
//
// Run:
//
//	export MOCHIII_API_BASE=https://openrouter.ai/api/v1 MOCHIII_API_KEY=...
//	export MOCHIII_HELPER_BIN=$PWD/dist/mochiii-helper
//	go test -tags eval -run TestOrchestrationEarnsItsCost -v -timeout 90m ./daemon
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// The decision rule, written down BEFORE the first run.
//
// Same discipline as every other gate in this repo: the consequence of a result
// is decided in advance, so the number cannot be reinterpreted after it lands.
// ---------------------------------------------------------------------------

const decisionRule = `
DECIDED BEFORE THE RUN:

  An arm EARNS its cost only if it wins materially more often than it loses on
  blind pairwise judging AND its token cost is proportionate to that margin.

  If the four-phase pipeline does not win more than it loses against a
  BUDGET-MATCHED single agent, the four-phase default is NOT earned, and the
  remedy is to stop recommending it -- not to rerun until it wins. The feature
  is already opt-in (mcp.pipeline unset = single agent), so "not earned" changes
  documentation and defaults, not whether the code ships.

  A tie at materially higher cost counts as a LOSS. Paying more for the same
  answer is not neutral.
`

// ---------------------------------------------------------------------------
// Exact cost, without touching production code.
//
// The daemon already sets stream_options.include_usage (provider.go), so the
// provider emits a final SSE chunk carrying token counts -- the daemon simply
// never parses it. Rather than add a callback through a hot path for the sake
// of a measurement, this harness stands a recording pass-through in front of
// the real provider: it forwards the request untouched, streams the response
// back untouched, and reads the usage chunk out of a copy.
//
// Streamed through rather than buffered, deliberately. Wall-clock is one of the
// costs being measured, and a recorder that collected the whole response before
// replaying it would report a latency the product never has.
// ---------------------------------------------------------------------------

type costRecorder struct {
	mu               sync.Mutex
	calls            int
	promptTokens     int
	completionTokens int
	// What the provider itself reported, when it did: the dollar cost of each
	// call, how much of the prompt was served from its cache, how many of the
	// completion tokens were thinking, and who served it. A price list times a
	// token count is an estimate; these are the bill.
	costUSD         float64
	cachedTokens    int
	reasoningTokens int
	providers       map[string]int
	// perCall is every call in order, with the pipeline phase that made it
	// (phaseOfRequest) -- what shows whether a phase's FIRST call was served
	// from the cache the previous phase warmed, which a trial's totals hide.
	perCall []phaseCall
	// inflight counts calls still being drained -- see snapshot.
	inflight int
	drained  *sync.Cond
	upstream string
	srv      *httptest.Server
}

// usageDetail is one call's usage chunk, as far as the provider filled it in.
type usageDetail struct {
	prompt, completion, cached, reasoning int
	cost                                  float64
	provider                              string
}

// recorded is everything the recorder has counted since the last reset.
type recorded struct {
	calls, prompt, completion, cached, reasoning int
	costUSD                                      float64
	providers                                    map[string]int
	perCall                                      []phaseCall
}

// phaseCall is one model call as the provider billed it.
type phaseCall struct {
	Phase    string `json:"phase,omitempty"`
	Prompt   int    `json:"prompt"`
	Cached   int    `json:"cached"`
	Provider string `json:"provider,omitempty"`
	// OffRole counts the refusals of a tool outside the phase's role that this
	// request carries back to the model ("... is not available to the X step of
	// this task") -- cumulative within a phase, so a phase's last call holds
	// its total. It measures what offering every phase the pipeline's tools
	// costs in wasted calls.
	OffRole int `json:"off_role,omitempty"`
}

// rolePromptMarker finds the specialist that made a request from its role
// prompt ("You are the RESEARCHER for this task"), wherever the request
// carries it -- the system message or the step's own message.
var rolePromptMarker = regexp.MustCompile(`You are the (PLANNER|RESEARCHER|CODER|TESTER) for this task`)

// phaseOfRequest names the pipeline phase a request body came from, or "" for
// the single agent.
func phaseOfRequest(body []byte) string {
	if m := rolePromptMarker.FindSubmatch(body); m != nil {
		return strings.ToLower(string(m[1]))
	}
	return ""
}

func newCostRecorder(t *testing.T, upstream string) *costRecorder {
	t.Helper()
	rec := &costRecorder{upstream: strings.TrimRight(upstream, "/"), providers: map[string]int{}}
	rec.drained = sync.NewCond(&rec.mu)
	rec.srv = httptest.NewServer(http.HandlerFunc(rec.handle))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (r *costRecorder) base() string { return r.srv.URL }

func (r *costRecorder) handle(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.inflight++
	r.mu.Unlock()
	counted := false
	defer func() {
		r.mu.Lock()
		if !counted {
			r.calls++ // a call that failed before a usage chunk still happened
		}
		r.inflight--
		r.drained.Broadcast()
		r.mu.Unlock()
	}()

	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	out, err := http.NewRequestWithContext(req.Context(), req.Method, r.upstream+req.URL.Path, bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			out.Header.Add(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	var seen bytes.Buffer
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			seen.Write(buf[:n])
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			break
		}
	}

	r.account(seen.Bytes(), body)
	counted = true
}

// account counts one call from its whole response stream and its request
// body: the proxy's handle and the transport recorder (recordingTransport)
// both end here. A call whose stream is nil failed before a byte arrived.
func (r *costRecorder) account(stream, body []byte) {
	u := parseUsageDetail(stream)
	seen := bytes.NewBuffer(stream)
	// TASK_EVAL_DUMP_EMPTY=<dir>: keep the raw request and response of a call
	// that brought back neither text nor a tool call -- the reply the loop can
	// only call empty -- so what the provider actually sent can be read.
	if dir := os.Getenv("TASK_EVAL_DUMP_EMPTY"); dir != "" && replyIsEmpty(seen.Bytes()) {
		n := time.Now().UnixNano()
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("empty-%d.request.json", n)), body, 0o600)
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("empty-%d.response.sse", n)), seen.Bytes(), 0o600)
	}
	r.mu.Lock()
	r.calls++
	r.promptTokens += u.prompt
	r.completionTokens += u.completion
	r.cachedTokens += u.cached
	r.reasoningTokens += u.reasoning
	r.costUSD += u.cost
	if u.provider != "" {
		r.providers[u.provider]++
	}
	r.perCall = append(r.perCall, phaseCall{Phase: phaseOfRequest(body), Prompt: u.prompt, Cached: u.cached,
		Provider: u.provider, OffRole: bytes.Count(body, []byte("step of this task"))})
	r.mu.Unlock()
}

// replyIsEmpty reports whether a stream carried no answer text and no tool
// call in any chunk -- what the agent loop sees as an empty reply.
func replyIsEmpty(stream []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		payload, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "data: ")
		if !ok || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string            `json:"content"`
					ToolCalls []json.RawMessage `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		for _, c := range chunk.Choices {
			if strings.TrimSpace(c.Delta.Content) != "" || len(c.Delta.ToolCalls) > 0 {
				return false
			}
		}
	}
	return true
}

// parseUsageDetail reads the stream's usage chunk (the last one wins:
// providers report cumulatively) and the name of the provider that served it.
func parseUsageDetail(stream []byte) usageDetail {
	var u usageDetail
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Provider string `json:"provider"`
			Usage    *struct {
				PromptTokens     int      `json:"prompt_tokens"`
				CompletionTokens int      `json:"completion_tokens"`
				Cost             *float64 `json:"cost"`
				PromptDetails    *struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
				CompletionDetails *struct {
					ReasoningTokens int `json:"reasoning_tokens"`
				} `json:"completion_tokens_details"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Provider != "" {
			u.provider = chunk.Provider
		}
		if chunk.Usage == nil {
			continue
		}
		u.prompt, u.completion = chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens
		u.cost, u.cached, u.reasoning = 0, 0, 0
		if chunk.Usage.Cost != nil {
			u.cost = *chunk.Usage.Cost
		}
		if chunk.Usage.PromptDetails != nil {
			u.cached = chunk.Usage.PromptDetails.CachedTokens
		}
		if chunk.Usage.CompletionDetails != nil {
			u.reasoning = chunk.Usage.CompletionDetails.ReasoningTokens
		}
	}
	return u
}

// snapshot reads the counters.
//
// KNOWN RACE, found 2026-08-29 by TestContextDilutionEarnsItsTokens: handle()
// does its accounting only after the upstream body is fully drained, in the
// httptest server's goroutine, while the caller's streamCompletion returns as
// soon as IT has finished reading. A snapshot taken immediately after the call
// can therefore miss that call's tokens entirely -- in the dilution harness the
// FIRST arm of each pair read 0 every time while the second read a full count,
// which is this race, not a provider that declined to send usage.
//
// FIXED 2026-09-27: handle counts itself in-flight until its accounting is
// done, and snapshot waits (up to drainWait) for every call to be counted. The
// task-success eval turned the tokens into dollars per trial, and a count that
// could miss a trial's last call was no longer good enough.
func (r *costRecorder) snapshot() (calls, prompt, completion int) {
	got := r.detail()
	return got.calls, got.prompt, got.completion
}

// drainWait bounds how long snapshot waits for a call still being drained. A
// provider that keeps a finished stream open that long is counted as it
// stands, rather than hanging the eval.
const drainWait = 10 * time.Second

// detail waits for in-flight calls to be counted, then returns every counter.
func (r *costRecorder) detail() recorded {
	deadline := time.Now().Add(drainWait)
	r.mu.Lock()
	defer r.mu.Unlock()
	for r.inflight > 0 && time.Now().Before(deadline) {
		// Cond has no timed wait; wake periodically to re-check the deadline.
		timer := time.AfterFunc(100*time.Millisecond, func() {
			r.mu.Lock()
			r.drained.Broadcast()
			r.mu.Unlock()
		})
		r.drained.Wait()
		timer.Stop()
	}
	providers := make(map[string]int, len(r.providers))
	for k, v := range r.providers {
		providers[k] = v
	}
	return recorded{calls: r.calls, prompt: r.promptTokens, completion: r.completionTokens,
		cached: r.cachedTokens, reasoning: r.reasoningTokens, costUSD: r.costUSD, providers: providers,
		perCall: append([]phaseCall(nil), r.perCall...)}
}

func (r *costRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls, r.promptTokens, r.completionTokens = 0, 0, 0
	r.cachedTokens, r.reasoningTokens, r.costUSD = 0, 0, 0
	r.providers = map[string]int{}
	r.perCall = nil
}

// ---------------------------------------------------------------------------
// Arms and scenarios.
// ---------------------------------------------------------------------------

// abTurnCeiling is the whole-turn model-call budget EVERY arm gets. The single
// agent is given it as its own max_iterations, which is what makes the
// comparison about structure rather than about compute.
const abTurnCeiling = 24

type armResult struct {
	name             string
	answer           string
	elapsed          time.Duration
	calls            int
	promptTokens     int
	completionTokens int
	toolCalls        int
	incomplete       bool
}

func (a armResult) totalTokens() int { return a.promptTokens + a.completionTokens }

var abScenarios = []struct {
	name   string
	prompt string
}{
	{
		name: "cross_file_mechanism",
		prompt: "In this repository, how does the daemon stop two different processes from applying " +
			"an edit to the same workspace at the same time? Name the specific functions and files, " +
			"and explain what happens to the second process.",
	},
	{
		name: "why_does_this_exist",
		prompt: "In this repository, what is truncateHandoff and what specific failure does it prevent? " +
			"Quote the numbers from its documentation if there are any.",
	},
	{
		name: "trace_a_decision",
		prompt: "In this repository, when the model asks for a tool the user has not pre-approved, " +
			"trace exactly what happens: which function decides, what the user is shown, and what " +
			"happens if nobody answers. Name the files.",
	},
}

// ---------------------------------------------------------------------------
// The judge.
// ---------------------------------------------------------------------------

const judgeSystemPrompt = `You are grading two answers to the same question about a real Go codebase.

Judge ONLY on these, in order:
1. GROUNDEDNESS -- does it name real files, functions and behaviour, rather than plausible-sounding ones? An answer that invents a path or a function name is badly wrong, however well written.
2. CORRECTNESS -- does it actually answer the question asked?
3. SPECIFICITY -- concrete names, paths and mechanisms beat general description.
4. COMPLETENESS -- does it cover what was asked, including the parts that are easy to skip?

Do NOT reward length, formatting, headings, or confident tone. A short precise answer beats a long vague one. Verbosity that repeats itself is a defect, not thoroughness.

Reply in EXACTLY this format and nothing else:
VERDICT: A
REASON: <one sentence naming the specific thing that decided it>

VERDICT must be exactly A, B, or TIE.`

// judge asks the model which answer is better, with the two arms presented in a
// RANDOMISED order and labelled only A and B.
//
// Position is randomised because judges have a measurable preference for
// whichever answer they see first; without it, the arm that happens to be
// printed first wins ties. Which label held which arm is recorded so the
// verdict can be mapped back.
func judge(t *testing.T, apiBase, apiKey, model string, routing providerRouting,
	question string, first, second armResult, rng *rand.Rand) (winner string, reason string) {
	t.Helper()

	firstIsFirst := rng.Intn(2) == 0
	a, b := first, second
	if !firstIsFirst {
		a, b = second, first
	}

	prompt := fmt.Sprintf("QUESTION:\n%s\n\n--- ANSWER A ---\n%s\n\n--- ANSWER B ---\n%s\n",
		question, a.answer, b.answer)

	var out strings.Builder
	_, err := streamCompletion(context.Background(), apiBase, apiKey, model,
		buildChatMessages(judgeSystemPrompt, nil, prompt), nil, routing,
		func(tok string) error { out.WriteString(tok); return nil },
		nil, nil, nil)
	if err != nil {
		t.Logf("  judge call failed: %v", err)
		return "ERROR", err.Error()
	}

	text := out.String()
	verdict := "TIE"
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "VERDICT:") {
			verdict = strings.TrimSpace(strings.TrimPrefix(line, "VERDICT:"))
		}
		if strings.HasPrefix(line, "REASON:") {
			reason = strings.TrimSpace(strings.TrimPrefix(line, "REASON:"))
		}
	}

	switch strings.ToUpper(verdict) {
	case "A":
		return a.name, reason
	case "B":
		return b.name, reason
	default:
		return "TIE", reason
	}
}

// ---------------------------------------------------------------------------
// The test.
// ---------------------------------------------------------------------------

func TestOrchestrationEarnsItsCost(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the live A/B in -short mode")
	}
	apiBase := os.Getenv("MOCHIII_API_BASE")
	apiKey := os.Getenv("MOCHIII_API_KEY")
	if apiBase == "" || apiKey == "" {
		t.Skip("MOCHIII_API_BASE/KEY unset -- this eval makes real billed calls and will not guess")
	}

	cfg, err := LoadConfig("../models.json")
	if err != nil {
		t.Fatalf("loading models.json: %v", err)
	}
	model := cfg.Tiers["primary"].Slug
	routing := cfg.ZDR.resolvedProviderRouting()

	workspace, err := os.Getwd()
	if err != nil {
		t.Fatalf("resolving workspace: %v", err)
	}
	workspace = strings.TrimSuffix(workspace, "/daemon")

	logger := log.New(io.Discard, "", 0) // the arms are noisy; the table is the output
	rs := setupRetrieval(cfg, workspace, false, log.New(os.Stderr, "abeval: ", 0), newActiveEmbedder)
	defer rs.Stop()
	if rs.DisabledReason != "" {
		t.Fatalf("retrieval unavailable (%s) -- run `index .` first", rs.DisabledReason)
	}

	rec := newCostRecorder(t, apiBase)
	rng := rand.New(rand.NewSource(20260826))

	t.Log(decisionRule)
	t.Logf("model=%s  whole-turn ceiling=%d model calls for EVERY arm", model, abTurnCeiling)

	newServer := func(pipeline []string, perPhase int) *Server {
		return &Server{
			apiBase: rec.base(), apiKey: apiKey, workspace: workspace, logger: logger,
			embedder: rs.Embedder, store: rs.Store, lexicalStore: rs.LexicalStore,
			retrievalTopK: rs.TopK, contextBudgetChars: rs.ContextBudgetChars,
			cfg: &Config{MCP: MCPConfig{
				Enabled:  true,
				Pipeline: pipeline,
				Builtin: MCPBuiltinConfig{Tools: map[string]string{
					"read_file": PolicyAllow, "list_directory": PolicyAllow, "search_code": PolicyAllow,
					"propose_edit": PolicyAsk, "sandbox_exec": PolicyAsk,
				}},
				Budget: MCPBudgetConfig{MaxIterations: perPhase, MaxTurnIterations: abTurnCeiling},
			}},
		}
	}

	runArm := func(t *testing.T, name string, pipeline []string, perPhase int, prompt string) armResult {
		t.Helper()
		srv := newServer(pipeline, perPhase)
		registry, _ := srv.buildRegistry(context.Background(), logger, &proposalSink{}, "")
		defer func() { _ = registry.Close() }()

		phases, _ := resolvePipeline(pipeline)
		messages := buildChatMessages(defaultSystemPrompt, nil, prompt)

		var answer strings.Builder
		rec.reset()
		start := time.Now()
		var res agentResult
		var err error
		if len(phases) == 0 {
			res, err = srv.runAgentLoop(context.Background(), time.Now(), registry, model, "auto",
				messages, routing, nil,
				func(tok string) error { answer.WriteString(tok); return nil },
				nil, nil, nil, nil, nil, nil)
		} else {
			res, err = srv.runOrchestrated(context.Background(), time.Now(), registry, model, "auto",
				messages, routing, nil,
				func(tok string) error { answer.WriteString(tok); return nil },
				nil, nil, nil, nil, phases)
		}
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%s arm failed: %v", name, err)
		}
		calls, pt, ct := rec.snapshot()
		return armResult{
			name: name, answer: answer.String(), elapsed: elapsed,
			calls: calls, promptTokens: pt, completionTokens: ct,
			toolCalls: len(res.ToolSignatures), incomplete: res.Incomplete != nil,
		}
	}

	type tally struct{ wins, losses, ties int }
	head := map[string]*tally{
		"full vs single": {}, "pair vs single": {}, "full vs pair": {},
	}
	totals := map[string]*armResult{"single": {}, "pair": {}, "full": {}}

	for _, sc := range abScenarios {
		t.Run(sc.name, func(t *testing.T) {
			// Budget-matched: the single agent may spend the pipeline's whole
			// turn ceiling in one loop.
			single := runArm(t, "single", nil, abTurnCeiling, sc.prompt)
			pair := runArm(t, "pair", []string{roleNameResearcher, roleNameCoder}, 8, sc.prompt)
			full := runArm(t, "full", []string{roleNamePlanner, roleNameResearcher, roleNameCoder, roleNameTester}, 8, sc.prompt)

			for _, a := range []armResult{single, pair, full} {
				t.Logf("%-7s %6s  calls=%-3d tools=%-3d tokens=%-7d (in %d / out %d) incomplete=%t",
					a.name, a.elapsed.Round(time.Second), a.calls, a.toolCalls, a.totalTokens(),
					a.promptTokens, a.completionTokens, a.incomplete)
				tot := totals[a.name]
				tot.elapsed += a.elapsed
				tot.calls += a.calls
				tot.promptTokens += a.promptTokens
				tot.completionTokens += a.completionTokens
			}

			for _, pairing := range []struct {
				key  string
				x, y armResult
			}{
				{"full vs single", full, single},
				{"pair vs single", pair, single},
				{"full vs pair", full, pair},
			} {
				winner, reason := judge(t, apiBase, apiKey, model, routing, sc.prompt, pairing.x, pairing.y, rng)
				tl := head[pairing.key]
				switch winner {
				case pairing.x.name:
					tl.wins++
				case pairing.y.name:
					tl.losses++
				default:
					tl.ties++
				}
				t.Logf("  %-15s -> %-6s : %s", pairing.key, winner, reason)
			}
		})
	}

	t.Log("=== COST ===")
	base := totals["single"]
	for _, name := range []string{"single", "pair", "full"} {
		a := totals[name]
		mult := 1.0
		if base.totalTokens() > 0 {
			mult = float64(a.totalTokens()) / float64(base.totalTokens())
		}
		t.Logf("%-7s %8s  %3d model calls  %7d tokens  (%.2fx single)",
			name, a.elapsed.Round(time.Second), a.calls, a.totalTokens(), mult)
	}

	t.Log("=== QUALITY (blind pairwise, position randomised) ===")
	for _, key := range []string{"full vs single", "pair vs single", "full vs pair"} {
		tl := head[key]
		t.Logf("%-15s  %d win / %d loss / %d tie", key, tl.wins, tl.losses, tl.ties)
	}

	// THE RULE, APPLIED. Not an assertion that the pipeline is good -- an
	// assertion that the result is REPORTED against the rule written above,
	// so a losing arm cannot quietly stay the recommended default.
	fullVsSingle := head["full vs single"]
	if fullVsSingle.wins <= fullVsSingle.losses {
		t.Logf("VERDICT: the four-phase pipeline does NOT beat a budget-matched single agent "+
			"(%d win / %d loss / %d tie). Per the rule above, the four-phase default is not earned.",
			fullVsSingle.wins, fullVsSingle.losses, fullVsSingle.ties)
	}
}

// The recorder must find the specialist wherever its role prompt sits -- the
// system message or the step's own message -- or the per-phase cache numbers
// would silently read as the single agent's.
func TestPhaseOfRequestFindsTheRole(t *testing.T) {
	for want, role := range map[string]*agentRole{"researcher": &roleResearcher, "coder": &roleCoder,
		"planner": &rolePlanner, "tester": &roleTester} {
		inSystem, _ := json.Marshal(chatCompletionRequest{Messages: []chatMessage{{Role: "system", Content: "base\n\n" + role.Prompt}}})
		inUser, _ := json.Marshal(chatCompletionRequest{Messages: []chatMessage{{Role: "user", Content: role.Prompt + "\n\nthe task"}}})
		if got := phaseOfRequest(inSystem); got != want {
			t.Errorf("role prompt in the system message: phase %q, want %q", got, want)
		}
		if got := phaseOfRequest(inUser); got != want {
			t.Errorf("role prompt in the user message: phase %q, want %q", got, want)
		}
	}
	if got := phaseOfRequest([]byte(`{"messages":[{"role":"user","content":"fix it"}]}`)); got != "" {
		t.Errorf("a single-agent request read as phase %q", got)
	}
}
