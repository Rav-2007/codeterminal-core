package main

import (
	"regexp"
	"strings"
)

// A QUESTION ABOUT TEXT THE USER PASTED IS NOT A QUESTION ABOUT THE WORLD
// (2026-12-10, real-model check of the paste fix). A short article pasted with
// "Summarize this in one sentence." was answered, then sent back to the model
// with "that question was about something that changes over time ... call
// web_search", because the article said "this week". The model answered "there
// was nothing to look up" -- an extra model call and a paragraph the user did
// not ask for, after every question about a pasted passage.
//
// Such a message has a passage in it -- several sentences, longer than a
// question -- and asks for something done to that text: summarise, translate,
// rewrite, or a question about "this article", "the above". "Summarize the
// latest news on X" is short and has no passage, so it is still a lookup.
// Longer than 600 characters, a message is a paste already (looksLikeLive-
// WorldQuestion).

// pastedPassageMin is the length past which a message carries a passage.
const pastedPassageMin = 160

// textTask names a task on given text.
var textTask = regexp.MustCompile(`(?i)\b(?:summari[sz]e|summary|tl;?dr|paraphrase|rephrase|rewrite|reword|` +
	`translate|proofread|simplify|explain this|this (?:passage|article|text|paragraph|story|report|excerpt)|` +
	`the (?:passage|article|text|paragraph|story|excerpt) (?:above|below)|the above|above (?:passage|article|text))\b`)

// asksAboutPastedText reports whether q is a passage with a task on it.
func asksAboutPastedText(q string) bool {
	if len(q) < pastedPassageMin || strings.Count(q, ". ")+strings.Count(q, ".\n") < 2 {
		return false
	}
	return textTask.MatchString(q)
}
