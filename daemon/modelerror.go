package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ModelErrorClass names WHAT kind of thing went wrong upstream, in terms a user
// can act on. Every upstream failure used to collapse into one string,
// "calling model API failed", so a transient 502, an exhausted quota, a
// rejected API key and a conversation too long for the context window were
// indistinguishable — the user could not tell "wait a second and retry" from
// "top up your account" from "start a new session".
type ModelErrorClass string

const (
	// ClassRateLimited is a temporary throttle. Retrying later works.
	ClassRateLimited ModelErrorClass = "rate_limited"
	// ClassQuotaExceeded is an exhausted allowance. Retrying does NOT work and
	// only burns time; it needs a top-up or a reset.
	ClassQuotaExceeded ModelErrorClass = "quota_exceeded"
	// ClassContextTooLarge means the request itself is too big to ever succeed
	// as written.
	ClassContextTooLarge ModelErrorClass = "context_too_large"
	// ClassAuth means the credentials were rejected.
	ClassAuth ModelErrorClass = "auth"
	// ClassUpstreamUnavailable covers outages, transport failures and timeouts:
	// nothing is wrong with the request, the other end is just not answering.
	ClassUpstreamUnavailable ModelErrorClass = "upstream_unavailable"
	// ClassPrivacyRefused is this product's own routing constraint refusing to
	// send data to a provider that does not guarantee zero data retention.
	ClassPrivacyRefused ModelErrorClass = "privacy_refused"
	// ClassInvalidRequest is the daemon refusing a request on its own terms,
	// before any upstream call — currently an empty prompt (Fix 14). It is the
	// one class in this set that never involves the provider at all, which is
	// exactly what makes it worth distinguishing: nothing was sent, nothing was
	// billed, and retrying the identical request will fail identically.
	ClassInvalidRequest ModelErrorClass = "invalid_request"
	// ClassUnavailableTier means the requested model is not available on your current plan.
	ClassUnavailableTier ModelErrorClass = "unavailable_tier"
	// ClassSpendLimit is the daemon's own refusal, made before any model call:
	// the session's or the day's spending limit is met (spend.go). The model
	// never saw the question, so nothing upstream is at fault.
	ClassSpendLimit ModelErrorClass = "spend_limit"
	// ClassNoVision is a question with a picture for a model that takes none:
	// learned from the provider's refusal once, then refused here before
	// anything is sent (images.go). Never answered without the picture.
	ClassNoVision ModelErrorClass = "no_vision"
	// ClassUnknown is the honest fallback for anything unrecognised. It keeps
	// the old generic message rather than inventing a confident wrong one.
	ClassUnknown ModelErrorClass = "unknown"
)

// clientMessages are what actually crosses the socket. They say what happened
// and what to do about it, and deliberately name NO infrastructure: no upstream
// host or URL, no HTTP status, no provider name, no raw response body, no host
// path. That is the Gate-7 line, and being more specific about the KIND of
// failure must not become a way of being more revealing about the shape of the
// deployment — the classification is derived from upstream detail, it does not
// carry it.
var clientMessages = map[ModelErrorClass]string{
	ClassRateLimited:         "the model provider is still rate-limiting requests after about a minute of retrying — wait a minute or two and try again",
	ClassQuotaExceeded:       "your credit or spending limit is used up — top it up or raise the limit with your provider, or connect another key with /connect; every request will fail until then",
	ClassContextTooLarge:     "this conversation is too large for the model, or for your plan's per-request limit — /compact it, start a new chat, or shorten the request",
	ClassAuth:                "the provider rejected the API key — connect a working one with /connect, or check the key this daemon was started with",
	ClassUpstreamUnavailable: "the model provider is unreachable or failing right now — this is usually temporary",
	ClassPrivacyRefused:      "inference refused: no zero-data-retention endpoint available",
	ClassInvalidRequest:      "the request was rejected before it was sent: the prompt is empty",
	ClassUnavailableTier:     "Model %s is not available on your current plan.",
	ClassNoVision:            "this model can't see images — choose one that can with /model, or ask without the image",
	ClassUnknown:             "calling model API failed",
}

