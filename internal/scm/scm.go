// Package scm reads commits from a hosted Git provider's REST API.
//
// It is what lets a repository be connected by its URL alone: the change
// timeline needs the commit log and each commit's diff, and both GitHub and
// GitLab serve those over HTTP without anybody cloning anything. The indexer
// still needs a working tree; this package never pretends to be one.
package scm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Repo is what a client needs to know about a repository.
type Repo struct {
	// Provider is github, gitlab or gitlab_self_managed.
	Provider string
	// URL is the browsable root, https://github.com/acme/orders.
	URL string
	// Project is owner/name on GitHub, the path or numeric id on GitLab.
	Project string
	Branch  string
	Token   string
}

// Commit is one commit as the change timeline shows it.
type Commit struct {
	SHA       string    `json:"sha"`
	Short     string    `json:"short_sha"`
	Title     string    `json:"title"`
	Message   string    `json:"message,omitempty"`
	Author    string    `json:"author"`
	Email     string    `json:"email,omitempty"`
	AvatarURL string    `json:"avatar_url,omitempty"`
	When      time.Time `json:"timestamp"`
	WebURL    string    `json:"web_url,omitempty"`
	Additions int       `json:"additions"`
	Deletions int       `json:"deletions"`
	Files     int       `json:"files,omitempty"`
	Parents   int       `json:"parents,omitempty"`
}

// File is one file's change in a commit, with its patch.
type File struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	// Patch is the unified diff of the file. Empty for a binary file or one
	// the provider judged too large to render.
	Patch string `json:"patch,omitempty"`
}

// CommitDetail is a commit with its diff.
type CommitDetail struct {
	Commit
	FileChanges []File `json:"file_changes"`
	// Truncated is true when the provider cut the file list.
	Truncated bool `json:"truncated,omitempty"`
}

// ListOptions bounds a commit listing.
type ListOptions struct {
	Since time.Time
	Until time.Time
	// Ref is a branch, tag or SHA; empty is the repository's branch.
	Ref   string
	Path  string
	Limit int
}

// Errors the API maps to a status a person can act on.
var (
	ErrUnauthorized = errors.New("the provider refused the token")
	ErrNotFound     = errors.New("the provider has no such repository or commit")
	ErrUnsupported  = errors.New("this provider has no commit API")
)

// Client reads commits from one provider.
type Client interface {
	Commits(ctx context.Context, repo Repo, opts ListOptions) ([]Commit, error)
	Commit(ctx context.Context, repo Repo, sha string) (CommitDetail, error)
}

// NewHTTPClient is the client provider calls use in production.
//
// The repository URL is typed by a person, so every request it causes is one
// the server makes on their behalf. Private addresses stay allowed — a GitLab
// on the office network is the main case — but loopback, link-local (where
// cloud metadata endpoints live), multicast and unspecified addresses are
// refused at connect time, after DNS, and redirects are never followed.
func NewHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return fmt.Errorf("scm: %q is not an address", host)
			}
			if blockedAddress(ip) {
				return fmt.Errorf("scm: refusing to connect to %s", ip)
			}
			return nil
		},
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialer.DialContext
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func blockedAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified()
}

var projectPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+|[0-9]+)$`)

// ValidateRepo refuses anything a provider request must not be built from:
// a non-http(s) URL, credentials in it, or a project path that could step
// out of the API path it is spliced into.
func ValidateRepo(repo Repo) error {
	parsed, err := url.Parse(repo.URL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("scm: %q is not an http(s) repository URL", repo.URL)
	}
	if !projectPattern.MatchString(repo.Project) || strings.Contains(repo.Project, "..") {
		return fmt.Errorf("scm: %q is not a project path", repo.Project)
	}
	return nil
}

// webURL keeps a provider-supplied link only when it is http(s): it is
// rendered as an href in the console.
func webURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return ""
	}
	return raw
}

// For returns the client for a provider.
func For(provider string, httpClient *http.Client) (Client, error) {
	if httpClient == nil {
		httpClient = NewHTTPClient()
	}
	switch provider {
	case "github":
		return &github{http: httpClient}, nil
	case "gitlab", "gitlab_self_managed":
		return &gitlab{http: httpClient}, nil
	default:
		return nil, ErrUnsupported
	}
}

// maxPatch bounds one file's patch in a response. A generated lockfile diff
// is megabytes and nobody reads it in a browser.
const maxPatch = 200 << 10

func get(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, into any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "helios-apm")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("scm: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("scm: read: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrUnauthorized, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("scm: the provider answered HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return nil, errors.New("scm: the provider's answer is not the JSON expected")
	}
	return resp.Header, nil
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func limitOf(opts ListOptions) int {
	if opts.Limit <= 0 || opts.Limit > 100 {
		return 100
	}
	return opts.Limit
}

func splitMessage(message string) (title, rest string) {
	message = strings.TrimSpace(message)
	title, rest, _ = strings.Cut(message, "\n")
	return strings.TrimSpace(title), strings.TrimSpace(rest)
}

func clip(patch string) string {
	if len(patch) > maxPatch {
		return patch[:maxPatch] + "\n… (truncated)"
	}
	return patch
}

// --- GitHub -----------------------------------------------------------------

type github struct{ http *http.Client }

// apiBase is api.github.com for github.com and /api/v3 on an Enterprise host.
func (g *github) apiBase(repo Repo) (string, error) {
	parsed, err := url.Parse(repo.URL)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("scm: %q is not a repository URL", repo.URL)
	}
	if parsed.Host == "github.com" || parsed.Host == "www.github.com" {
		return "https://api.github.com", nil
	}
	return parsed.Scheme + "://" + parsed.Host + "/api/v3", nil
}

func (g *github) headers(repo Repo) map[string]string {
	h := map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
	if repo.Token != "" {
		h["Authorization"] = "Bearer " + repo.Token
	}
	return h
}

type githubCommit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Name  string    `json:"name"`
			Email string    `json:"email"`
			Date  time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
	Author *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"author"`
	Parents []struct{} `json:"parents"`
	Stats   *struct {
		Additions int `json:"additions"`
		Deletions int `json:"deletions"`
	} `json:"stats"`
	Files []struct {
		Filename         string `json:"filename"`
		PreviousFilename string `json:"previous_filename"`
		Status           string `json:"status"`
		Additions        int    `json:"additions"`
		Deletions        int    `json:"deletions"`
		Patch            string `json:"patch"`
	} `json:"files"`
}

func (c githubCommit) toCommit() Commit {
	title, rest := splitMessage(c.Commit.Message)
	out := Commit{
		SHA: c.SHA, Short: short(c.SHA), Title: title, Message: rest,
		Author: c.Commit.Author.Name, Email: c.Commit.Author.Email, When: c.Commit.Author.Date,
		WebURL: webURL(c.HTMLURL), Parents: len(c.Parents),
	}
	if c.Author != nil {
		out.AvatarURL = webURL(c.Author.AvatarURL)
		if out.Author == "" {
			out.Author = c.Author.Login
		}
	}
	if c.Stats != nil {
		out.Additions, out.Deletions = c.Stats.Additions, c.Stats.Deletions
	}
	return out
}

func (g *github) Commits(ctx context.Context, repo Repo, opts ListOptions) ([]Commit, error) {
	if err := ValidateRepo(repo); err != nil {
		return nil, err
	}
	base, err := g.apiBase(repo)
	if err != nil {
		return nil, err
	}
	q := url.Values{"per_page": {strconv.Itoa(limitOf(opts))}}
	if ref := firstOf(opts.Ref, repo.Branch); ref != "" {
		q.Set("sha", ref)
	}
	if !opts.Since.IsZero() {
		q.Set("since", opts.Since.UTC().Format(time.RFC3339))
	}
	if !opts.Until.IsZero() {
		q.Set("until", opts.Until.UTC().Format(time.RFC3339))
	}
	if opts.Path != "" {
		q.Set("path", opts.Path)
	}
	var raw []githubCommit
	endpoint := fmt.Sprintf("%s/repos/%s/commits?%s", base, repo.Project, q.Encode())
	if _, err := get(ctx, g.http, endpoint, g.headers(repo), &raw); err != nil {
		return nil, err
	}
	out := make([]Commit, 0, len(raw))
	for _, c := range raw {
		out = append(out, c.toCommit())
	}
	return out, nil
}

func (g *github) Commit(ctx context.Context, repo Repo, sha string) (CommitDetail, error) {
	if err := ValidateRepo(repo); err != nil {
		return CommitDetail{}, err
	}
	base, err := g.apiBase(repo)
	if err != nil {
		return CommitDetail{}, err
	}
	var raw githubCommit
	endpoint := fmt.Sprintf("%s/repos/%s/commits/%s", base, repo.Project, url.PathEscape(sha))
	if _, err := get(ctx, g.http, endpoint, g.headers(repo), &raw); err != nil {
		return CommitDetail{}, err
	}
	detail := CommitDetail{Commit: raw.toCommit()}
	detail.Files = len(raw.Files)
	for _, f := range raw.Files {
		detail.FileChanges = append(detail.FileChanges, File{
			Path: f.Filename, OldPath: f.PreviousFilename, Status: f.Status,
			Additions: f.Additions, Deletions: f.Deletions, Patch: clip(f.Patch),
		})
	}
	// GitHub returns at most 300 files per commit.
	detail.Truncated = len(raw.Files) >= 300
	return detail, nil
}

// --- GitLab -----------------------------------------------------------------

type gitlab struct{ http *http.Client }

