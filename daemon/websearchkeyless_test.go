package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// keylessStandIn serves, on one address: /html/ as DuckDuckGo's results page
// answering with the bot check it sends today, /ia as the Instant Answer API,
// /w/api.php as Wikipedia's search, and /hn, /se/... and /gh as Hacker News,
// Stack Exchange and GitHub. Each path's hits are counted.
type keylessStandIn struct {
	srv                                   *httptest.Server
	pageHits, ia, wiki, hn, se, seAns, gh atomic.Int64
	instantJSON, wikiJSON                 string
	hnJSON, seJSON, seAnswersJSON, ghJSON string
}

// The bot check, as measured 2026-12-10: HTTP 202, an "anomaly" page.
const challengePage = `<html><body><div class="anomaly-modal__title">Unfortunately, bots use DuckDuckGo too.</div>` +
	`<form id="challenge-form" action="//duckduckgo.com/anomaly.js"></form></body></html>`

func newKeylessStandIn(t *testing.T) *keylessStandIn {
	t.Helper()
	k := &keylessStandIn{instantJSON: `{}`, wikiJSON: `{"query":{"search":[]}}`,
		hnJSON: `{"hits":[]}`, seJSON: `{"items":[]}`, seAnswersJSON: `{"items":[]}`, ghJSON: `{"items":[]}`}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html/":
			k.pageHits.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(challengePage + strings.Repeat(" ", minParsableBody)))
		case "/ia":
			k.ia.Add(1)
			w.WriteHeader(http.StatusAccepted) // as the real one does, with a full body
			_, _ = w.Write([]byte(k.instantJSON))
		case "/w/api.php":
			k.wiki.Add(1)
			if r.UserAgent() != webUserAgent {
				t.Errorf("Wikipedia was asked with User-Agent %q, want Mochiii's own", r.UserAgent())
			}
			_, _ = w.Write([]byte(k.wikiJSON))
		case "/hn":
			k.hn.Add(1)
			_, _ = w.Write([]byte(k.hnJSON))
		case "/se/search":
			k.se.Add(1)
			_, _ = w.Write([]byte(k.seJSON))
		case "/gh":
			k.gh.Add(1)
			_, _ = w.Write([]byte(k.ghJSON))
		default:
			if strings.HasPrefix(r.URL.Path, "/se/questions/") && strings.HasSuffix(r.URL.Path, "/answers") {
				k.seAns.Add(1)
				_, _ = w.Write([]byte(k.seAnswersJSON))
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(k.srv.Close)

	oldBackends, oldIA, oldWiki := searchBackends, instantAnswerEndpoint, wikipediaSearchEndpoint
	oldHN, oldSE, oldSEAns, oldGH := hackerNewsSearchEndpoint, stackExchangeSearchEndpoint, stackExchangeAnswersBase, githubRepoSearchEndpoint
	searchBackends = []searchBackend{{name: "ddg-html", endpoint: k.srv.URL + "/html/", classHint: "result__a"}}
	instantAnswerEndpoint, wikipediaSearchEndpoint = k.srv.URL+"/ia", k.srv.URL+"/w/api.php"
	hackerNewsSearchEndpoint, githubRepoSearchEndpoint = k.srv.URL+"/hn", k.srv.URL+"/gh"
	stackExchangeSearchEndpoint, stackExchangeAnswersBase = k.srv.URL+"/se/search", k.srv.URL+"/se/questions/"
	challenged.Lock()
	challenged.until = map[string]time.Time{}
	challenged.Unlock()
	t.Cleanup(func() {
		searchBackends, instantAnswerEndpoint, wikipediaSearchEndpoint = oldBackends, oldIA, oldWiki
		hackerNewsSearchEndpoint, stackExchangeSearchEndpoint = oldHN, oldSE
		stackExchangeAnswersBase, githubRepoSearchEndpoint = oldSEAns, oldGH
		challenged.Lock()
		challenged.until = map[string]time.Time{}
		challenged.Unlock()
	})
	return k
}

// THE DEFECT: every search failed once DuckDuckGo's results pages started
// answering with a bot check. Now the keyless APIs answer, and the model is
// told what kind of search it got.
//
// Neuter check: return the pages' error from searchWeb instead of calling
// searchKeyless, and this gets no results.
func TestABlockedResultsPageFallsBackToTheKeylessAPIs(t *testing.T) {
	k := newKeylessStandIn(t)
	k.instantJSON = `{"Heading":"Go (programming language)","AbstractSource":"Wikipedia",` +
		`"AbstractText":"Go is a programming language.","AbstractURL":"https://en.wikipedia.org/wiki/Go_(programming_language)",` +
		`"Results":[{"FirstURL":"https://go.dev/","Text":"Official site"}],` +
		`"RelatedTopics":[{"FirstURL":"https://duckduckgo.com/c/Go","Text":"DuckDuckGo's own page"}]}`
	k.wikiJSON = `{"query":{"search":[{"title":"Go (programming language)","snippet":"x"},` +
		`{"title":"Go version history","snippet":"<span class=\"searchmatch\">Go</span> 1.27"}]}}`

	results, servedBy, notes, err := searchWeb(context.Background(), unguardedTestClient(k.srv), MCPWebConfig{}, "golang", 6)
	if err != nil {
		t.Fatalf("searchWeb: %v (notes %v)", err, notes)
	}
	var urls []string
	for _, r := range results {
		urls = append(urls, r.URL)
	}
	want := []string{
		"https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://go.dev/",
		// The stand-in's articles are on its own host, so its copy of the
		// abstract's article is a different page; with the real hosts it is
		// the same URL and is listed once (TestTheSameArticleIsListedOnce).
		k.srv.URL + "/wiki/Go_(programming_language)",
		k.srv.URL + "/wiki/Go_version_history",
	}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Fatalf("results:\n %s\nwant:\n %s", strings.Join(urls, "\n "), strings.Join(want, "\n "))
	}
	if !strings.Contains(servedBy, "not a full web search") || !strings.Contains(servedBy, "web_fetch") {
		t.Errorf("the model is not told what kind of search this was: %q", servedBy)
	}
	for _, r := range results {
		if strings.Contains(r.Snippet, "<span") {
			t.Errorf("a snippet kept Wikipedia's markup: %q", r.Snippet)
		}
	}

	// The bot check is not asked again on the next search.
	before := k.pageHits.Load()
	if _, _, _, err := searchWeb(context.Background(), unguardedTestClient(k.srv), MCPWebConfig{}, "golang", 6); err != nil {
		t.Fatalf("second search: %v", err)
	}
	if got := k.pageHits.Load() - before; got != 0 {
		t.Errorf("the blocked results page was asked %d more time(s) within the skip window", got)
	}
}

