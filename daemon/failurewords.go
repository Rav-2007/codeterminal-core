package main

// A FAILURE SAYS WHAT KIND IT WAS (2026-12-10).
//
// A user on Google Gemini saw every tool-using turn end "Stopped: the model
// provider failed" -- the provider was refusing a malformed request (a missing
// thought signature, fixed separately), but nothing said so, and they replaced
// a working API key twice. Every failure but a rate limit said the same words.
//
// Each class now says what it means for the user, within clientMessages' rule:
// the KIND of failure, never the provider's name, address, status or text. The
// one that matters most is a refusal that is not about the key: saying so is
// what stops a user changing keys.

// refusedMessage is a 4xx the classifier did not recognise: not the key (that
// is ClassAuth), not a limit, not the size.
const refusedMessage = "the provider refused this request for a reason other than the API key, so a new key will " +
	"not fix it. Ask again; if it keeps happening, choose another model with /model"

// refusedNotKey reports whether e is that refusal. 404 is left out: it says the
// model is not there, which quietModelHint already explains.
func refusedNotKey(e *ModelError) bool {
	return e.Class == ClassUnknown && e.status >= 400 && e.status < 500 && e.status != 404
}

// stoppedBecause is the reason in a task's stop notice: the kind of failure in
// the user's terms, never its detail. No " — " in any of them: stopSaid cuts a
// notice there (turnreport.go).
func stoppedBecause(err error) string {
	e := asModelError(err)
	switch {
	case e.Class == ClassRateLimited:
		return "the model provider kept rate-limiting requests through a minute of waiting (give it a minute or two)"
	case e.Class == ClassAuth:
		return "the provider rejected the API key (connect a working one with /provider)"
	case e.perDay:
		return "the provider's daily request limit for this model ran out (it resets " + resetWords(e.resetIn) +
			"; another model may still have requests left, see /model)"
	case e.Class == ClassQuotaExceeded:
		return "your credit or spending limit with the provider ran out"
	case e.Class == ClassContextTooLarge:
		return "the conversation became too large for the model (/compact it or start a new chat)"
	case e.Class == ClassUpstreamUnavailable && e.stalled:
		return "the model provider went silent for a minute (usually temporary; ask again)"
	case e.Class == ClassUpstreamUnavailable:
		return "the model provider was unreachable or overloaded (usually temporary; ask again in a minute)"
	case refusedNotKey(e):
		return "the provider refused a request, and not because of the API key (a new key will not fix it)"
	}
	return "the model provider failed"
}
