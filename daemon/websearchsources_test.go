package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// THE DEFECT: with DuckDuckGo's pages blocked, a coding question that is not an
// encyclopedia topic found nothing. Now Stack Overflow, Hacker News and GitHub
// answer it, one of each near the top, and Stack Overflow's top answer reaches
// the model as text (its pages refuse Mochiii, so it is not fetched).
//
// Neuter check: leave searchStackExchange, searchHackerNews and searchGitHub
// out of searchKeyless's sources, and this finds nothing.
func TestTheNewSourcesAnswerWhatWikipediaDoesNot(t *testing.T) {
	k := newKeylessStandIn(t)
	k.seJSON = `{"items":[` +
		`{"question_id":11,"title":"How to cancel a &quot;context&quot; in Go?","link":"https://stackoverflow.com/questions/11/x","score":40,"is_answered":true},` +
		`{"question_id":12,"title":"Unrelated title about Rust","link":"https://stackoverflow.com/questions/12/y","score":3,"is_answered":true}]}`
	k.seAnswersJSON = `{"items":[` +
		`{"question_id":11,"score":5,"is_accepted":false,"body":"<p>a lesser answer</p>"},` +
		`{"question_id":11,"score":90,"is_accepted":true,"body":"<p>Call <code>cancel()</code> when done.</p>"}]}`
	k.hnJSON = `{"hits":[{"title":"Context cancellation in Go","url":"https://example.org/ctx","objectID":"1","points":7,"created_at":"2026-12-01T10:00:00Z"},` +
		`{"title":"Ask HN: context tips?","url":"","objectID":"2","points":3,"created_at":"2026-12-02T10:00:00Z"}]}`
	k.ghJSON = `{"items":[{"full_name":"someone/context-cancel","html_url":"https://github.com/someone/context-cancel",` +
		`"description":"Examples","stargazers_count":30,"pushed_at":"2026-11-30T00:00:00Z"}]}`

	results, servedBy, notes, err := searchWeb(context.Background(), unguardedTestClient(k.srv), MCPWebConfig{}, "context cancel", 6)
	if err != nil {
		t.Fatalf("searchWeb: %v (notes %v)", err, notes)
	}
	var urls []string
	for _, r := range results {
		urls = append(urls, r.URL)
	}
	want := []string{
		"https://stackoverflow.com/questions/11/x", // the Rust question shares no word: dropped
		"https://example.org/ctx",
		"https://github.com/someone/context-cancel",
		"https://news.ycombinator.com/item?id=2", // an Ask HN links to its discussion
	}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Fatalf("results:\n %s\nwant:\n %s", strings.Join(urls, "\n "), strings.Join(want, "\n "))
	}
	so := results[0]
	if so.Title != `How to cancel a "context" in Go? (Stack Overflow)` {
		t.Errorf("Stack Overflow's title kept its HTML escapes: %q", so.Title)
	}
	if !strings.HasPrefix(so.Text, "Accepted answer (score 90):") || !strings.Contains(so.Text, "cancel()") ||
		strings.Contains(so.Text, "lesser") || strings.Contains(so.Text, "<code>") {
		t.Errorf("the model is not given the top answer as text: %q", so.Text)
	}
	if results[1].Text != "" {
		t.Errorf("a Hacker News story came with text, so it would not be opened: %q", results[1].Text)
	}
	for _, name := range []string{"Hacker News", "Stack Overflow", "GitHub", "browser"} {
		if !strings.Contains(servedBy, name) {
			t.Errorf("the model is not told about %s: %q", name, servedBy)
		}
	}
}

// A result whose text the search service gave is handed over as the page, not
// fetched: Stack Overflow's pages answer Mochiii with HTTP 403.
//
// Neuter check: drop the r.Text branch in fetchPagesConcurrently, and the
// unreachable address is fetched and fails.
func TestAResultWithTextIsNotFetched(t *testing.T) {
	s := builtinTestServer(t)
	pages := s.fetchPagesConcurrently(context.Background(), nil, MCPWebConfig{},
		[]searchResult{{Title: "Q (Stack Overflow)", URL: "https://stackoverflow.com/questions/1/q", Text: "the answer"}})
	if len(pages) != 1 || pages[0].err != nil || pages[0].page.Text != "the answer" {
		t.Fatalf("got %+v", pages)
	}
}

// The browser link: under the answer, for a query only the keyless sources
// answered, written so nothing in the query can act on the terminal or the
// Markdown.
//
// Neuter check: return "" from browserBlock.
func TestASearchNotOfTheWholeWebGetsABrowserLink(t *testing.T) {
	ctx, pages := withPagesRead(context.Background())
	noteSearchForBrowser(ctx, "go 1.27 <release> `notes` [x]\x1b]8;;")
	noteSearchForBrowser(ctx, "go 1.27 <release> `notes` [x]\x1b]8;;") // the same query once
	noteSearchForBrowser(ctx, "second")
	noteSearchForBrowser(ctx, "third, not shown")
	notePageRead(ctx, "https://example.org/a")

	got := pages.under("An answer.")
	if !strings.Contains(got, sourcesReadHeading) || !strings.Contains(got, browserSearchHeading) {
		t.Fatalf("the block lacks the sources or the link:\n%s", got)
	}
	if strings.Index(got, sourcesReadHeading) > strings.Index(got, browserSearchHeading) {
		t.Errorf("the link comes before the sources:\n%s", got)
	}
	link := got[strings.Index(got, browserSearchHeading):]
	if n := strings.Count(link, "\n- <"+browserSearchBase); n != maxBrowserLinks {
		t.Errorf("%d links, want %d:\n%s", n, maxBrowserLinks, link)
	}
	if strings.Contains(link, "third") {
		t.Errorf("more than %d links:\n%s", maxBrowserLinks, link)
	}
	first := strings.SplitN(link, "\n", 3)[1]
	inner := strings.TrimSuffix(strings.TrimPrefix(first, "- <"), ">")
	for _, c := range inner {
		if c < '!' || c > '~' || strings.ContainsRune("<>[]`\"\\", c) {
			t.Errorf("the link holds %q, which could act on the terminal or the Markdown: %q", c, inner)
		}
	}
	if pages.under("  ") != "" {
		t.Error("a link was put under an empty answer")
	}

	quiet, p := withPagesRead(context.Background())
	notePageRead(quiet, "https://example.org/a")
	if strings.Contains(p.under("An answer."), browserSearchHeading) {
		t.Error("a turn whose searches reached the whole web got a browser link")
	}
}

// A user with their own search endpoint chose where their queries go: no link
// to another engine, even when their endpoint finds nothing.
func TestAConfiguredEndpointGetsNoBrowserLink(t *testing.T) {
	s := builtinTestServer(t)
	s.cfg = &Config{MCP: MCPConfig{Web: MCPWebConfig{Endpoint: "http://127.0.0.1:1/", TimeoutSeconds: 1}}}
	ctx, pages := withPagesRead(context.Background())
	args, _ := json.Marshal(map[string]string{"query": "anything"})
	_, _ = s.builtinWebSearch(ctx, args)
	if strings.Contains(pages.under("An answer."), browserSearchHeading) {
		t.Fatal("a configured endpoint's failed search offered DuckDuckGo")
	}
}