// Nothing anywhere: the error says why and what to do, in the words the user
// reads in the tool line.
func TestNothingFoundSaysWhyAndWhatToDo(t *testing.T) {
	k := newKeylessStandIn(t)
	_, _, _, err := searchWeb(context.Background(), unguardedTestClient(k.srv), MCPWebConfig{}, "latest stable go release", 6)
	if err == nil {
		t.Fatal("no results anywhere, and no error")
	}
	for _, want := range []string{"nothing found", "DuckDuckGo blocks automated searches", "web_fetch"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not say %q", err, want)
		}
	}
	for name, n := range map[string]int64{"instant answers": k.ia.Load(), "Wikipedia": k.wiki.Load(),
		"Hacker News": k.hn.Load(), "Stack Exchange": k.se.Load(), "GitHub": k.gh.Load()} {
		if n != 1 {
			t.Errorf("asked %s %d time(s), want 1", name, n)
		}
	}
	if k.seAns.Load() != 0 {
		t.Errorf("asked Stack Exchange for answers to %d question(s) it did not find", k.seAns.Load())
	}
}

// The user's own endpoint is never fallen back from: their queries go only
// where they said.
func TestAConfiguredEndpointNeverReachesTheKeylessAPIs(t *testing.T) {
	k := newKeylessStandIn(t)
	_, _, _, err := searchWeb(context.Background(), unguardedTestClient(k.srv),
		MCPWebConfig{Endpoint: k.srv.URL + "/html/"}, "q", 5)
	if err == nil {
		t.Fatal("a configured endpoint that sent a bot check returned results")
	}
	if n := k.ia.Load() + k.wiki.Load() + k.hn.Load() + k.se.Load() + k.gh.Load(); n != 0 {
		t.Errorf("a configured endpoint's query went to the keyless APIs (%d requests)", n)
	}
}

// A page that is not a bot check is still a parse failure, as before.
func TestAnUnreadablePageIsNotCalledABotCheck(t *testing.T) {
	if err := unreadablePage("x", http.StatusOK, strings.Repeat("<p>hello</p>", 300)); !strings.Contains(err.Error(), "could not be parsed") {
		t.Errorf("an unreadable 200 page became %v", err)
	}
	if err := unreadablePage("x", http.StatusAccepted, "anything"); err != errSearchChallenged {
		t.Errorf("a 202 became %v", err)
	}
}

// The instant answer's abstract usually IS a Wikipedia article, and Wikipedia
// then finds it too: one page, opened once.
func TestTheSameArticleIsListedOnce(t *testing.T) {
	k := newKeylessStandIn(t)
	k.instantJSON = `{"Heading":"Go","AbstractSource":"Wikipedia","AbstractText":"Go.","AbstractURL":"` +
		k.srv.URL + `/wiki/Go_(programming_language)"}`
	k.wikiJSON = `{"query":{"search":[{"title":"Go (programming language)","snippet":"x"}]}}`
	results, _, _, err := searchWeb(context.Background(), unguardedTestClient(k.srv), MCPWebConfig{}, "golang", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("the same article was listed %d times: %+v", len(results), results)
	}
}

// The off-topic sources a real run listed: hits that share no word of the
// question with their title are not opened when others do.
//
// Neuter check: return hits unchanged from byTitleRelevance.
func TestOffTopicWikipediaHitsAreNotOpened(t *testing.T) {
	hits := []searchResult{
		{Title: "List of international presidential trips made by Barack Obama (Wikipedia)"},
		{Title: "Foreign policy of the Modi government (Wikipedia)"},
		{Title: "2026 Nepal–Tibet floods (Wikipedia)"},
		{Title: "List of international prime ministerial trips made by Narendra Modi (Wikipedia)"},
	}
	got := byTitleRelevance(hits, "Modi four-country foreign tour trade deals")
	var titles []string
	for _, h := range got {
		titles = append(titles, h.Title)
	}
	want := "Foreign policy of the Modi government (Wikipedia) | List of international prime ministerial trips made by Narendra Modi (Wikipedia)"
	if strings.Join(titles, " | ") != want {
		t.Fatalf("kept %q", titles)
	}
	// Too few titles match to judge: Wikipedia's order stands.
	few := []searchResult{{Title: "Go (programming language) (Wikipedia)"}, {Title: "YouTube (Wikipedia)"}}
	if got := byTitleRelevance(few, "golang"); len(got) != 2 || got[0].Title != few[0].Title {
		t.Fatalf("a query no title matches lost hits: %+v", got)
	}
}
