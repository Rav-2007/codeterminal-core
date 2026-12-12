package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mochiii/protocol"
)

// /skills add (2026-12-06; docs/SKILLS.md): a skill on GitHub, fetched for the
// user to read before anything is written.
//
// THE DAEMON FETCHES AND PARSES; THE CLIENT SHOWS AND WRITES. Fetching here
// keeps network code out of the terminal and uses the agent's guarded client
// (no private addresses, no proxy taken from the environment). Parsing here
// keeps one parser, so what the review shows ("permissions is ignored") is
// what a turn will do. This request writes nothing: the user's yes does that,
// in the client, the way /skills import writes.
//
// Only github.com links, read through GitHub's contents API (one listing per
// folder, without an account: GitHub allows 60 an hour) and its raw-file host.
// Bounded like a skill that is read: 32 files of 32 KB, folders at most
// maxSkillFetchListings deep in total. Nothing fetched is run here: a script in
// it runs later only through run_skill_script (skillscript.go), asked each time.

const (
	maxSkillFetchListings = 8
	maxSkillFetchFolders  = 40
	skillFetchTimeout     = 60 * time.Second
)

// Where a fetch goes. Variables so a test can point them at its own server.
var (
	skillFetchAPI       = "https://api.github.com"
	skillFetchRawPrefix = "https://raw.githubusercontent.com/"
	skillFetchSiteHost  = "github.com"
	skillFetchClient    = func() *http.Client { return webClient(skillFetchTimeout) }
)

var githubNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

// githubLink is a link to a folder in a repository: the default branch when
// ref is "".
type githubLink struct{ owner, repo, ref, dir string }

// parseGitHubSkillLink reads github.com/owner/repo, .../tree/<ref>/<folder>, or
// .../blob/<ref>/<folder>/SKILL.md. A branch with a / in its name is read as
// its first part: link to a tag or a commit instead.
func parseGitHubSkillLink(raw string) (githubLink, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") ||
		(u.Hostname() != "github.com" && u.Hostname() != "www.github.com") || u.User != nil || u.Port() != "" {
		return githubLink{}, errors.New("give a github.com link to a skill's folder, e.g. " +
			"https://github.com/owner/repo/tree/main/skills/name")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return githubLink{}, errors.New("that link names no repository: github.com/owner/repo/...")
	}
	l := githubLink{owner: parts[0], repo: strings.TrimSuffix(parts[1], ".git")}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return githubLink{}, errors.New("that link's path has an empty, . or .. part")
		}
	}
	if !githubNamePattern.MatchString(l.owner) || !githubNamePattern.MatchString(l.repo) {
		return githubLink{}, errors.New("that link's owner or repository is not a GitHub name")
	}
	switch {
	case len(parts) == 2:
	case len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob"):
		l.ref, l.dir = parts[3], strings.Join(parts[4:], "/")
		if parts[2] == "blob" {
			l.dir = path.Dir(l.dir)
			if l.dir == "." {
				l.dir = ""
			}
		}
	default:
		return githubLink{}, errors.New("that is not a link to a folder: use the link of the folder that holds SKILL.md")
	}
	return l, nil
}

// githubEntry is one item of a contents-API folder listing.
type githubEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Type        string `json:"type"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"download_url"`
	HTMLURL     string `json:"html_url"`
}

// skillFetcher is one fetch: the link, its budget, and what was left out.
type skillFetcher struct {
	ctx      context.Context
	client   *http.Client
	link     githubLink
	listings int
	files    []protocol.SkillFile
	skipped  []string
}

// fetchSkill fetches the skill at a GitHub link (InstructionsActionSkillFetch).
func fetchSkill(raw string) (*protocol.SkillFetch, error) {
	link, err := parseGitHubSkillLink(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), skillFetchTimeout)
	defer cancel()
	f := &skillFetcher{ctx: ctx, client: skillFetchClient(), link: link}
	top, err := f.list(link.dir)
	if err != nil {
		return nil, err
	}
	out := &protocol.SkillFetch{From: raw}
	if !hasSkillFile(top) {
		for _, e := range top {
			if e.Type == "dir" && strings.HasPrefix(e.HTMLURL, "https://"+skillFetchSiteHost+"/") && len(out.Folders) < maxSkillFetchFolders {
				out.Folders = append(out.Folders, e.HTMLURL)
			}
		}
		sort.Strings(out.Folders)
		out.Info.Problem = "there is no " + skillFileName + " at this link"
		return out, nil
	}
	if err := f.walk(top, ""); err != nil {
		return nil, err
	}
	sort.SliceStable(f.files, func(i, j int) bool {
		return f.files[i].Path == skillFileName || (f.files[j].Path != skillFileName && f.files[i].Path < f.files[j].Path)
	})
	out.Files, out.Skipped = f.files, f.skipped
	if len(f.files) == 0 || f.files[0].Path != skillFileName {
		out.Info.Problem = "its " + skillFileName + " could not be fetched"
		return out, nil
	}
	folder := link.repo
	if link.dir != "" {
		folder = path.Base(link.dir)
	}
	name := fetchedSkillName(f.files[0].Data, folder)
	if name == "" {
		out.Info = protocol.SkillInfo{Name: folder, Problem: "neither its name nor its folder's is a skill name " +
			"(lowercase letters, digits and -, up to 64)"}
		return out, nil
	}
	sk, why := parseSkill(name, f.files[0].Data)
	// Which of its files could run, by the daemon's own rule (skillscript.go),
	// so the review shows the verdict a turn would reach.
	sizes := map[string]int64{}
	var others []string
	for _, file := range f.files[1:] {
		others, sizes[file.Path] = append(others, file.Path), int64(len(file.Data))
	}
	sort.Strings(others)
	sk.Scripts = runnableSkillScripts(others, func(p string) int64 { return sizes[p] })
	out.Info = skillInfoOf(sk, false)
	out.Info.Name, out.Info.Source, out.Info.Problem = name, "", why
	return out, nil
}

