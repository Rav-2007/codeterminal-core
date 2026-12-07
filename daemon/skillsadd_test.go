package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mochiii/protocol"
)

// /skills add (skillsadd.go).

// fakeGitHub serves a contents API and a raw-file host from one test server:
// tree maps a folder ("" is the repository's top) to its entries, raw a file's
// path to its bytes; a download_url of "raw:<path>" is served as this server's.
// It counts what it was asked.
func fakeGitHub(t *testing.T, tree map[string][]githubEntry, raw map[string]string) *int {
	t.Helper()
	asked := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked++
		if p, ok := strings.CutPrefix(r.URL.Path, "/raw/"); ok {
			body, found := raw[p]
			if !found {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
			return
		}
		dir, ok := strings.CutPrefix(r.URL.Path, "/repos/o/r/contents")
		entries, found := tree[strings.Trim(dir, "/")]
		if !ok || !found {
			http.NotFound(w, r)
			return
		}
		served := make([]githubEntry, len(entries))
		for i, e := range entries {
			if rest, ok := strings.CutPrefix(e.DownloadURL, "raw:"); ok {
				e.DownloadURL = "http://" + r.Host + "/raw/" + rest
			}
			served[i] = e
		}
		_ = json.NewEncoder(w).Encode(served)
	}))
	t.Cleanup(srv.Close)
	api, prefix, client := skillFetchAPI, skillFetchRawPrefix, skillFetchClient
	t.Cleanup(func() { skillFetchAPI, skillFetchRawPrefix, skillFetchClient = api, prefix, client })
	skillFetchAPI, skillFetchRawPrefix = srv.URL, srv.URL+"/raw/"
	skillFetchClient = srv.Client
	return asked
}

func rawEntry(dir, name string, size int) githubEntry {
	p := strings.TrimPrefix(dir+"/"+name, "/")
	return githubEntry{Name: name, Path: p, Type: "file", Size: int64(size), DownloadURL: "raw:" + p}
}

const fetchedPDF = "---\nname: pdf\ndescription: Fill and read PDF forms.\nlicense: Apache-2.0\npermissions: [bash]\n---\nRun scripts/fill.py.\n"

// A SKILL IS FETCHED WHOLE AND READ BY THE ONE PARSER: SKILL.md first, its
// folders' files at their paths, the keys a turn ignores said, what was left out
// said, and the name from its front matter.
//
// Neuter check: drop the e.Size > maxSkillBytes case in walk.
func TestASkillOnGitHubIsFetchedForReview(t *testing.T) {
	tree := map[string][]githubEntry{
		"skills/PDF": {rawEntry("skills/PDF", "SKILL.md", len(fetchedPDF)), rawEntry("skills/PDF", "forms.md", 6),
			{Name: "scripts", Type: "dir"}, rawEntry("skills/PDF", "big.bin", maxSkillBytes+1), {Name: "link", Type: "symlink"},
			{Name: "elsewhere.md", Type: "file", Size: 3, DownloadURL: "https://example.com/elsewhere.md"}},
		"skills/PDF/scripts": {rawEntry("skills/PDF/scripts", "fill.py", 5)},
	}
	raw := map[string]string{"skills/PDF/SKILL.md": fetchedPDF, "skills/PDF/forms.md": "Forms.",
		"skills/PDF/scripts/fill.py": "pass\n", "skills/PDF/big.bin": strings.Repeat("x", maxSkillBytes+1)}
	fakeGitHub(t, tree, raw)
	got, err := fetchSkill("https://github.com/o/r/tree/main/skills/PDF")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range got.Files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, " ") != "SKILL.md forms.md scripts/fill.py" {
		t.Errorf("fetched %v", paths)
	}
	if got.Info.Name != "pdf" || got.Info.Problem != "" || got.Info.Description != "Fill and read PDF forms." {
		t.Errorf("read as %+v", got.Info)
	}
	notes := strings.Join(got.Info.Notes, "\n")
	if !strings.Contains(notes, "permissions is not used") || strings.Contains(notes, "license") {
		t.Errorf("the notes are:\n%s", notes)
	}
	skipped := strings.Join(got.Skipped, "\n")
	for _, want := range []string{"big.bin: 33 KB, over 32 KB", "link: a symlink", "elsewhere.md: not served from GitHub's file host"} {
		if !strings.Contains(skipped, want) {
			t.Errorf("skipped lacks %q:\n%s", want, skipped)
		}
	}
}

