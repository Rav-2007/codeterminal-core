package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// SEARCH WITH NO KEY, AFTER DUCKDUCKGO STOPPED ANSWERING (2026-12-10).
//
// web_search read DuckDuckGo's results pages (websearch.go) because they need
// no key. MEASURED 2026-12-10: both pages answer Mochiii's own User-Agent with
// HTTP 202 and a bot check ("anomaly" / "challenge") for every query, so every
// search failed, as "the search response could not be parsed", and a user saw
// the search fail and then the turn give up. Dressing the request up as a
// browser would get past the check; it is a check against exactly this, so the
// daemon does not.
//
// What answers a program with no key, and is meant to:
//
//   - DuckDuckGo's Instant Answer API (api.duckduckgo.com). Topics, not
//     questions: "golang" has an abstract and links, "latest stable go
//     release" has nothing.
//   - Wikipedia's search API. Full-text search of the encyclopedia.
//
// Neither is a web search -- neither knows today's news -- and the result says
// so to the model, which can still open a page it knows with web_fetch. Three
// more keyless sources sit beside them since 2026-12-18 (websearchsources.go):
// Hacker News, Stack Overflow and GitHub. When none finds anything the error
// says that, in the words a user reads in the tool line. A configured endpoint (mcp.web.endpoint) is never fallen back
// from: the user chose where their queries go.

// The keyless endpoints. Vars so tests can point them at a stand-in.
var (
	instantAnswerEndpoint   = "https://api.duckduckgo.com/"
	wikipediaSearchEndpoint = "https://en.wikipedia.org/w/api.php"
)

// errSearchChallenged: a results page answered with a check for humans.
var errSearchChallenged = errors.New("DuckDuckGo blocks automated searches (it answered with a check for humans)")

// unreadablePage is the error for a results page with nothing readable on it:
// a bot check, said as one, or a page whose markup was not understood.
func unreadablePage(backend string, status int, body string) error {
	if status == http.StatusAccepted || (strings.Contains(body, "anomaly") && strings.Contains(body, "challenge")) {
		return errSearchChallenged
	}
	return fmt.Errorf("%w (%s returned %d bytes with no readable results)", errSearchParse, backend, len(body))
}

// challengeSkip is how long a backend that sent a bot check is skipped. Asking
// again at once gets the same check and costs the user a round trip on every
// search; half an hour is long enough to stop that and short enough to notice
// the day it answers again.
const challengeSkip = 30 * time.Minute

var challenged = struct {
	sync.Mutex
	until map[string]time.Time
}{until: map[string]time.Time{}}

// searchOnceUnlessBlocked is searchOnce, except for a backend that sent a bot
// check within challengeSkip, which is not asked again.
func searchOnceUnlessBlocked(ctx context.Context, client *http.Client, be searchBackend, query string, n int) ([]searchResult, bool, error) {
	challenged.Lock()
	blocked := time.Now().Before(challenged.until[be.endpoint])
	challenged.Unlock()
	if blocked {
		return nil, false, fmt.Errorf("%w; not asked again for %v", errSearchChallenged, challengeSkip)
	}
	got, fallback, err := searchOnce(ctx, client, be, query, n)
	if errors.Is(err, errSearchChallenged) {
		challenged.Lock()
		challenged.until[be.endpoint] = time.Now().Add(challengeSkip)
		challenged.Unlock()
	}
	return got, fallback, err
}

// orNoResults is err, or "no results" when every backend answered with none.
func orNoResults(err error) error {
	if err == nil {
		return errors.New("no results")
	}
	return err
}

// keylessServedBy is what the model is told the results came from -- and what
// they are not.
const keylessServedBy = "Wikipedia, DuckDuckGo's instant answers, Hacker News, Stack Overflow and GitHub; " +
	"this is not a full web search -- for a current fact, open the page that states it (an official site, " +
	"its docs, a news site) with web_fetch. The user is shown a link that runs this search in their browser"

