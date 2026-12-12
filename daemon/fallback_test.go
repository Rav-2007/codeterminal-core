package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mochiii/protocol"
)

// THE BACKUP PROVIDER (fallback.go). Every provider here is a stand-in on this
// computer: nothing is sent anywhere and nothing is spent.

// answering is a provider that streams text and counts what it was asked, and
// with which key and model.
func answering(t *testing.T, text string) (*httptest.Server, *atomic.Int32, *[]string) {
	t.Helper()
	var n atomic.Int32
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		buf := make([]byte, 1<<16)
		k, _ := r.Body.Read(buf)
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization")+" "+string(buf[:k]))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", text)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, &n, &seen
}

// refusing is a provider that answers every request with status and body.
func refusing(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

// testRouter is a router with a clock the test moves, and no model server on
// this computer unless the test gives one.
func testRouter(backup storedCredential, local ...protocol.LocalServer) (*fallbackRouter, *time.Time) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.Local)
	r := &fallbackRouter{
		now:      func() time.Time { return now },
		logf:     func(string, ...any) {},
		discover: func(context.Context) []protocol.LocalServer { return local },
	}
	r.remember(backup)
	return r, &now
}

// ask is one model call as a turn makes it, with the router and a notice slot
// on its context; it returns the answer and the notices.
func ask(t *testing.T, r *fallbackRouter, base, key string, routing providerRouting) (string, []protocol.Degradation, error) {
	t.Helper()
	var notices []protocol.Degradation
	ctx := context.WithValue(context.Background(), fallbackKey{}, r)
	ctx = withFallbackNotice(ctx, func(d protocol.Degradation) { notices = append(notices, d) })
	var tokens []string
	_, err := streamWithRetry(ctx, base, key, "primary-model", buildChatMessages("sys", nil, "hello"), nil,
		routing, collectTokens(&tokens), nil, nil, nil, discardLogger())
	return strings.Join(tokens, ""), notices, err
}

var dailyLimit = geminiFreeTierBody("day", "GenerateRequestsPerDayPerProjectPerModel-FreeTier", 20, "3600s")

// THE OWNER'S CASE (2026-12-12, from a friend's report on Gemini's free plan):
// the daily limit is used up, a second key was given, and the question is
// answered by it, saying so -- and the next question does not knock on the
// spent provider first. When the limit resets, the provider in use is asked
// again by itself.
func TestADailyLimitIsAnsweredByTheBackupAndSaysSo(t *testing.T) {
	primary, pn := refusing(t, http.StatusTooManyRequests, dailyLimit)
	backup, bn, seen := answering(t, "from the backup")
	r, now := testRouter(storedCredential{APIBase: backup.URL, APIKey: "sk-backup-key", DefaultModel: "backup-model"})

	got, notices, err := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if err != nil || got != "from the backup" {
		t.Fatalf("answer = %q, err = %v; want the backup's answer", got, err)
	}
	if pn.Load() != 1 {
		t.Errorf("the spent provider was asked %d times; a daily limit is not retried", pn.Load())
	}
	if len(notices) != 1 || notices[0].Component != protocol.DegradedProviderFallback {
		t.Fatalf("notices = %+v; want one provider_fallback notice", notices)
	}
	for _, want := range []string{"answered by", "backup-model", "daily request limit is used up", "at 10:00"} {
		if !strings.Contains(notices[0].Detail, want) {
			t.Errorf("the notice %q does not say %q", notices[0].Detail, want)
		}
	}
	if s := (*seen)[0]; !strings.Contains(s, "Bearer sk-backup-key") || !strings.Contains(s, `"backup-model"`) ||
		strings.Contains(s, "primary-model") {
		t.Errorf("the backup was asked with %q; want its own key and its own model", s)
	}

	// The next question goes to the backup straight away.
	if got, notices, _ := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting()); got != "from the backup" || len(notices) != 1 {
		t.Errorf("second question: %q with %d notices", got, len(notices))
	}
	if pn.Load() != 1 || bn.Load() != 2 {
		t.Errorf("second question asked the spent provider (%d) or not the backup (%d)", pn.Load(), bn.Load())
	}

	// After the reset, the provider in use is asked again.
	*now = now.Add(61 * time.Minute)
	_, _, _ = ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if pn.Load() != 2 {
		t.Errorf("after its reset the provider in use was not asked again (%d)", pn.Load())
	}
}