// retryableClasses are the failures where trying again can plausibly succeed.
// The rest are deliberately excluded: retrying an exhausted quota, a rejected
// key, an over-long request or a privacy refusal cannot change the outcome and
// only spends time and (for metered inference) money. See streamWithRetry.
var retryableClasses = map[ModelErrorClass]bool{
	ClassRateLimited:         true,
	ClassUpstreamUnavailable: true,
}

// ModelError is a classified upstream failure. It carries two descriptions on
// purpose: the safe one, which is what Error() returns and what travels to
// clients, and the full upstream detail, which only Detail() exposes and only
// the daemon's own log ever sees.
//
// Error() is the SAFE form specifically so a leak cannot happen by accident. A
// future handler that reaches for %v on this error gets the scrubbed message,
// not the provider's response body; getting the diagnostic detail requires
// asking for it by name.
type ModelError struct {
	Class ModelErrorClass
	// RetryAfter is the upstream's own requested delay, when it sent one.
	RetryAfter time.Duration

	detail string
	// modelName is populated for tier refusal to display which model was denied.
	modelName string
	// stalled marks an attempt the stall watchdog abandoned: the provider went
	// silent rather than failing. See streamStallTimeout.
	stalled bool
	// ranOut marks an attempt that reached requestTimeout while the provider
	// was still sending: neither silent nor failed, just not finished.
	ranOut bool
	// status is the HTTP status the provider answered with, or 0 when it never
	// answered. Kept because the class alone cannot say "this model is not there"
	// (404) apart from every other unclassified refusal.
	status int
	// size is what the provider said about a request it refused as too large
	// (sizeLimitFrom): its limit and the request's size, in tokens. Zero when it
	// gave no numbers.
	size sizeLimit
	// perDay marks a quota that is a daily request limit, and resetIn when the
	// provider said it resets (quotawindow.go).
	perDay  bool
	resetIn time.Duration
}

func (e *ModelError) Error() string {
	// Said in its own words: the class is "unavailable" so that it is retried
	// and counted as one, but "unreachable" is exactly what it was not.
	if e.ranOut {
		return fmt.Sprintf(ranOutMessage, limitWords(requestTimeout))
	}
	if e.Class == ClassUnavailableTier && e.modelName != "" {
		return fmt.Sprintf(clientMessages[ClassUnavailableTier], e.modelName)
	}
	if e.Class == ClassContextTooLarge && e.size.known() {
		return e.size.message()
	}
	if refusedNotKey(e) {
		return refusedMessage // failurewords.go: not the key, said so
	}
	if e.perDay {
		return dailyLimitMessage(e.resetIn) // quotawindow.go
	}
	if msg, ok := clientMessages[e.Class]; ok {
		return msg
	}
	return clientMessages[ClassUnknown]
}

// ranOutMessage is what a client is told when a request reached the daemon's
// own time limit with the model still sending. It names nothing of the
// provider's: the limit is this daemon's and the sentence is the same for all.
const ranOutMessage = "the model was still working after %s, the limit for one request, and had not finished its " +
	"answer — that is the model, not your connection. Ask again, ask for less at once, or choose another model with /model"

// limitWords is a duration the way a person says it.
func limitWords(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		if n := int(d / time.Minute); n != 1 {
			return fmt.Sprintf("%d minutes", n)
		}
		return "1 minute"
	}
	return d.String()
}

func (e *ModelError) withModelName(model string) *ModelError {
	e.modelName = model
	return e
}

// Detail is the full upstream description — status line, response body,
// transport error. For the operator's log only; never put it on the wire.
func (e *ModelError) Detail() string {
	if e.detail == "" {
		return e.Error()
	}
	return fmt.Sprintf("[%s] %s", e.Class, e.detail)
}

// withUpstreamRequestID folds the upstream's own request id into the operator
// detail, so a failure the user reports here can be looked up in the managed
// proxy's log rather than guessed at from timestamps. Local log only, like the
// rest of detail -- the socket still gets the generic message (Gate 7).
func (e *ModelError) withUpstreamRequestID(id string) *ModelError {
	if id == "" {
		return e
	}
	if e.detail == "" {
		e.detail = "upstream req_id=" + id
		return e
	}
	e.detail += " (upstream req_id=" + id + ")"
	return e
}

