package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/code"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// The code intelligence endpoints.
//
// Reads are `telemetry:read`, because a symbol index and a hotspot list are
// derived from telemetry and say nothing an operator cannot already see in a
// trace. Connecting a repository and forcing a re-index are `services:write`:
// a repository is part of a service's registration, and that permission is
// what already governs the registry it attaches to.
//
// Two endpoints are deliberately not here. There is no "read this file" —
// source belongs in the provider's UI, which the links point at — and no
// endpoint that returns a repository token, which is never stored in the first
// place.

func (s *Server) codeRoutes(mux *http.ServeMux) {
	if s.codeIntel == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/repositories", auth.PermTelemetryRead, s.handleRepositories)
	s.route(mux, http.MethodPost, "/api/v1/repositories", auth.PermServicesWrite, s.handleCreateRepository)
	s.route(mux, http.MethodGet, "/api/v1/repositories/{id}", auth.PermTelemetryRead, s.handleRepository)
	s.route(mux, http.MethodDelete, "/api/v1/repositories/{id}", auth.PermServicesWrite, s.handleDeleteRepository)
	s.route(mux, http.MethodPost, "/api/v1/repositories/{id}/index", auth.PermServicesWrite, s.handleIndexRepository)
	s.route(mux, http.MethodGet, "/api/v1/repositories/{id}/symbols", auth.PermTelemetryRead, s.handleRepositorySymbols)

	s.route(mux, http.MethodGet, "/api/v1/code/routes", auth.PermTelemetryRead, s.handleCodeRoutes)
	s.route(mux, http.MethodGet, "/api/v1/code/findings", auth.PermTelemetryRead, s.handleCodeFindings)
	s.route(mux, http.MethodGet, "/api/v1/code/hotspots", auth.PermTelemetryRead, s.handleCodeHotspots)
	s.route(mux, http.MethodGet, "/api/v1/code/blame", auth.PermTelemetryRead, s.handleCodeBlame)
	s.route(mux, http.MethodGet, "/api/v1/code/commits", auth.PermTelemetryRead, s.handleCodeCommits)
	s.route(mux, http.MethodGet, "/api/v1/code/diff", auth.PermTelemetryRead, s.handleCodeDiff)
	// A locate is a POST because it carries a stack trace, which does not fit
	// in a query string, not because it changes anything.
	s.route(mux, http.MethodPost, "/api/v1/code/locate", auth.PermTelemetryRead, s.handleCodeLocate)
}

func (s *Server) handleRepositories(w http.ResponseWriter, r *http.Request) error {
	repositories, err := s.codeIntel.ListRepositories(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": repositories})
	return nil
}

func (s *Server) handleCreateRepository(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return badRequest("read body: %v", err)
	}
	var repo code.Repository
	if err := json.Unmarshal(body, &repo); err != nil {
		return badRequest("decode body: %v", err)
	}
	// The id and every indexing field are server-owned. Accepting them would
	// let a caller declare a repository "ready" at a commit nothing parsed.
	repo.ID, repo.Status, repo.IndexedCommit, repo.LastError = 0, "", "", ""
	created, err := s.codeIntel.CreateRepository(r.Context(), repo)
	if err != nil {
		return badRequest("%v", err)
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) handleRepository(w http.ResponseWriter, r *http.Request) error {
	repo, err := s.repositoryByPath(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, repo)
	return nil
}

func (s *Server) handleDeleteRepository(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryID(r)
	if err != nil {
		return err
	}
	if err := s.codeIntel.DeleteRepository(r.Context(), id); err != nil {
		return repositoryError(id, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleIndexRepository(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryID(r)
	if err != nil {
		return err
	}
	full := r.URL.Query().Get("mode") == "full"
	index, err := s.codeIntel.Index(r.Context(), id, full)
	if err != nil {
		return repositoryError(id, err)
	}
	// The symbols themselves are not returned: a full run of a large
	// repository is hundreds of thousands of rows, and nothing calling this
	// endpoint wants them in the response to a button press.
	writeJSON(w, http.StatusOK, map[string]any{
		"commit":          index.Commit,
		"mode":            index.Mode,
		"previous_commit": index.PreviousCommit,
		"files_indexed":   len(index.Files),
		"files_skipped":   index.FilesSkipped,
		"symbols":         len(index.Symbols),
		"relations":       len(index.Relations),
		"routes":          len(index.Routes),
		"findings":        len(index.Findings),
		"languages":       index.Languages,
		"duration_ms":     index.Duration.Milliseconds(),
		"errors":          index.Errors,
	})
	return nil
}

func (s *Server) handleRepositorySymbols(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryID(r)
	if err != nil {
		return err
	}
	symbols, err := s.codeIntel.Symbols(r.Context(), id, r.URL.Query().Get("file"))
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbols": symbols})
	return nil
}

func (s *Server) handleCodeRoutes(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	routes, err := s.codeIntel.Routes(r.Context(), id)
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": routes})
	return nil
}

func (s *Server) handleCodeFindings(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	findings, err := s.codeIntel.Findings(r.Context(), code.FindingFilter{
		RepositoryID: id,
		RuleID:       r.URL.Query().Get("rule"),
		File:         r.URL.Query().Get("file"),
		Limit:        limit,
	})
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": findings})
	return nil
}

func (s *Server) handleCodeHotspots(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	hotspots, err := s.codeIntel.Hotspots(r.Context(), id, limit)
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"hotspots": hotspots})
	return nil
}

func (s *Server) handleCodeBlame(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	file := query.Get("file")
	if file == "" {
		return badRequest("file is required")
	}
	start, err := parseInt(query, "from")
	if err != nil {
		return err
	}
	end, err := parseInt(query, "to")
	if err != nil {
		return err
	}
	if end == 0 {
		end = start
	}
	blame, err := s.codeIntel.Blame(r.Context(), id, file, start, end)
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": file, "blame": blame})
	return nil
}

func (s *Server) handleCodeCommits(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	commits, err := s.codeIntel.Commits(r.Context(), id, r.URL.Query().Get("file"), limit)
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"commits": commits})
	return nil
}

