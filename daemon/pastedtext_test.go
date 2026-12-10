package main

import "testing"

const libraryArticle = "The city library opened a new reading room this week, with space for two hundred readers. " +
	"Officials said the room took three years to build. Visitors can borrow up to ten books at a time. "

// Neuter check: drop asksAboutPastedText from looksLikeLiveWorldQuestion and
// the pasted cases are live questions again.
func TestAQuestionAboutAPastedPassageIsNotALookup(t *testing.T) {
	for _, q := range []string{
		libraryArticle + "Summarize this in one sentence.",
		libraryArticle + "Translate the above into Hindi.",
		"What does this article say about borrowing? " + libraryArticle,
	} {
		if looksLikeLiveWorldQuestion(q) {
			t.Errorf("a question about a pasted passage was sent to the web: %q", q)
		}
	}
}

// Without a passage, the same words still ask about the world.
func TestALookupWithoutAPassageIsStillALookup(t *testing.T) {
	for _, q := range []string{
		"Summarize the latest news about the Go release this week.",
		"who is the current prime minister of India",
	} {
		if !looksLikeLiveWorldQuestion(q) {
			t.Errorf("a live question lost its lookup: %q", q)
		}
	}
	// A pasted news passage with no task on it is left as it was: the user may
	// want it checked.
	if !looksLikeLiveWorldQuestion("The prime minister begins a four-country tour this week. " +
		"Trade deals are on the agenda. Officials expect talks on tariffs. Analysts say the visit matters.") {
		t.Error("a pasted news passage with no task stopped being a lookup")
	}
}
