package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/code"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/parallel"
	"github.com/helios-io/helios/internal/scm"
)

/*
 * Commits, for the change timeline.
 *
 * A deploy event says a version went out; the commits say what was in it.
 * A connected repository is read through its provider's API when it is
 * hosted and through git when it is a local clone, and both come back in the
 * same shape so the console has one list to draw.
 */

// scmHTTP is shared by every provider call. The timeout is the whole call,
// body included: a provider that hangs costs one section of the page, not
// the request.
var scmHTTP = scm.NewHTTPClient()

var (
	refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	shaPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
)

// visibleRepository says whether the caller may read a repository: it must
// build at least one service in their scope. An unscoped caller sees all.
func visibleRepository(r *http.Request, repo code.Repository) bool {
	allowed := principal(r).AllowedServices()
	if allowed == nil {
		return true
	}
	for _, name := range allowed {
		if repo.Serves(name) {
			return true
		}
	}
	return false
}

// repoCommit is a commit with the repository it came from, for the merged
// list across repositories.
type repoCommit struct {
	scm.Commit
	RepositoryID   int64    `json:"repository_id"`
	RepositoryName string   `json:"repository"`
	Services       []string `json:"services,omitempty"`
}

func (s *Server) repositoryCommits(ctx context.Context, repo code.Repository, opts scm.ListOptions) ([]scm.Commit, error) {
	if repo.Provider.Hosted() {
		client, err := scm.For(string(repo.Provider), scmHTTP)
		if err != nil {
			return nil, err
		}
		token, _ := repo.Token()
		return client.Commits(ctx, scmRepo(repo, token), opts)
	}
	if repo.LocalPath == "" {
		return nil, code.ErrNoWorkingTree
	}
	commits, err := code.NewCLI(repo.LocalPath).Log(ctx, code.LogOptions{
		Ref: firstNonEmpty(opts.Ref, repo.DefaultBranch), Since: opts.Since, Until: opts.Until,
		Path: opts.Path, Limit: opts.Limit, WithFiles: true,
	})
	if err != nil {
		return nil, err
	}
	out := make([]scm.Commit, 0, len(commits))
	for _, c := range commits {
		commit := scm.Commit{
			SHA: c.SHA, Short: c.Short, Title: c.Subject, Message: c.Body,
			Author: c.Author, Email: c.Email, When: c.When, Files: len(c.Files),
		}
		for _, f := range c.Files {
			commit.Additions += f.Added
			commit.Deletions += f.Deleted
		}
		out = append(out, commit)
	}
	return out, nil
}

func scmRepo(repo code.Repository, token string) scm.Repo {
	return scm.Repo{
		Provider: string(repo.Provider), URL: repo.URL, Project: repo.ProjectIdentifier,
		Branch: repo.DefaultBranch, Token: token,
	}
}

func commitOptions(r *http.Request, now time.Time) (scm.ListOptions, error) {
	q := r.URL.Query()
	opts := scm.ListOptions{Ref: q.Get("ref"), Path: q.Get("path"), Limit: 100}
	// Both become git arguments for a local clone, where a leading dash would
	// be read as an option.
	if opts.Ref != "" && (!refPattern.MatchString(opts.Ref) || strings.Contains(opts.Ref, "..")) {
		return opts, badRequest("ref must be a branch, tag or commit name")
	}
	if strings.HasPrefix(opts.Path, "-") || strings.Contains(opts.Path, "..") {
		return opts, badRequest("path must be a repository-relative path")
	}
	if q.Get("from") != "" || q.Get("to") != "" || q.Get("range") != "" {
		window, err := parseTimeRange(q, now)
		if err != nil {
			return opts, err
		}
		opts.Since, opts.Until = window.From, window.To
	}
	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return opts, badRequest("limit must be a positive integer")
		}
		opts.Limit = limit
	}
	return opts, nil
}

