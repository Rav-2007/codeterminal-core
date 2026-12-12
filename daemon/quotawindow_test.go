package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// geminiFreeTierBody is Google's 429 for a free-tier limit, as received
// 2026-12-11 (per day), with the window, limit and delay as parameters.
func geminiFreeTierBody(window, quotaID string, limit int, delay string) string {
	return `[{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing ` +
		`details. For more information on this error, head to: https://aistudio.google.com/docs/rate-limits.\n* Quota ` +
		`exceeded for metric: generativelanguage.googleapis.com/generate_content_free_tier_requests, limit: ` +
		strconv.Itoa(limit) + `, model: gemini-3.6-flash, description: Generate content ` +
		`requests per ` + window + ` limit exceeded on Free Tier.\nPlease retry in 13h26m43.6s.","status":"RESOURCE_EXHAUSTED",` +
		`"details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaMetric":` +
		`"generativelanguage.googleapis.com/generate_content_free_tier_requests","quotaId":"` + quotaID + `",` +
		`"quotaValue":"` + strconv.Itoa(limit) + `"}]},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"` + delay + `"}]}}]`
}

// THE DEFECT: a free plan's daily limit read as spent credit, sent the user to
// a new key that shares the limit, and opened the key prompt; its per-minute
// limit was not retried. quotawindow.go.
func TestAFreePlansLimitIsToldByTheWindowItResetsIn(t *testing.T) {
	day := classifyHTTPError(429, "429 Too Many Requests",
		geminiFreeTierBody("day", "GenerateRequestsPerDayPerProjectPerModel-FreeTier", 20, "48403s"))
	if day.Class != ClassQuotaExceeded || !day.perDay || day.resetIn != 48403*time.Second {
		t.Fatalf("Gemini's daily limit = %s perDay=%v resetIn=%s", day.Class, day.perDay, day.resetIn)
	}
	said := day.Error()
	for _, want := range []string{"daily request limit for this model is used up", "a new key from the same account shares it",
		"resets in about 13 hours", "choose another model with /model"} {
		if !strings.Contains(said, want) {
			t.Errorf("the user is not told %q: %s", want, said)
		}
	}
	for _, never := range []string{"credit", "/connect", "gemini", "429", "googleapis", "Free Tier"} {
		if strings.Contains(said, never) {
			t.Errorf("the message says %q: %s", never, said)
		}
	}
	if keyReplaceable(day) {
		t.Error("a daily limit opened the key prompt: every key of the account shares it")
	}
	if got := stoppedBecause(day); !strings.Contains(got, "daily request limit") || strings.Contains(got, " — ") {
		t.Errorf("the stop notice says %q", got)
	}
	if retryableClasses[day.Class] {
		t.Error("a limit that resets tomorrow is retried")
	}

	minute := classifyHTTPError(429, "429 Too Many Requests",
		geminiFreeTierBody("minute", "GenerateRequestsPerMinutePerProjectPerModel-FreeTier", 10, "37s"))
	if minute.Class != ClassRateLimited || minute.RetryAfter != 37*time.Second {
		t.Errorf("Gemini's per-minute limit = %s, retry after %s; want a rate limit waited out for 37s", minute.Class, minute.RetryAfter)
	}

	// Other providers' daily caps, retried as a minute's throttle before.
	for name, body := range map[string]string{
		"OpenRouter": `{"error":{"message":"Rate limit exceeded: free-models-per-day. Add 10 credits to unlock 1000 free model requests per day","code":429}}`,
		"Groq": `{"error":{"message":"Rate limit reached for model ` + "`llama-3.3-70b-versatile`" + ` in organization ` +
			"`org_x`" + ` service tier ` + "`on_demand`" + ` on requests per day (RPD): Limit 1000, Used 1000, Requested 1. ` +
			`Please try again in 1m26.4s.","type":"requests","code":"rate_limit_exceeded"}}`,
	} {
		if e := classifyHTTPError(429, "429 Too Many Requests", body); e.Class != ClassQuotaExceeded || !e.perDay {
			t.Errorf("%s's daily cap = %s perDay=%v", name, e.Class, e.perDay)
		}
	}

	// Unchanged: a spent credit is still one, and still asks for a key; an
	// ordinary throttle is still retried; Groq's too-large request is still
	// about size, though it names a per-minute window.
	spent := classifyHTTPError(402, "402 Payment Required", `{"error":{"message":"Insufficient credits"}}`)
	if spent.Class != ClassQuotaExceeded || spent.perDay || !keyReplaceable(spent) {
		t.Errorf("spent credit = %s perDay=%v keyReplaceable=%v", spent.Class, spent.perDay, keyReplaceable(spent))
	}
	if e := classifyHTTPError(429, "429 Too Many Requests", `{"error":"rate limit exceeded"}`); e.Class != ClassRateLimited {
		t.Errorf("a plain throttle = %s", e.Class)
	}
	tooBig := classifyHTTPError(413, "413 Payload Too Large", `{"error":{"message":"Request too large for model on input tokens per minute (ITPM): Limit 7000, Requested 13460","code":"rate_limit_exceeded"}}`)
	if tooBig.Class != ClassContextTooLarge {
		t.Errorf("a too-large request = %s", tooBig.Class)
	}
	// "per day" in a refusal that is not a limit is not one.
	if e := classifyHTTPError(400, "400 Bad Request", `{"error":{"message":"max_tokens per day must be set"}}`); e.perDay {
		t.Error("a 400 that mentions a day was taken as a daily limit")
	}

	for d, want := range map[time.Duration]string{0: "within a day", 50 * time.Minute: "in about 50 minutes",
		13*time.Hour + 26*time.Minute: "in about 13 hours", 72 * time.Hour: "within a day"} {
		if got := resetWords(d); got != want {
			t.Errorf("resetWords(%s) = %q, want %q", d, got, want)
		}
	}
}

// /connect, whose test request meets the day's limit, says so, and does not
// read as a key that failed to link.
func TestConnectThatMeetsADailyLimitSaysSo(t *testing.T) {
	p := (&fakeProvider{models: fakeModels, openModels: true, refuse: func(map[string]any) (int, string) {
		return http.StatusTooManyRequests, geminiFreeTierBody("day", "GenerateRequestsPerDayPerProjectPerModel-FreeTier", 20, "48403s")
	}}).start(t)
	knownAs(t, p.url(), nvidiaLike)

	got := setUpProvider(context.Background(), http.DefaultClient, p.url(), nvidiaKey, t.Logf)
	if got.Check.Outcome != verifyInconclusive {
		t.Fatalf("outcome = %v (%s), want kept and unproven", got.Check.Outcome, got.Check.Detail)
	}
	for _, want := range []string{"recognised the key", "daily request limit for", "resets in about 13 hours",
		"A new key from the same account shares that limit"} {
		if !strings.Contains(got.Check.Detail, want) {
			t.Errorf("connect does not say %q: %s", want, got.Check.Detail)
		}
	}
}
