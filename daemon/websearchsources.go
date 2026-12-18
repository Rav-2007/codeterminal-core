package main

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// THREE MORE SOURCES WITH NO KEY, FOR WHAT WIKIPEDIA DOES NOT KNOW (2026-12-18).
//
// Wikipedia and the Instant Answer API know topics, not this week, and not
// most coding questions. The owner chose (2026-12-18) more keyless sources
// over a keyed search service. Each of these is a public API that answers a
// program by name, Mochiii's own User-Agent, with no key:
//
//   - Hacker News search (hn.algolia.com): stories by title. What was
//     released, announced or argued about, and when.
//   - Stack Exchange (api.stackexchange.com): Stack Overflow questions, with
//     the top answer's text. stackoverflow.com's own pages answer Mochiii with
//     HTTP 403 (measured 2026-12-18), so the answer is taken from the API and
//     handed to the model as the page's text (searchResult.Text) instead of
//     being fetched. The API allows 300 requests a day per address without a
//     key; a search costs two.
//   - GitHub repository search (api.github.com): projects by name and
//     description. 10 searches a minute per address without a key.
//
// Each one is asked for titles that contain the query's words, and a hit whose
// title shares none of them is dropped (onTopic): a full-text match on a
// question's body is how Wikipedia came to list a president's trips for a
// question about a prime minister's.
//
// None of these is a web search either. The result says so, and the user is
// given a link that runs the search in their own browser (websources.go).

// The endpoints. Vars so tests can point them at a stand-in.
var (
	hackerNewsSearchEndpoint    = "https://hn.algolia.com/api/v1/search"
	stackExchangeSearchEndpoint = "https://api.stackexchange.com/2.3/search/advanced"
	stackExchangeAnswersBase    = "https://api.stackexchange.com/2.3/questions/"
	githubRepoSearchEndpoint    = "https://api.github.com/search/repositories"
)

// stackAnswerChars bounds one Stack Overflow answer's text, as perPageChars
// bounds a fetched page's.
const stackAnswerChars = perPageChars

// searchHackerNews asks Hacker News for stories whose title matches.
func searchHackerNews(ctx context.Context, client *http.Client, query string, n int) ([]searchResult, error) {
	var hn struct {
		Hits []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			ObjectID  string `json:"objectID"`
			Points    int    `json:"points"`
			CreatedAt string `json:"created_at"`
		} `json:"hits"`
	}
	params := url.Values{"query": {query}, "tags": {"story"}, "hitsPerPage": {strconv.Itoa(n)},
		"restrictSearchableAttributes": {"title"}}
	if err := getJSON(ctx, client, hackerNewsSearchEndpoint, params, &hn); err != nil {
		return nil, err
	}
	var out []searchResult
	for _, h := range hn.Hits {
		link := h.URL
		if link == "" { // an Ask HN: the discussion is the story
			link = "https://news.ycombinator.com/item?id=" + url.QueryEscape(h.ObjectID)
		}
		date, _, _ := strings.Cut(h.CreatedAt, "T")
		out = append(out, searchResult{
			Title:   normaliseSpace(h.Title) + " (Hacker News)",
			URL:     link,
			Snippet: fmt.Sprintf("posted %s, %d points", date, h.Points),
		})
	}
	return onTopic(out, query), nil
}