func (s *Server) handleRepositoryCommits(w http.ResponseWriter, r *http.Request) error {
	repo, err := s.repositoryByPath(r)
	if err != nil {
		return err
	}
	if !visibleRepository(r, repo) {
		return notFound("no repository with id %d", repo.ID)
	}
	opts, err := commitOptions(r, s.now())
	if err != nil {
		return err
	}
	commits, err := s.repositoryCommits(r.Context(), repo, opts)
	if err != nil {
		return scmError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repository": repo, "commits": commits})
	return nil
}

func (s *Server) handleRepositoryCommit(w http.ResponseWriter, r *http.Request) error {
	repo, err := s.repositoryByPath(r)
	if err != nil {
		return err
	}
	if !visibleRepository(r, repo) {
		return notFound("no repository with id %d", repo.ID)
	}
	sha := strings.TrimSpace(r.PathValue("sha"))
	if !shaPattern.MatchString(sha) {
		return badRequest("sha must be a commit id")
	}

	if repo.Provider.Hosted() {
		client, err := scm.For(string(repo.Provider), scmHTTP)
		if err != nil {
			return scmError(err)
		}
		token, _ := repo.Token()
		detail, err := client.Commit(r.Context(), scmRepo(repo, token), sha)
		if err != nil {
			return scmError(err)
		}
		writeJSON(w, http.StatusOK, detail)
		return nil
	}

	if repo.LocalPath == "" {
		return scmError(code.ErrNoWorkingTree)
	}
	cli := code.NewCLI(repo.LocalPath)
	shown, err := cli.Show(r.Context(), sha)
	if err != nil {
		return notFound("commit %s: %v", sha, err)
	}
	detail := scm.CommitDetail{Commit: scm.Commit{
		SHA: shown.SHA, Short: shown.Short, Title: shown.Subject, Message: shown.Body,
		Author: shown.Author, Email: shown.Email, When: shown.When, Files: len(shown.Files),
	}}
	hunks, _ := cli.Diff(r.Context(), sha+"^", sha)
	patches := map[string]*strings.Builder{}
	for _, hunk := range hunks {
		b := patches[hunk.File]
		if b == nil {
			b = &strings.Builder{}
			patches[hunk.File] = b
		}
		b.WriteString("@@ -" + strconv.Itoa(hunk.OldStart) + "," + strconv.Itoa(hunk.OldLines) +
			" +" + strconv.Itoa(hunk.NewStart) + "," + strconv.Itoa(hunk.NewLines) + " @@\n")
		for _, line := range hunk.Lines {
			b.WriteString(line.Op + line.Text + "\n")
		}
	}
	for _, f := range shown.Files {
		detail.Additions += f.Added
		detail.Deletions += f.Deleted
		file := scm.File{Path: f.Path, OldPath: f.OldPath, Status: f.Status, Additions: f.Added, Deletions: f.Deleted}
		if b := patches[f.Path]; b != nil {
			file.Patch = b.String()
		}
		detail.FileChanges = append(detail.FileChanges, file)
	}
	writeJSON(w, http.StatusOK, detail)
	return nil
}

// handleCommits merges the commit logs of every connected repository, or of
// the repositories that build one service, newest first. A repository that
// cannot be read is reported beside the list rather than failing it.
func (s *Server) handleCommits(w http.ResponseWriter, r *http.Request) error {
	opts, err := commitOptions(r, s.now())
	if err != nil {
		return err
	}
	if opts.Since.IsZero() {
		opts.Since = s.now().Add(-24 * time.Hour)
	}
	service := r.URL.Query().Get("service")
	if service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	repositories, err := s.codeIntel.ListRepositories(r.Context())
	if err != nil {
		return err
	}
	selected := repositories[:0]
	for _, repo := range repositories {
		if (service == "" || repo.Serves(service)) && visibleRepository(r, repo) {
			selected = append(selected, repo)
		}
	}

	type result struct {
		commits []scm.Commit
		err     error
	}
	results := parallel.Map(r.Context(), selected, 4, func(ctx context.Context, repo code.Repository) result {
		commits, err := s.repositoryCommits(ctx, repo, opts)
		return result{commits, err}
	})

	merged := []repoCommit{}
	failures := map[string]string{}
	for i, repo := range selected {
		if results[i].err != nil {
			failures[repo.Name] = results[i].err.Error()
			continue
		}
		for _, commit := range results[i].commits {
			merged = append(merged, repoCommit{
				Commit: commit, RepositoryID: repo.ID, RepositoryName: repo.Name, Services: repo.Services,
			})
		}
	}
	sort.SliceStable(merged, func(a, b int) bool { return merged[a].When.After(merged[b].When) })
	if len(merged) > 300 {
		merged = merged[:300]
	}

	response := map[string]any{
		"range":        model.TimeRange{From: opts.Since, To: opts.Until},
		"commits":      merged,
		"repositories": len(selected),
	}
	if len(failures) > 0 {
		response["errors"] = failures
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

// scmError maps a provider failure to a status a person can act on: a 4xx
// for the things the repository's configuration can fix, 502 for the
// provider being down.
func scmError(err error) error {
	switch {
	case errors.Is(err, scm.ErrUnauthorized):
		return &httpError{status: http.StatusBadGateway, code: codeUnavailable, message: err.Error()}
	case errors.Is(err, scm.ErrNotFound):
		return notFound("%v", err)
	case errors.Is(err, code.ErrNoWorkingTree), errors.Is(err, scm.ErrUnsupported):
		return badRequest("%v", err)
	default:
		return &httpError{status: http.StatusBadGateway, code: codeUnavailable, message: err.Error()}
	}
}
