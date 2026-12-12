package main

import (
	"strings"
	"testing"
)

// The body Gemini sent, live on 2026-12-10, for a tool call sent back without
// its thought signature.
const geminiMissingSignature = `[{"error":{"code":400,"message":"Function call is missing a thought_signature in ` +
	`functionCall parts. This is required for tools to work correctly.","status":"INVALID_ARGUMENT"}}]`

// THE DEFECT: that refusal said "the model provider failed", and the user
// replaced a working key twice.
//
// Neuter check: drop the refusedNotKey case from Error() and stoppedBecause,
// and both say nothing about the key.
func TestARefusalThatIsNotTheKeySaysSo(t *testing.T) {
	e := classifyHTTPError(400, "400 Bad Request", geminiMissingSignature)
	if e.Class == ClassAuth {
		t.Fatalf("a refused request was classed as a bad key")
	}
	for name, got := range map[string]string{"error": e.Error(), "stop notice": stoppedBecause(e)} {
		if !strings.Contains(got, "not because of the API key") && !strings.Contains(got, "other than the API key") {
			t.Errorf("the %s does not say the key is not the problem: %q", name, got)
		}
	}
}

// A key problem is still a key problem, including an expired Gemini key.
func TestAnExpiredKeyIsAKeyProblem(t *testing.T) {
	e := classifyHTTPError(400, "400 Bad Request", `{"error":{"code":400,"message":"API key expired. Please renew the API key."}}`)
	if e.Class != ClassAuth {
		t.Fatalf("an expired key was classed %q", e.Class)
	}
	if strings.Contains(e.Error(), "other than the API key") {
		t.Fatalf("an expired key was told the key is fine: %q", e.Error())
	}
}

// Every class has its own words in a stop notice, and none of them carries
// what clientMessages' rule keeps out: a status, a host, the provider's text.
func TestEachFailureKindSaysItsOwnThing(t *testing.T) {
	cases := map[string]*ModelError{
		"rate":    {Class: ClassRateLimited},
		"key":     {Class: ClassAuth},
		"quota":   {Class: ClassQuotaExceeded},
		"size":    {Class: ClassContextTooLarge},
		"silent":  {Class: ClassUpstreamUnavailable, stalled: true},
		"down":    {Class: ClassUpstreamUnavailable},
		"refused": classifyHTTPError(400, "400 Bad Request", geminiMissingSignature),
	}
	seen := map[string]string{}
	for name, e := range cases {
		got := stoppedBecause(e)
		if got == "the model provider failed" {
			t.Errorf("%s: still the generic words", name)
		}
		if other, dup := seen[got]; dup {
			t.Errorf("%s and %s say the same thing: %q", name, other, got)
		}
		seen[got] = name
		if strings.Contains(got, " — ") {
			t.Errorf("%s: %q holds \" — \", where stopSaid cuts a notice", name, got)
		}
		for _, leak := range []string{"400", "thought_signature", "googleapis", "Gemini", "INVALID_ARGUMENT"} {
			if strings.Contains(got, leak) || strings.Contains(e.Error(), leak) {
				t.Errorf("%s: client text carries %q: %q / %q", name, leak, got, e.Error())
			}
		}
	}
}