// searchKeyless asks every keyless source at once and lists what they found:
// instant answers (the abstract's own source, then the topic's official
// links) then Wikipedia's hits, taking turns (interleave) with Stack
// Overflow, Hacker News and GitHub. pagesErr is why the results pages gave
// nothing.
func searchKeyless(ctx context.Context, client *http.Client, query string, n int, notes []string, pagesErr error) ([]searchResult, string, []string, error) {
	sources := []struct {
		name   string
		search func(context.Context, *http.Client, string, int) ([]searchResult, error)
	}{
		{"duckduckgo-instant", searchInstantAnswers},
		{"wikipedia", searchWikipedia},
		{"stackoverflow", searchStackExchange},
		{"hackernews", searchHackerNews},
		{"github", searchGitHub},
	}
	found := make([][]searchResult, len(sources))
	errs := make([]error, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func() { defer wg.Done(); found[i], errs[i] = src.search(ctx, client, query, n) }()
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", sources[i].name, e))
		}
	}

	var out []searchResult
	seen := map[string]bool{}
	// Instant answers then Wikipedia, as before, as one list; the other three
	// take turns with it.
	lists := append([][]searchResult{append(found[0], found[1]...)}, found[2:]...)
	for _, r := range interleave(lists) {
		if len(out) >= n {
			break
		}
		// Compared unescaped: the instant answer writes /wiki/Go_(x), and a
		// link to the same article written /wiki/Go_%28x%29 is the same page.
		key := r.URL
		if u, err := url.PathUnescape(r.URL); err == nil {
			key = u
		}
		if r.URL == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	if len(out) > 0 {
		notes = append(notes, fmt.Sprintf("results pages unavailable (%v); used the keyless APIs", orNoResults(pagesErr)))
		return out, keylessServedBy, notes, nil
	}
	why := "the search pages gave nothing"
	if errors.Is(pagesErr, errSearchChallenged) {
		why = "DuckDuckGo blocks automated searches"
	}
	return nil, "", notes, fmt.Errorf("nothing found: %s, and Wikipedia, Hacker News, Stack Overflow and GitHub "+
		"had no match. Open a page you know instead with web_fetch (an official site, its docs, a news site); "+
		"the user is shown a link that runs this search in their browser", why)
}

// getJSON GETs endpoint?params and decodes the body into v.
func getJSON(ctx context.Context, client *http.Client, endpoint string, params url.Values, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("the search could not be prepared")
	}
	req.Header.Set("User-Agent", webUserAgent) // Wikimedia asks for one that names the program; it does
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// The cause, without the address (it holds the query): this text goes
		// to the daemon's log only, never to the model.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("the search service could not be reached: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// 2xx, not 200: the Instant Answer API answers 202 with a full body.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the search service returned HTTP %d", resp.StatusCode)
	}
	body, err := readCapped(resp.Body, maxWebFetchBytes)
	if err != nil {
		return fmt.Errorf("the search response could not be read")
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		return errSearchParse
	}
	return nil
}

// searchInstantAnswers asks DuckDuckGo's Instant Answer API.
func searchInstantAnswers(ctx context.Context, client *http.Client, query string, n int) ([]searchResult, error) {
	type topic struct {
		FirstURL string  `json:"FirstURL"`
		Text     string  `json:"Text"`
		Topics   []topic `json:"Topics"`
	}
	var ia struct {
		Heading        string  `json:"Heading"`
		AbstractText   string  `json:"AbstractText"`
		AbstractURL    string  `json:"AbstractURL"`
		AbstractSource string  `json:"AbstractSource"`
		Results        []topic `json:"Results"`
		RelatedTopics  []topic `json:"RelatedTopics"`
	}
	params := url.Values{"q": {query}, "format": {"json"}, "no_html": {"1"}, "skip_disambig": {"1"}, "t": {"mochiii"}}
	if err := getJSON(ctx, client, instantAnswerEndpoint, params, &ia); err != nil {
		return nil, err
	}
	var out []searchResult
	add := func(u, title, snippet string) {
		if len(out) < n && isUsableResultURL(u, "duckduckgo.com") {
			out = append(out, searchResult{Title: normaliseSpace(title), URL: u, Snippet: normaliseSpace(snippet)})
		}
	}
	if ia.AbstractURL != "" {
		add(ia.AbstractURL, strings.TrimSpace(ia.Heading+" ("+ia.AbstractSource+")"), clipUTF8(ia.AbstractText, 300))
	}
	for _, r := range ia.Results {
		add(r.FirstURL, r.Text, "")
	}
	// Related topics link to DuckDuckGo's own pages, which isUsableResultURL
	// drops; one that links elsewhere is kept.
	for _, t := range ia.RelatedTopics {
		add(t.FirstURL, t.Text, "")
	}
	return out, nil
}