func (g *gitlab) apiBase(repo Repo) (string, error) {
	parsed, err := url.Parse(repo.URL)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("scm: %q is not a repository URL", repo.URL)
	}
	return fmt.Sprintf("%s://%s/api/v4/projects/%s", parsed.Scheme, parsed.Host, url.PathEscape(repo.Project)), nil
}

func (g *gitlab) headers(repo Repo) map[string]string {
	if repo.Token == "" {
		return nil
	}
	return map[string]string{"PRIVATE-TOKEN": repo.Token}
}

type gitlabCommit struct {
	ID          string    `json:"id"`
	ShortID     string    `json:"short_id"`
	Title       string    `json:"title"`
	Message     string    `json:"message"`
	AuthorName  string    `json:"author_name"`
	AuthorEmail string    `json:"author_email"`
	AuthoredAt  time.Time `json:"authored_date"`
	WebURL      string    `json:"web_url"`
	ParentIDs   []string  `json:"parent_ids"`
	Stats       *struct {
		Additions int `json:"additions"`
		Deletions int `json:"deletions"`
	} `json:"stats"`
}

func (c gitlabCommit) toCommit() Commit {
	_, rest := splitMessage(c.Message)
	out := Commit{
		SHA: c.ID, Short: firstOf(c.ShortID, short(c.ID)), Title: c.Title, Message: rest,
		Author: c.AuthorName, Email: c.AuthorEmail, When: c.AuthoredAt, WebURL: webURL(c.WebURL),
		Parents: len(c.ParentIDs),
	}
	if c.Stats != nil {
		out.Additions, out.Deletions = c.Stats.Additions, c.Stats.Deletions
	}
	return out
}

type gitlabDiff struct {
	OldPath     string `json:"old_path"`
	NewPath     string `json:"new_path"`
	NewFile     bool   `json:"new_file"`
	RenamedFile bool   `json:"renamed_file"`
	DeletedFile bool   `json:"deleted_file"`
	Diff        string `json:"diff"`
}

func (g *gitlab) Commits(ctx context.Context, repo Repo, opts ListOptions) ([]Commit, error) {
	if err := ValidateRepo(repo); err != nil {
		return nil, err
	}
	base, err := g.apiBase(repo)
	if err != nil {
		return nil, err
	}
	q := url.Values{"per_page": {strconv.Itoa(limitOf(opts))}, "with_stats": {"true"}}
	if ref := firstOf(opts.Ref, repo.Branch); ref != "" {
		q.Set("ref_name", ref)
	}
	if !opts.Since.IsZero() {
		q.Set("since", opts.Since.UTC().Format(time.RFC3339))
	}
	if !opts.Until.IsZero() {
		q.Set("until", opts.Until.UTC().Format(time.RFC3339))
	}
	if opts.Path != "" {
		q.Set("path", opts.Path)
	}
	var raw []gitlabCommit
	if _, err := get(ctx, g.http, base+"/repository/commits?"+q.Encode(), g.headers(repo), &raw); err != nil {
		return nil, err
	}
	out := make([]Commit, 0, len(raw))
	for _, c := range raw {
		out = append(out, c.toCommit())
	}
	return out, nil
}

func (g *gitlab) Commit(ctx context.Context, repo Repo, sha string) (CommitDetail, error) {
	if err := ValidateRepo(repo); err != nil {
		return CommitDetail{}, err
	}
	base, err := g.apiBase(repo)
	if err != nil {
		return CommitDetail{}, err
	}
	var raw gitlabCommit
	if _, err := get(ctx, g.http, base+"/repository/commits/"+url.PathEscape(sha), g.headers(repo), &raw); err != nil {
		return CommitDetail{}, err
	}
	var diffs []gitlabDiff
	if _, err := get(ctx, g.http, base+"/repository/commits/"+url.PathEscape(sha)+"/diff?per_page=100", g.headers(repo), &diffs); err != nil {
		return CommitDetail{}, err
	}
	detail := CommitDetail{Commit: raw.toCommit(), Truncated: len(diffs) >= 100}
	detail.Files = len(diffs)
	for _, d := range diffs {
		status := "modified"
		switch {
		case d.NewFile:
			status = "added"
		case d.DeletedFile:
			status = "removed"
		case d.RenamedFile:
			status = "renamed"
		}
		added, deleted := countLines(d.Diff)
		file := File{Path: d.NewPath, Status: status, Additions: added, Deletions: deleted, Patch: clip(d.Diff)}
		if d.RenamedFile {
			file.OldPath = d.OldPath
		}
		detail.FileChanges = append(detail.FileChanges, file)
	}
	return detail, nil
}

// countLines counts a unified diff's added and removed lines, for a provider
// that does not report them per file.
func countLines(patch string) (added, deleted int) {
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			deleted++
		}
	}
	return added, deleted
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