// upstreamRequestID reads a correlation id off an upstream response, and refuses
// anything that is not the shape our own proxy mints (lowercase hex, bounded).
//
// The validation is not pedantry: this value comes from whatever host apiBase
// points at, it is written straight into the daemon's log file, and a header
// containing a newline would let an upstream forge log lines in it. Hex cannot.
func upstreamRequestID(h http.Header) string {
	id := strings.TrimSpace(h.Get("X-Request-Id"))
	if id == "" || len(id) > 64 {
		return ""
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return id
}

// Retryable reports whether trying the same request again could plausibly
// succeed.
func (e *ModelError) Retryable() bool { return retryableClasses[e.Class] }

// Unwrap keeps errors.Is(err, ErrZDRRefused) working for the privacy refusal,
// which callers already branch on.
func (e *ModelError) Unwrap() error {
	if e.Class == ClassPrivacyRefused {
		return ErrZDRRefused
	}
	return nil
}

// contextLengthPhrases are how the providers this talks to describe a request
// that exceeds the model's context window. Like zdrRefusalSubstrings, this is a
// best-effort text match rather than a documented machine-readable code, and
// falls back to the status-code classification when nothing matches.
var contextLengthPhrases = []string{
	"context length",
	"context_length_exceeded",
	"maximum context",
	"too many tokens",
	"reduce the length",
	"string too long",
}

// badKeyPhrases are how a provider that answers a bad key with HTTP 400, not
// 401, says so. MEASURED 2026-10-05 with a deliberately invalid key: Google's
// Gemini endpoint answers 400 "Please pass a valid API key" and xAI's answers
// 400 "Incorrect API key provided". Without these a wrong key on either read as
// an unknown failure, and the client never offered to take another one.
// Checked on a 400 only -- every other status that means "bad key" is already
// one, and none of these phrases is trusted to reclassify anything else.
var badKeyPhrases = []string{
	"valid api key",
	"incorrect api key",
	"invalid api key",
	"api key not valid",
	"api key is invalid",
	"wrong api key",
	// Gemini, 2026-12-10: an expired key is a key problem, and must not be
	// told the key is fine (refusedMessage).
	"api key expired",
}

// quotaPhrases identify an exhausted allowance rather than a temporary
// throttle. This distinction matters more than it looks: the managed proxy
// signals its own quota exhaustion as HTTP 429 with {"error":"quota_exceeded"},
// the SAME status a real rate limit uses — so classifying on the status alone
// would mark an unretryable condition retryable and have the retry layer sit
// there backing off against something that can never succeed.
var quotaPhrases = []string{
	"quota_exceeded",
	"quota exceeded",
	"insufficient_quota",
	"insufficient credit",
	"out of credit",
	"billing",
	// A key that has reached the spending limit its owner set. MEASURED from a
	// real provider: HTTP 403 "Key limit exceeded (total limit)" -- a 403, so
	// without this it read as "the credentials were rejected" and sent the
	// user to re-enter a key that was perfectly valid. Specific phrases only:
	// a bare "limit exceeded" would also match "rate limit exceeded", which is
	// temporary and must stay retryable.
	"key limit exceeded",
	"spending limit",
	"insufficient credits",
}

// isWindowRateLimit reports a per-minute (or per-day) allowance, which comes
// back on its own, as opposed to a spent one, which does not. MEASURED
// 2026-10-06 from Groq's free tier: a request over the plan's input-tokens-per-
// minute limit is refused with 413 "Request too large for model ... on input
// tokens per minute (ITPM): Limit 7000, Requested 13460 ... Need more tokens?
// Upgrade to Dev Tier today at https://console.groq.com/settings/billing",
// code "rate_limit_exceeded"; an ordinary throttle is the same text on a 429.
// The link's "billing" matched quotaPhrases, so every one of them read as
// "your credit is used up" -- unretried, and telling a free-tier user to top
// up an account that was fine. Checked before quotaPhrases for that reason; an
// explicit quota code still wins.
func isWindowRateLimit(lower string) bool {
	if strings.Contains(lower, "quota_exceeded") || strings.Contains(lower, "insufficient_quota") {
		return false
	}
	return strings.Contains(lower, "rate_limit_exceeded") || strings.Contains(lower, "rate limit reached")
}

// classifyHTTPError maps an upstream non-200 response to a class. Body text is
// consulted before the status code wherever the status is ambiguous.
func classifyHTTPError(status int, statusLine, body string) *ModelError {
	e := classifyHTTPStatus(status, statusLine, body)
	e.status = status
	return e
}

func classifyHTTPStatus(status int, statusLine, body string) *ModelError {
	lower := strings.ToLower(body)
	detail := fmt.Sprintf("model API returned %s: %s", statusLine, body)

	switch {
	case isZDRRoutingRefusal(body):
		return &ModelError{Class: ClassPrivacyRefused, detail: detail}
	case strings.Contains(lower, "unavailable_tier") || strings.Contains(lower, "model_not_allowed") || strings.Contains(lower, "cost_surface_not_allowed"):
		return &ModelError{Class: ClassUnavailableTier, detail: detail}
	case quotaWindow(status, lower, detail) != nil:
		return quotaWindow(status, lower, detail) // quotawindow.go: per minute or per day
	case isWindowRateLimit(lower):
		if status == http.StatusRequestEntityTooLarge || strings.Contains(lower, "request too large") {
			return &ModelError{Class: ClassContextTooLarge, detail: detail, size: sizeLimitFrom(body)}
		}
		return &ModelError{Class: ClassRateLimited, detail: detail}
	case containsAny(lower, quotaPhrases):
		return &ModelError{Class: ClassQuotaExceeded, detail: detail}
	case containsAny(lower, contextLengthPhrases):
		return &ModelError{Class: ClassContextTooLarge, detail: detail, size: sizeLimitFrom(body)}
	}

	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &ModelError{Class: ClassAuth, detail: detail}
	case status == http.StatusBadRequest && containsAny(lower, badKeyPhrases):
		return &ModelError{Class: ClassAuth, detail: detail}
	case status == http.StatusPaymentRequired:
		return &ModelError{Class: ClassQuotaExceeded, detail: detail}
	case status == http.StatusTooManyRequests:
		return &ModelError{Class: ClassRateLimited, detail: detail}
	case status == http.StatusRequestEntityTooLarge:
		return &ModelError{Class: ClassContextTooLarge, detail: detail, size: sizeLimitFrom(body)}
	case status >= 500:
		return &ModelError{Class: ClassUpstreamUnavailable, detail: detail}
	}
	return &ModelError{Class: ClassUnknown, detail: detail}
}

