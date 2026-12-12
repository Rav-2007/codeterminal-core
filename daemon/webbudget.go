package main

import (
	"context"
	"fmt"

	"mochiii/daemon/mcp"
)

// A TURN STOPS LOOKING WHEN THE WEB HAS NOTHING (2026-12-10, real model).
//
// A pasted news paragraph and "check the web": with no search that knows the
// news (websearchkeyless.go), the model searched eight times, opened guessed
// news addresses that answered 404, reached the turn's limit of 16 steps after
// 150 seconds, and gave no answer at all. Every lookup that finds nothing is a
// step and a model call, and nothing said "enough".
//
// So a turn counts the web lookups that came back empty -- a search with no
// results, a page that could not be opened -- and after webMissLimit of them,
// and after webSearchLimit searches whatever they found, the web tools answer
// "answer with what you have" instead of looking again. Lookups that find
// something are not limited: a turn that keeps learning keeps going.
const (
	webMissLimit   = 4
	webSearchLimit = 8
)

// webLookupStop says whether this turn should stop looking, and the tool
// result that tells the model so. search is true for web_search, which also
// counts toward webSearchLimit. Outside an agent turn nothing is counted.
func webLookupStop(ctx context.Context, search bool) (mcp.Result, bool) {
	p, ok := ctx.Value(pagesReadKey{}).(*pagesRead)
	if !ok || p == nil {
		return mcp.Result{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	why := ""
	switch {
	case p.webMisses >= webMissLimit:
		why = fmt.Sprintf("%d web lookups in this turn found nothing", p.webMisses)
	case search && p.webSearches >= webSearchLimit:
		why = fmt.Sprintf("this turn has already searched %d times", p.webSearches)
	}
	if why != "" {
		res, _ := toolError("not looked up: %s. Stop looking and answer now from what you have already read; "+
			"tell the user plainly what you could not find or confirm on the web.", why)
		return res, true
	}
	if search {
		p.webSearches++
	}
	return mcp.Result{}, false
}

// noteWebMiss counts a lookup that came back empty.
func noteWebMiss(ctx context.Context) {
	if p, ok := ctx.Value(pagesReadKey{}).(*pagesRead); ok && p != nil {
		p.mu.Lock()
		p.webMisses++
		p.mu.Unlock()
	}
}
