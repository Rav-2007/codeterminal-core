package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A FREE PLAN'S REQUEST LIMITS, BY THE WINDOW THEY RESET IN (2026-12-11).
//
// MEASURED on Google Gemini's free tier, 2026-12-11: after about twenty
// requests in a day, every request was refused with 429 "You exceeded your
// current quota ... Quota exceeded for metric: ...free_tier_requests, limit:
// 20, model: ... Generate content requests per day limit exceeded on Free Tier
// ... Please retry in 13h26m43s", quotaId "GenerateRequestsPerDayPerProject
// PerModel-FreeTier", retryDelay "48403s". The same plan's per-minute limit is
// the same words with "per minute" and a delay of seconds.
//
// Both read as an exhausted quota ("quota exceeded"): "your credit or spending
// limit is used up ... or connect another key with /connect", and the terminal
// app opened its key prompt. Neither is about credit, and a new key from the
// same account shares the limit -- a user on Gemini replaced a working key
// twice. What does help: for the minute, waiting it out, which the retry layer
// does for a rate limit; for the day, another model (Gemini counts each model
// apart) or the next day.
//
// So the window decides. Per minute is a rate limit, retried after the delay
// the provider asked for. Per day is a quota that says so: a limit for the day,
// shared by every key of the account, when it resets, and to try another
// model; and it is not a reason to ask for a new key (keyReplaceable). Other
// providers' daily caps are the same thing in other words (OpenRouter's
// "free-models-per-day", Groq's "requests per day (RPD)"): they were retried as
// a minute's throttle, a minute of waiting that could not help.

// perDayPhrases name a limit that resets daily. Lower-cased; matched in the
// provider's text, never shown.
var perDayPhrases = []string{"perday", "per day", "per-day", "(rpd)", "(tpd)"}

// perMinutePhrases name one that resets within the minute.
var perMinutePhrases = []string{"perminute", "per minute", "per-minute"}

// retryDelayField is Google's RetryInfo delay, in seconds.
var retryDelayField = regexp.MustCompile(`"retrydelay"\s*:\s*"(\d+)(?:\.\d+)?s"`)

// quotaWindow classifies a limit's refusal (a 429, or words that already read
// as a quota or a rate limit) that names its window, given the lower-cased
// body; nil when it is not one or names none. A request refused as too large is left to the
// size rules: it names a per-minute window too (Groq's ITPM), and retrying it
// cannot help.
func quotaWindow(status int, lower, detail string) *ModelError {
	limit := status == 429 || containsAny(lower, quotaPhrases) || isWindowRateLimit(lower)
	if !limit || status == 413 || strings.Contains(lower, "request too large") {
		return nil
	}
	delay := retryDelayFrom(lower)
	switch {
	case containsAny(lower, perDayPhrases):
		return &ModelError{Class: ClassQuotaExceeded, detail: detail, perDay: true, resetIn: delay}
	case containsAny(lower, perMinutePhrases):
		return &ModelError{Class: ClassRateLimited, detail: detail, RetryAfter: delay}
	}
	return nil
}

// retryDelayFrom is the delay a body asks for, zero when it gives none.
func retryDelayFrom(lower string) time.Duration {
	m := retryDelayField.FindStringSubmatch(lower)
	if m == nil {
		return 0
	}
	s, err := strconv.Atoi(m[1])
	if err != nil || s <= 0 {
		return 0
	}
	return time.Duration(s) * time.Second
}

// dailyLimitMessage is what the user is told: the day's limit, that a new key
// does not lift it, when it resets if the provider said, and what works now.
// Gate 7: no provider, status or text, only a rounded duration.
func dailyLimitMessage(resetIn time.Duration) string {
	return "the provider's daily request limit for this model is used up (free plans allow only a few " +
		"requests a day), and a new key from the same account shares it. It resets " + resetWords(resetIn) +
		"; until then choose another model with /model, which may still have requests left"
}

// resetWords is when a daily limit resets, as a person would say it.
func resetWords(d time.Duration) string {
	switch {
	case d <= 0 || d > 48*time.Hour:
		return "within a day"
	case d < 90*time.Minute:
		return fmt.Sprintf("in about %d minutes", max(1, int(d.Round(time.Minute)/time.Minute)))
	default:
		return fmt.Sprintf("in about %d hours", int(d.Round(time.Hour)/time.Hour))
	}
}