// NO SECOND KEY: a model server on this computer answers, by the owner's rule.
func TestWithNoBackupKeyAModelServerOnThisComputerAnswers(t *testing.T) {
	primary, _ := refusing(t, http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`)
	local, ln, seen := answering(t, "from ollama")
	r, _ := testRouter(storedCredential{}, protocol.LocalServer{Kind: "ollama", Name: "Ollama", APIBase: local.URL, Models: []string{"qwen2.5-coder:7b"}})

	got, notices, err := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if err != nil || got != "from ollama" || ln.Load() != 1 {
		t.Fatalf("answer = %q err = %v asked = %d; want the local server's answer", got, err, ln.Load())
	}
	if len(notices) != 1 || !strings.Contains(notices[0].Detail, "Ollama on this computer") ||
		!strings.Contains(notices[0].Detail, "refused the key") {
		t.Errorf("notices = %+v", notices)
	}
	if strings.Contains((*seen)[0], "Bearer") {
		t.Errorf("a key was sent to the server on this computer: %q", (*seen)[0])
	}
}

// NOTHING TO FALL BACK TO: the provider in use's own failure, unchanged.
func TestWithNoBackupTheFailureIsTheProviderInUses(t *testing.T) {
	primary, _ := refusing(t, http.StatusTooManyRequests, dailyLimit)
	r, _ := testRouter(storedCredential{})

	_, notices, err := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if me := asModelError(err); me == nil || !me.perDay || len(notices) != 0 {
		t.Fatalf("err = %v notices = %+v; want the daily-limit error and no notice", err, notices)
	}
}

// WHAT IS NOT "CANNOT ANSWER": another provider would fail it too, or it is
// the user's own request to change.
func TestFailuresThatAreNotTheProvidersDoNotFallBack(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"too large":   {http.StatusBadRequest, `{"error":{"message":"This model's maximum context length is 8192 tokens"}}`},
		"bad request": {http.StatusBadRequest, `{"error":{"message":"invalid tool schema"}}`},
		"privacy":     {http.StatusNotFound, `{"error":{"message":"No endpoints found matching your data policy"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			primary, _ := refusing(t, c.status, c.body)
			backup, bn, _ := answering(t, "from the backup")
			r, _ := testRouter(storedCredential{APIBase: backup.URL, APIKey: "sk-backup-key", DefaultModel: "m"})
			if _, _, err := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting()); err == nil {
				t.Fatal("no error")
			}
			if bn.Load() != 0 {
				t.Errorf("the backup was asked for a %s failure", name)
			}
		})
	}
}

// AN ANSWER THAT HAD STARTED is never asked again elsewhere: it would be shown twice.
func TestAnAnswerAlreadyShownIsNotAskedAgainElsewhere(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, _ := hj.Hijack()
			conn.Close()
		}
	}))
	defer primary.Close()
	backup, bn, _ := answering(t, "from the backup")
	r, _ := testRouter(storedCredential{APIBase: backup.URL, APIKey: "sk-backup-key", DefaultModel: "m"})

	got, _, _ := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if bn.Load() != 0 || strings.Contains(got, "from the backup") {
		t.Errorf("the backup was asked after part of an answer was shown: %q", got)
	}
}

const (
	groqBase   = "https://api.groq.com/openai/v1"
	geminiBase = "https://generativelanguage.googleapis.com/v1beta/openai"
)

// ZERO DATA RETENTION, WHERE IT BINDS: a turn whose provider in use is sent the
// rule never goes to a backup that is not; one whose provider in use is not sent
// it (the default models.json asks for it on every turn) is not held by it. The
// drill found the second half: every remote backup was refused.
func TestRetentionBindsWhereTheRuleIsSent(t *testing.T) {
	zdr, deny, none := providerRouting{ZDR: true}, providerRouting{DataCollection: "deny"}, providerRouting{}
	for _, c := range []struct {
		name            string
		routing         providerRouting
		primary, backup string
		want            bool
	}{
		{"OpenRouter under ZDR, to Groq", zdr, openRouterBase, groqBase, false},
		{"OpenRouter denying collection, to Groq", deny, openRouterBase, groqBase, false},
		{"OpenRouter under ZDR, to another OpenRouter key", zdr, openRouterBase, openRouterBase, true},
		{"Gemini, the rule never sent, to Groq", zdr, geminiBase, groqBase, true},
		{"no rule", none, openRouterBase, groqBase, true},
	} {
		if got := retentionAllows(c.routing, c.primary, c.backup); got != c.want {
			t.Errorf("%s: allowed = %v, want %v", c.name, got, c.want)
		}
	}
}

// ZERO DATA RETENTION: a remote backup the rule is not sent to is never asked;
// one on this computer is.
func TestATurnThatRequiresZeroRetentionNeverGoesToARemoteBackup(t *testing.T) {
	primary, _ := refusing(t, http.StatusTooManyRequests, dailyLimit)
	local, ln, _ := answering(t, "from ollama")
	zdr := providerRouting{ZDR: true}

	r, _ := testRouter(storedCredential{APIBase: groqBase, APIKey: "sk-backup-key", DefaultModel: "m"})
	if _, notices, err := ask(t, r, primary.URL, "sk-primary", zdr); err == nil || len(notices) != 0 {
		t.Fatalf("a ZDR turn was answered elsewhere: err = %v notices = %+v", err, notices)
	}

	r, _ = testRouter(storedCredential{APIBase: groqBase, APIKey: "sk-backup-key", DefaultModel: "m"},
		protocol.LocalServer{Name: "Ollama", APIBase: local.URL, Models: []string{"q"}})
	if got, _, err := ask(t, r, primary.URL, "sk-primary", zdr); err != nil || got != "from ollama" || ln.Load() != 1 {
		t.Errorf("a ZDR turn with a server on this computer: %q, %v", got, err)
	}
}