// A LINK WITHOUT A SKILL.md LISTS ITS FOLDERS, as github.com links to add one
// by; nothing else is fetched.
func TestALinkWithoutASkillListsItsFolders(t *testing.T) {
	asked := fakeGitHub(t, map[string][]githubEntry{
		"": {{Name: "skills", Type: "dir", HTMLURL: "https://github.com/o/r/tree/main/skills"},
			{Name: "evil", Type: "dir", HTMLURL: "https://evil.example/o/r"}, rawEntry("", "README.md", 4)},
	}, nil)
	got, err := fetchSkill("github.com/o/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 0 || got.Info.Problem == "" || strings.Join(got.Folders, " ") != "https://github.com/o/r/tree/main/skills" {
		t.Errorf("got %+v", got)
	}
	if *asked != 1 {
		t.Errorf("%d requests for one listing", *asked)
	}
}

// ONLY github.com FOLDER LINKS ARE TAKEN.
//
// Neuter check: drop the Hostname() checks in parseGitHubSkillLink.
func TestOnlyGitHubFolderLinksAreTaken(t *testing.T) {
	for raw, want := range map[string]githubLink{
		"https://github.com/o/r":                               {owner: "o", repo: "r"},
		"github.com/o/r.git":                                   {owner: "o", repo: "r"},
		"https://github.com/o/r/tree/v1.2/skills/pdf/":         {owner: "o", repo: "r", ref: "v1.2", dir: "skills/pdf"},
		"https://github.com/o/r/blob/main/skills/pdf/SKILL.md": {owner: "o", repo: "r", ref: "main", dir: "skills/pdf"},
		"https://github.com/o/r/blob/main/SKILL.md":            {owner: "o", repo: "r", ref: "main"},
	} {
		if got, err := parseGitHubSkillLink(raw); err != nil || got != want {
			t.Errorf("%s: %+v, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"https://gitlab.com/o/r", "https://github.com.evil.example/o/r", "https://x@github.com/o/r",
		"https://github.com:8443/o/r", "file:///etc/passwd", "https://github.com/o", "https://github.com/o/r/tree/main/../x",
		"https://github.com/o/r/pulls", "https://raw.githubusercontent.com/o/r/main/SKILL.md"} {
		if _, err := parseGitHubSkillLink(raw); err == nil {
			t.Errorf("%s was taken", raw)
		}
	}
}

// GITHUB'S REFUSALS ARE SAID IN WORDS: no such folder, the hourly limit.
func TestGitHubsRefusalsAreSaid(t *testing.T) {
	fakeGitHub(t, nil, nil)
	if _, err := fetchSkill("https://github.com/o/r/tree/main/none"); err == nil || !strings.Contains(err.Error(), "no such repository") {
		t.Errorf("a missing folder: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1700000000")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	skillFetchAPI = srv.URL
	if _, err := fetchSkill("https://github.com/o/r"); err == nil || !strings.Contains(err.Error(), "60 an hour") {
		t.Errorf("the limit: %v", err)
	}
}

// THE REQUEST NEEDS NO PROJECT AND WRITES NOTHING: it answers with the fetch.
func TestAFetchIsAnsweredWithoutAProject(t *testing.T) {
	fakeGitHub(t, map[string][]githubEntry{"": {rawEntry("", "SKILL.md", 10)}},
		map[string]string{"SKILL.md": "---\ndescription: Do it.\n---\nSteps.\n"})
	s := &Server{}
	resp := s.instructionsAnswer(protocol.InstructionsRequest{Action: protocol.InstructionsActionSkillFetch, Text: "github.com/o/r"})
	if resp.Error != "" || resp.Fetched == nil || resp.Fetched.Info.Name != "r" || len(resp.Fetched.Files) != 1 {
		t.Errorf("answered %+v", resp)
	}
}
