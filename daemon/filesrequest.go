package main

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"mochiii/protocol"
)

// THE NAMES AN @ OFFERS (protocol/files.go, 2026-12-11).
//
// The list comes from projectNames, the walk list_directory and grep follow,
// which names a file only when read_file's gate lets it through. So the popup
// never offers a name that attaching would refuse (attachedfile.go): no
// .git or .mochiii, no secrets file, nothing ignored or under a pruned folder.
//
// A keystroke asks again, so the walk is kept for filesCacheTTL: typing a name
// walks the project once, not once a letter.

const (
	filesDefaultLimit = 30
	filesMaxLimit     = 100
	filesCacheTTL     = 5 * time.Second
)

// filesCache is the last walk: one project's names, and when they were read.
var filesCache struct {
	sync.Mutex
	root  string
	at    time.Time
	names []string
}

// isFilesRequest recognises the request by its discriminator.
func isFilesRequest(raw json.RawMessage) bool {
	fields, ok := requestFields(raw)
	if !ok {
		return false
	}
	return hasBoolKey(fields, "files")
}

// handleFiles answers a FilesRequest.
func (s *Server) handleFiles(ctx context.Context, enc *json.Encoder, req protocol.FilesRequest) {
	resp := protocol.FilesResponse{ProtocolVersion: protocol.ProtocolVersion}
	root, err := s.realWorkspaceRoot()
	if err != nil {
		resp.Error = "no project is open here"
	} else {
		limit := req.Limit
		if limit <= 0 {
			limit = filesDefaultLimit
		}
		resp.Paths = rankProjectNames(projectNamesCached(ctx, root), req.Query, min(limit, filesMaxLimit))
	}
	if err := enc.Encode(resp); err != nil {
		s.logger.Printf("files answer write error: %v", err)
	}
}

// projectNamesCached is the project's files and folders (a folder's name ends
// in "/"), walked at most once in filesCacheTTL.
func projectNamesCached(ctx context.Context, root string) []string {
	filesCache.Lock()
	defer filesCache.Unlock()
	if filesCache.root == root && time.Since(filesCache.at) < filesCacheTTL {
		return filesCache.names
	}
	files, _ := projectNames(ctx, root, false)
	dirs, _ := projectNames(ctx, root, true)
	names := make([]string, 0, len(files)+len(dirs))
	names = append(names, files...)
	for _, d := range dirs {
		names = append(names, d+"/")
	}
	if ctx.Err() == nil {
		filesCache.root, filesCache.at, filesCache.names = root, time.Now(), names
	}
	return names
}

// rankProjectNames picks up to limit names for query, best first: a name
// whose last part starts with it, then a path that starts with it, then one
// that holds it, then one that holds its letters in order. A tie goes to the
// shorter path, then the alphabet. An empty query lists the project's top.
func rankProjectNames(names []string, query string, limit int) []string {
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(query), "./"))
	type scored struct {
		name  string
		score int
	}
	var found []scored
	for _, name := range names {
		trimmed := strings.TrimSuffix(name, "/")
		if q == "" {
			if !strings.Contains(trimmed, "/") {
				found = append(found, scored{name, 0})
			}
			continue
		}
		lower := strings.ToLower(name)
		base := strings.ToLower(trimmed[strings.LastIndexByte(trimmed, '/')+1:])
		switch {
		case strings.HasPrefix(base, q):
			found = append(found, scored{name, 0})
		case strings.HasPrefix(lower, q):
			found = append(found, scored{name, 1})
		case strings.Contains(lower, q):
			found = append(found, scored{name, 2})
		case holdsInOrder(lower, q):
			found = append(found, scored{name, 3})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.score != b.score {
			return a.score < b.score
		}
		if len(a.name) != len(b.name) {
			return len(a.name) < len(b.name)
		}
		return a.name < b.name
	})
	out := make([]string, 0, min(limit, len(found)))
	for _, f := range found {
		if len(out) == limit {
			break
		}
		out = append(out, f.name)
	}
	return out
}

// holdsInOrder reports whether every letter of q appears in s, in order.
func holdsInOrder(s, q string) bool {
	want := []rune(q)
	i := 0
	for _, r := range s {
		if i < len(want) && r == want[i] {
			i++
		}
	}
	return i == len(want)
}