// classifyTransportError maps a failure to even get a response — connection
// refused, DNS failure, TLS problem, timeout — to a class. None of these say
// anything about the request, so they are all "the other end is not answering".
func classifyTransportError(err error) *ModelError {
	detail := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		return &ModelError{Class: ClassUpstreamUnavailable, detail: "request to model API timed out: " + detail}
	}
	if errors.Is(err, context.Canceled) {
		return &ModelError{Class: ClassUpstreamUnavailable, detail: "request to model API cancelled: " + detail}
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return &ModelError{Class: ClassUpstreamUnavailable, detail: "network error calling model API: " + detail}
	}
	return &ModelError{Class: ClassUpstreamUnavailable, detail: "calling model API: " + detail}
}

// parseRetryAfter reads an upstream Retry-After header in either documented
// form (delay in seconds, or an HTTP date). An unparseable or absurd value is
// ignored rather than trusted — a provider asking us to sleep for an hour does
// not get to hold a connection open that long; the retry bound decides.
func parseRetryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

func containsAny(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// asModelError recovers the classified error from an error chain, classifying
// anything unrecognised as a transport failure so a caller always has a class
// to act on.
func asModelError(err error) *ModelError {
	var me *ModelError
	if errors.As(err, &me) {
		return me
	}
	return classifyTransportError(err)
}