func hasSkillFile(entries []githubEntry) bool {
	for _, e := range entries {
		if e.Type == "file" && e.Name == skillFileName {
			return true
		}
	}
	return false
}

// fetchedSkillName is the name a fetched skill is added under: its front
// matter's name, else its folder's, lowercased; "" when neither is one.
func fetchedSkillName(data []byte, folder string) string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		head, _, _ := strings.Cut(rest, "\n---")
		for _, f := range frontMatterFields(strings.Split(head, "\n")) {
			if f.key == "name" && skillNamePattern.MatchString(f.value) {
				return f.value
			}
		}
	}
	if folder = strings.ToLower(folder); skillNamePattern.MatchString(folder) {
		return folder
	}
	return ""
}

// walk fetches a folder's files, and its folders' while listings are left.
// prefix is the folder's path inside the skill.
func (f *skillFetcher) walk(entries []githubEntry, prefix string) error {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	for _, e := range entries {
		rel := path.Join(prefix, e.Name)
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, `/\`) {
			continue
		}
		switch e.Type {
		case "file":
		case "dir":
			if f.listings >= maxSkillFetchListings {
				f.skipped = append(f.skipped, rel+"/: more folders than a skill is read from")
				continue
			}
			sub, err := f.list(path.Join(f.link.dir, rel))
			if err != nil {
				return err
			}
			if err := f.walk(sub, rel); err != nil {
				return err
			}
			continue
		default:
			f.skipped = append(f.skipped, rel+": a "+e.Type+", not a file")
			continue
		}
		switch {
		case len(f.files) >= maxSkillFilesListed:
			f.skipped = append(f.skipped, rel+fmt.Sprintf(": over %d files", maxSkillFilesListed))
			continue
		case e.Size > maxSkillBytes:
			f.skipped = append(f.skipped, rel+fmt.Sprintf(": %d KB, over %d KB", (e.Size+1023)>>10, maxSkillBytes>>10))
			continue
		case !strings.HasPrefix(e.DownloadURL, skillFetchRawPrefix):
			f.skipped = append(f.skipped, rel+": not served from GitHub's file host")
			continue
		}
		data, err := f.get(e.DownloadURL, maxSkillBytes)
		if err != nil {
			f.skipped = append(f.skipped, rel+": "+err.Error())
			continue
		}
		f.files = append(f.files, protocol.SkillFile{Path: rel, Data: data})
	}
	return nil
}

// list is one folder through the contents API.
func (f *skillFetcher) list(dir string) ([]githubEntry, error) {
	f.listings++
	escaped := make([]string, 0, 4)
	for _, p := range strings.Split(dir, "/") {
		if p != "" {
			escaped = append(escaped, url.PathEscape(p))
		}
	}
	u := skillFetchAPI + "/repos/" + url.PathEscape(f.link.owner) + "/" + url.PathEscape(f.link.repo) +
		"/contents/" + strings.Join(escaped, "/")
	if f.link.ref != "" {
		u += "?ref=" + url.QueryEscape(f.link.ref)
	}
	data, err := f.get(u, 1<<20)
	if err != nil {
		return nil, err
	}
	var entries []githubEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil, errors.New("that link is a file, not a folder: use the link of the folder that holds " + skillFileName)
	}
	return entries, nil
}

// get reads one URL, at most max bytes, saying GitHub's refusals in words.
func (f *skillFetcher) get(u string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mochiii")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub could not be reached: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("GitHub has no such repository, branch or folder (a private repository cannot be fetched)")
	case (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) &&
		resp.Header.Get("X-RateLimit-Remaining") == "0":
		when := ""
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			when = ": it resets at " + time.Unix(reset, 0).Format("15:04")
		}
		return nil, errors.New("GitHub's limit for requests without an account (60 an hour) is used up" + when)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("reading GitHub's answer: %v", err)
	case int64(len(data)) > max:
		return nil, fmt.Errorf("over %d KB", max>>10)
	}
	return data, nil
}