// searchStackExchange asks Stack Overflow for questions that match, then for
// the top answer of each, in one more request.
func searchStackExchange(ctx context.Context, client *http.Client, query string, n int) ([]searchResult, error) {
	var found struct {
		Items []struct {
			QuestionID int    `json:"question_id"`
			Title      string `json:"title"`
			Link       string `json:"link"`
			Score      int    `json:"score"`
			IsAnswered bool   `json:"is_answered"`
		} `json:"items"`
	}
	params := url.Values{"q": {query}, "site": {"stackoverflow"}, "order": {"desc"}, "sort": {"relevance"},
		"answers": {"1"}, "pagesize": {strconv.Itoa(n)}}
	if err := getJSON(ctx, client, stackExchangeSearchEndpoint, params, &found); err != nil {
		return nil, err
	}
	var out []searchResult
	var ids []string
	for _, q := range found.Items {
		if q.Link == "" {
			continue
		}
		out = append(out, searchResult{
			Title:   html.UnescapeString(normaliseSpace(q.Title)) + " (Stack Overflow)",
			URL:     q.Link,
			Snippet: fmt.Sprintf("score %d, answered: %t", q.Score, q.IsAnswered),
		})
		ids = append(ids, strconv.Itoa(q.QuestionID))
	}
	out = onTopic(out, query)
	if len(out) == 0 {
		return nil, nil
	}

	// The top answer of each, by votes, as the text the model reads. A failure
	// here keeps the questions: their titles are still a result.
	var answers struct {
		Items []struct {
			QuestionID int    `json:"question_id"`
			Score      int    `json:"score"`
			IsAccepted bool   `json:"is_accepted"`
			Body       string `json:"body"`
		} `json:"items"`
	}
	aparams := url.Values{"site": {"stackoverflow"}, "order": {"desc"}, "sort": {"votes"},
		"filter": {"withbody"}, "pagesize": {"30"}}
	if err := getJSON(ctx, client, stackExchangeAnswersBase+strings.Join(ids, ";")+"/answers", aparams, &answers); err != nil {
		return out, nil
	}
	// The results kept their question's link; find each one's id again.
	idOf := map[string]int{}
	for _, q := range found.Items {
		idOf[q.Link] = q.QuestionID
	}
	sort.SliceStable(answers.Items, func(i, j int) bool { return answers.Items[i].Score > answers.Items[j].Score })
	top := map[int]string{}
	for _, a := range answers.Items {
		if _, have := top[a.QuestionID]; have {
			continue
		}
		_, text := extractReadableText("<html><body>"+a.Body+"</body></html>", "text/html")
		label := fmt.Sprintf("Top answer (score %d)", a.Score)
		if a.IsAccepted {
			label = fmt.Sprintf("Accepted answer (score %d)", a.Score)
		}
		top[a.QuestionID] = label + ":\n" + clipChars(text, stackAnswerChars)
	}
	for i := range out {
		if t, ok := top[idOf[out[i].URL]]; ok && strings.TrimSpace(t) != "" {
			out[i].Text = t
		}
	}
	return out, nil
}

// searchGitHub asks GitHub for repositories that match.
func searchGitHub(ctx context.Context, client *http.Client, query string, n int) ([]searchResult, error) {
	var gh struct {
		Items []struct {
			FullName    string `json:"full_name"`
			HTMLURL     string `json:"html_url"`
			Description string `json:"description"`
			Stars       int    `json:"stargazers_count"`
			PushedAt    string `json:"pushed_at"`
		} `json:"items"`
	}
	params := url.Values{"q": {query}, "per_page": {strconv.Itoa(n)}}
	if err := getJSON(ctx, client, githubRepoSearchEndpoint, params, &gh); err != nil {
		return nil, err
	}
	var out []searchResult
	for _, r := range gh.Items {
		date, _, _ := strings.Cut(r.PushedAt, "T")
		snippet := fmt.Sprintf("%d stars, last pushed %s", r.Stars, date)
		if d := normaliseSpace(r.Description); d != "" {
			snippet = clipUTF8(d, 200) + " — " + snippet
		}
		out = append(out, searchResult{
			// queryWords splits the name at its punctuation, so onTopic
			// finds "mochiii" in Rav-2007/Mochiii.
			Title:   r.FullName + " (GitHub)",
			URL:     r.HTMLURL,
			Snippet: snippet,
		})
	}
	return onTopic(out, query), nil
}

// onTopic keeps the hits whose title shares a word with the query, in the
// service's order.
func onTopic(hits []searchResult, query string) []searchResult {
	words := queryWords(query)
	var out []searchResult
	for _, h := range hits {
		if sharesWord(h.Title, words) {
			out = append(out, h)
		}
	}
	return out
}

// interleave takes one result from each list in turn, so that every source
// that found something has a result near the top, where the pages are opened.
func interleave(lists [][]searchResult) []searchResult {
	var out []searchResult
	for i := 0; ; i++ {
		took := false
		for _, l := range lists {
			if i < len(l) {
				out = append(out, l[i])
				took = true
			}
		}
		if !took {
			break
		}
	}
	return out
}