// searchWikipedia asks Wikipedia's search API, in English.
func searchWikipedia(ctx context.Context, client *http.Client, query string, n int) ([]searchResult, error) {
	var w struct {
		Query struct {
			Search []struct {
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			} `json:"search"`
		} `json:"query"`
	}
	params := url.Values{"action": {"query"}, "list": {"search"}, "srsearch": {query}, "format": {"json"},
		"srlimit": {strconv.Itoa(n)}, "srprop": {"snippet"}, "utf8": {"1"}}
	if err := getJSON(ctx, client, wikipediaSearchEndpoint, params, &w); err != nil {
		return nil, err
	}
	base, err := url.Parse(wikipediaSearchEndpoint)
	if err != nil {
		return nil, errSearchParse
	}
	var out []searchResult
	for _, h := range w.Query.Search {
		if h.Title == "" {
			continue
		}
		out = append(out, searchResult{
			Title:   h.Title + " (Wikipedia)",
			URL:     wikipediaArticleURL(base, h.Title),
			Snippet: stripTags(h.Snippet),
		})
	}
	return byTitleRelevance(out, query), nil
}

// wikipediaArticleURL is an article's address as Wikipedia writes it:
// /wiki/Go_(programming_language), parentheses and all, so a citation reads as
// the user would see it. A title a URL cannot carry as it is gets escaped.
func wikipediaArticleURL(base *url.URL, title string) string {
	path := "/wiki/" + strings.ReplaceAll(title, " ", "_")
	return (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: path, RawPath: path}).String()
}

// WIKIPEDIA'S SEARCH IS FULL-TEXT, so a question about one trip also finds
// every article that mentions trips: "Modi four-country tour trade deals" read
// "List of trips made by Barack Obama" and "2026 Nepal-Tibet floods", and the
// answer listed them as its sources. Hits whose TITLE shares a word with the
// question come first; when at least two do, the ones that share none are
// dropped. When fewer do ("golang" against "Go (programming language)"), the
// order is Wikipedia's.
func byTitleRelevance(hits []searchResult, query string) []searchResult {
	words := queryWords(query)
	var matched, rest []searchResult
	for _, h := range hits {
		if sharesWord(h.Title, words) {
			matched = append(matched, h)
		} else {
			rest = append(rest, h)
		}
	}
	if len(matched) >= 2 {
		return matched
	}
	return append(matched, rest...)
}

// queryWords are the words of a query worth matching: three letters or more,
// lower-cased, not the glue every question has.
func queryWords(q string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(w)) >= 3 && !glueWords[w] {
			words[w] = true
		}
	}
	return words
}

// sharesWord reports whether title holds one of words.
func sharesWord(title string, words map[string]bool) bool {
	for w := range queryWords(title) {
		if words[w] {
			return true
		}
	}
	return false
}

var glueWords = map[string]bool{
	"the": true, "and": true, "for": true, "what": true, "who": true, "how": true, "why": true, "when": true,
	"where": true, "which": true, "this": true, "that": true, "with": true, "from": true, "about": true,
	"latest": true, "current": true, "news": true, "today": true, "list": true, "are": true, "was": true,
	"does": true, "did": true, "has": true, "have": true, "its": true, "into": true, "than": true,
}