func (s *Server) handleCodeDiff(w http.ResponseWriter, r *http.Request) error {
	id, err := repositoryQuery(r)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	from, to := query.Get("from"), query.Get("to")
	if from == "" || to == "" {
		return badRequest("from and to are required")
	}
	hunks, err := s.codeIntel.Diff(r.Context(), id, from, to, query.Get("file"))
	if err != nil {
		return repositoryError(id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "hunks": hunks})
	return nil
}

func (s *Server) handleCodeLocate(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if err != nil {
		return badRequest("read body: %v", err)
	}
	var request code.LocateRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return badRequest("decode body: %v", err)
	}
	if request.Service == "" && request.RepositoryID == 0 {
		return badRequest("service or repository_id is required")
	}
	if request.Service != "" {
		if err := requireServiceInScope(r, request.Service); err != nil {
			return err
		}
	}
	result, err := s.codeIntel.Locate(r.Context(), request)
	if errors.Is(err, code.ErrNotConfigured) {
		return notFound("%v", err)
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

func repositoryID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("repository id must be a positive integer")
	}
	return id, nil
}

func repositoryQuery(r *http.Request) (int64, error) {
	raw := r.URL.Query().Get("repository_id")
	if raw == "" {
		return 0, badRequest("repository_id is required")
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("repository_id must be a positive integer")
	}
	return id, nil
}

func (s *Server) repositoryByPath(r *http.Request) (code.Repository, error) {
	id, err := repositoryID(r)
	if err != nil {
		return code.Repository{}, err
	}
	repo, err := s.codeIntel.Repository(r.Context(), id)
	if err != nil {
		return code.Repository{}, repositoryError(id, err)
	}
	return repo, nil
}

// repositoryError turns a missing repository into a 404 and leaves everything
// else to the generic handler, which logs it and returns a 500.
func repositoryError(id int64, err error) error {
	if errors.Is(err, postgres.ErrRepositoryNotFound) {
		return notFound("no repository with id %d", id)
	}
	return err
}

// CodeIntelligence is the code intelligence surface the API uses. It is
// satisfied by *code.Service.
type CodeIntelligence interface {
	ListRepositories(ctx context.Context) ([]code.Repository, error)
	Repository(ctx context.Context, id int64) (code.Repository, error)
	CreateRepository(ctx context.Context, repo code.Repository) (code.Repository, error)
	DeleteRepository(ctx context.Context, id int64) error
	Index(ctx context.Context, id int64, full bool) (code.Index, error)
	Symbols(ctx context.Context, id int64, file string) ([]code.Symbol, error)
	Routes(ctx context.Context, id int64) ([]code.Route, error)
	Findings(ctx context.Context, filter code.FindingFilter) ([]code.Finding, error)
	Hotspots(ctx context.Context, id int64, limit int) ([]code.Hotspot, error)
	Locate(ctx context.Context, request code.LocateRequest) (code.LocateResult, error)
	Blame(ctx context.Context, id int64, file string, start, end int) ([]code.BlameLine, error)
	Commits(ctx context.Context, id int64, file string, limit int) ([]code.Commit, error)
	Diff(ctx context.Context, id int64, from, to, file string) ([]code.Hunk, error)
}
