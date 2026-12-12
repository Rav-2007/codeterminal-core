package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// THE DEFECT: with nothing to find, a real model searched and opened guessed
// pages until the turn's step limit, and gave no answer (webbudget.go).
//
// Neuter check: make webLookupStop return false and the fifth search runs.
func TestATurnThatFindsNothingIsToldToAnswer(t *testing.T) {
	s := builtinTestServer(t)
	s.cfg = &Config{MCP: MCPConfig{Web: MCPWebConfig{Endpoint: "http://127.0.0.1:1/", TimeoutSeconds: 1}}}
	ctx, _ := withPagesRead(context.Background())
	args, _ := json.Marshal(map[string]string{"query": "anything"})
	for i := 1; i <= webMissLimit; i++ {
		res, _ := s.builtinWebSearch(ctx, args)
		if strings.Contains(res.Content, "Stop looking") {
			t.Fatalf("search %d was refused before %d had found nothing: %s", i, webMissLimit, res.Content)
		}
	}
	res, _ := s.builtinWebSearch(ctx, args)
	if !res.IsError || !strings.Contains(res.Content, "Stop looking and answer now") {
		t.Fatalf("after %d empty lookups a search still ran: %q", webMissLimit, res.Content)
	}
	fetch, _ := json.Marshal(map[string]string{"url": "https://example.com/"})
	if res, _ := s.builtinWebFetch(ctx, fetch); !strings.Contains(res.Content, "Stop looking") {
		t.Fatalf("after %d empty lookups a page was still opened: %q", webMissLimit, res.Content)
	}
}

// Searches that find something are limited only at webSearchLimit, and a
// different turn starts again from nothing.
func TestTheSearchLimitCountsSearchesNotMisses(t *testing.T) {
	ctx, _ := withPagesRead(context.Background())
	for i := 1; i <= webSearchLimit; i++ {
		if _, stop := webLookupStop(ctx, true); stop {
			t.Fatalf("search %d was stopped; the limit is %d", i, webSearchLimit)
		}
	}
	if _, stop := webLookupStop(ctx, true); !stop {
		t.Fatalf("search %d ran past the limit", webSearchLimit+1)
	}
	if _, stop := webLookupStop(ctx, false); stop {
		t.Fatal("opening a page was stopped by the search limit")
	}
	next, _ := withPagesRead(context.Background())
	if _, stop := webLookupStop(next, true); stop {
		t.Fatal("a new turn inherited the last one's searches")
	}
	if _, stop := webLookupStop(context.Background(), true); stop {
		t.Fatal("a search outside any turn was counted")
	}
}
