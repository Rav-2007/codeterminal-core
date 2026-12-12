package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// GEMINI 3 SIGNS ITS TOOL CALLS (2026-12-10).
//
// A user's screenshot, Google Gemini connected directly, gemini-3.8-flash: one
// tool call, then "Stopped: the model provider failed." Google's docs: Gemini 3
// returns a thought signature with every function call and answers a request
// that sends the call back without it with a 400. On the OpenAI-compatible
// endpoint the signature rides on the tool call as extra_content; the daemon
// rebuilt each call from id, type and function alone, so the second request of
// every tool-using turn lost it.
//
// The test reads the follow-up request for the signature, exactly as sent.
const geminiSignedCall = `data: {"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"function-call-1","type":"function","function":{"name":"builtin__read_file","arguments":"{\"path\":\"inside.txt\"}"},"extra_content":{"google":{"thought_signature":"CiQBsig=="}}}]},"finish_reason":"tool_calls"}]}`

// Neuter check: drop ExtraContent from the toolCall built in finish() and this
// fails on the follow-up body.
func TestAGeminiThoughtSignatureIsSentBackWithItsCall(t *testing.T) {
	base, requests, bodies := agentUpstream(t,
		[]string{geminiSignedCall, `data: [DONE]`},
		textSSE("The file says hello."),
	)
	s := loopServer(t, base, MCPConfig{
		Enabled: true,
		Builtin: MCPBuiltinConfig{Tools: map[string]string{"read_file": PolicyAllow}},
	})
	if err := os.WriteFile(s.workspace+"/inside.txt", []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _, err := runLoop(t, s)
	if err != nil {
		t.Fatalf("runAgentLoop: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("made %d model calls, want 2", got)
	}
	if !strings.Contains(res.FinalText, "hello") {
		t.Errorf("FinalText = %q", res.FinalText)
	}

	var follow struct {
		Messages []struct {
			Role      string `json:"role"`
			ToolCalls []struct {
				ID    string          `json:"id"`
				Extra json.RawMessage `json:"extra_content"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal((*bodies)[1], &follow); err != nil {
		t.Fatalf("the follow-up body is not JSON: %v", err)
	}
	var found bool
	for _, m := range follow.Messages {
		for _, c := range m.ToolCalls {
			if c.ID == "function-call-1" {
				found = true
				if got, want := string(c.Extra), `{"google":{"thought_signature":"CiQBsig=="}}`; got != want {
					t.Errorf("the call went back with extra_content %s, want %s (Gemini 3 answers 400 without it)", got, want)
				}
			}
		}
	}
	if !found {
		t.Fatalf("the follow-up did not carry the call back:\n%s", (*bodies)[1])
	}
}

// Every other provider's follow-up is what it was: no extra_content key.
func TestACallWithoutExtraContentSendsNone(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "builtin__read_file", `{"path":"inside.txt"}`),
		textSSE("done"),
	)
	s := loopServer(t, base, MCPConfig{
		Enabled: true,
		Builtin: MCPBuiltinConfig{Tools: map[string]string{"read_file": PolicyAllow}},
	})
	if err := os.WriteFile(s.workspace+"/inside.txt", []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runLoop(t, s); err != nil {
		t.Fatalf("runAgentLoop: %v", err)
	}
	if strings.Contains(string((*bodies)[1]), "extra_content") {
		t.Errorf("a call with no extra_content went back with one:\n%s", (*bodies)[1])
	}
}

// Parallel calls: Gemini signs only the first. Each keeps what it came with,
// and a fragment's "extra_content": null does not wipe a signature.
func TestParallelCallsKeepTheirOwnExtraContent(t *testing.T) {
	srv := rawSSEServer(t,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"read_file","arguments":"{}"},"extra_content":{"google":{"thought_signature":"S"}}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":""},"extra_content":null}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"b","type":"function","function":{"name":"list_directory","arguments":"{}"}}]}}]}`,
		`data: [DONE]`,
	)
	calls, err := streamFrom(t, srv)
	if err != nil {
		t.Fatalf("streamCompletion: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d calls, want 2: %+v", len(calls), calls)
	}
	if got := string(calls[0].ExtraContent); got != `{"google":{"thought_signature":"S"}}` {
		t.Errorf("the first call's extra_content = %s", got)
	}
	if calls[1].ExtraContent != nil {
		t.Errorf("the second call gained extra_content %s", calls[1].ExtraContent)
	}
}

// Two whole calls that both say index 0 (or say none) are two calls, not one
// with their arguments run together.
func TestTwoCallsUnderOneIndexAreTwoCalls(t *testing.T) {
	srv := rawSSEServer(t,
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"a","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"b","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"b\"}"}}]}}]}`,
		`data: [DONE]`,
	)
	calls, err := streamFrom(t, srv)
	if err != nil {
		t.Fatalf("streamCompletion: %v", err)
	}
	if len(calls) != 2 || calls[0].ID != "a" || calls[1].ID != "b" ||
		calls[0].Function.Arguments != `{"path":"a"}` || calls[1].Function.Arguments != `{"path":"b"}` {
		t.Fatalf("calls = %+v, want a then b, each with its own arguments", calls)
	}
}