// A NEW KEY IN USE is asked at once: it is a different primary.
func TestANewKeyInUseIsAskedAtOnce(t *testing.T) {
	primary, pn := refusing(t, http.StatusTooManyRequests, dailyLimit)
	backup, _, _ := answering(t, "from the backup")
	r, _ := testRouter(storedCredential{APIBase: backup.URL, APIKey: "sk-backup-key", DefaultModel: "m"})

	_, _, _ = ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	_, _, _ = ask(t, r, primary.URL, "sk-a-new-key", ZDRConfig{}.resolvedProviderRouting())
	if pn.Load() != 2 {
		t.Errorf("a new key in use was not asked (%d requests to the provider)", pn.Load())
	}
}

// THE BACKUP FAILING TOO leaves the provider in use's failure, the one the
// person can act on, and the next question asks the provider in use again.
func TestWhenTheBackupFailsTooTheProviderInUsesFailureIsTold(t *testing.T) {
	primary, _ := refusing(t, http.StatusTooManyRequests, dailyLimit)
	backup, _ := refusing(t, http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`)
	r, _ := testRouter(storedCredential{APIBase: backup.URL, APIKey: "sk-backup-key", DefaultModel: "m"})

	_, _, err := ask(t, r, primary.URL, "sk-primary", ZDRConfig{}.resolvedProviderRouting())
	if me := asModelError(err); me == nil || !me.perDay {
		t.Errorf("err = %v; want the provider in use's daily limit", err)
	}
}

// THE BACKUP KEY IS SCRUBBED wherever the daemon holds it.
func TestTheBackupKeyIsRegisteredWithTheCredentialScrubber(t *testing.T) {
	s, _ := connectServer(t)
	t.Cleanup(func() { fallbackRouters.Delete(s) })
	s.fallback().remember(storedCredential{APIBase: "https://backup.invalid/v1", APIKey: "sk-or-v1-backupbackupbackupbackup"})
	s.rebuildCredScrubber()
	if out, n := s.credRedact("the key is sk-or-v1-backupbackupbackupbackup"); n != 1 || strings.Contains(out, "backupbackup") {
		t.Errorf("the backup key was not scrubbed: %q", out)
	}
}

// /connect backup: stored beside the key in use, never adopted; the key in
// use is refused as its own backup; show and forget act on the backup only.
func TestConnectBackupNeverBecomesTheKeyInUse(t *testing.T) {
	s, path := connectServer(t)
	t.Cleanup(func() { fallbackRouters.Delete(s) })
	srv := keyServer(t, http.StatusOK, http.StatusOK, `{"data":{"label":"laptop"}}`)

	if resp := s.connectResult(context.Background(), protocol.ConnectRequest{Connect: true, Backup: true,
		APIKey: "sk-the-key-it-started-with", APIBase: srv.URL}); resp.Ok || !strings.Contains(resp.Error, "already in use") {
		t.Errorf("the key in use as its own backup: %+v", resp)
	}

	resp := s.connectResult(context.Background(), protocol.ConnectRequest{Connect: true, Backup: true, APIKey: testProviderKey, APIBase: srv.URL})
	if !resp.Ok || !resp.Backup || resp.InUse {
		t.Fatalf("connect backup = %+v", resp)
	}
	if key, base := s.credentials(); key != "sk-the-key-it-started-with" || base != "https://old.example/v1" {
		t.Errorf("the backup became the key in use: %s at %s", maskKey(key), base)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("credentials.json was written by a backup connect")
	}
	bpath, _ := backupCredentialsPath()
	if c, _, err := loadCredential(bpath); err != nil || c.APIKey != testProviderKey {
		t.Errorf("backup-credentials.json = %+v, %v", c, err)
	}
	if got := s.backupKeyForScrub(); got != testProviderKey {
		t.Error("the daemon does not hold the backup key for the scrubber after connecting it")
	}

	if show := s.connectResult(context.Background(), protocol.ConnectRequest{Show: true, Backup: true}); !show.Ok ||
		show.MaskedKey != maskKey(testProviderKey) || !show.Backup {
		t.Errorf("show = %+v", show)
	}
	if gone := s.connectResult(context.Background(), protocol.ConnectRequest{Forget: true, Backup: true}); !gone.Ok ||
		gone.Outcome != protocol.ConnectRemoved {
		t.Errorf("forget = %+v", gone)
	}
	if s.backupKeyForScrub() != "" {
		t.Error("the forgotten backup key is still held")
	}
	if key, _ := s.credentials(); key != "sk-the-key-it-started-with" {
		t.Error("forgetting the backup touched the key in use")
	}
}

// A client finds out from the handshake that this daemon keeps a backup key,
// and sends one to no daemon that does not say so (protocol.FeatureBackupKey):
// an older daemon would take it as the key in use.
func TestTheHandshakeSaysABackupKeyIsKept(t *testing.T) {
	s := &Server{logger: discardLogger()}
	found := false
	for _, f := range s.features() {
		found = found || f == protocol.FeatureBackupKey
	}
	if !found {
		t.Errorf("features %q do not include %q", s.features(), protocol.FeatureBackupKey)
	}
}
