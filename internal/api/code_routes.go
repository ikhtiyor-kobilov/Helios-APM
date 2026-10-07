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
	"github.com/helios-io/helios/internal/scm"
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

	// The commit log, read from the provider's API for a hosted repository
	// and from the working tree for a local one.
	s.route(mux, http.MethodGet, "/api/v1/repositories/{id}/commits", auth.PermTelemetryRead, s.handleRepositoryCommits)
	s.route(mux, http.MethodGet, "/api/v1/repositories/{id}/commits/{sha}", auth.PermTelemetryRead, s.handleRepositoryCommit)
	s.route(mux, http.MethodGet, "/api/v1/commits", auth.PermTelemetryRead, s.handleCommits)

	// A locate is a POST because it carries a stack trace, which does not fit
	// in a query string, not because it changes anything.
	s.route(mux, http.MethodPost, "/api/v1/code/locate", auth.PermTelemetryRead, s.handleCodeLocate)

	// The incident's code panel needs both halves: without an investigation
	// there is no window and no service to measure, so the route only exists
	// when phase 19 is wired in too.
	if s.investigations != nil {
		s.route(mux, http.MethodGet, "/api/v1/incidents/{id}/code", auth.PermIncidentsRead, s.handleIncidentCode)
	}
}

// handleIncidentCode is the join the phase exists for: the investigation says
// which service and which window, and this says which line.
//
// The window is the investigation's rather than a fresh one. Measuring "now"
// would rank the locations a recovered service is executing at the moment
// somebody opened the page, which is exactly the wrong set.
func (s *Server) handleIncidentCode(w http.ResponseWriter, r *http.Request) error {
	one, stored, err := s.visibleInvestigation(r)
	if err != nil {
		return err
	}

	service := stored.Explanation.Subject
	if stored.RootCause != nil && stored.RootCause.Service != "" {
		service = stored.RootCause.Service
	}
	if service == "" {
		service = one.Service
	}
	if service == "" {
		return notFound("incident %d names no service to map to code", one.ID)
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	request := code.AnalyzeRequest{
		Service: service, Environment: stored.Environment,
		From: stored.Range.From, To: stored.Range.To,
		AllowedServices: principal(r).AllowedServices(),
	}
	analysis, err := s.codeIntel.Analyze(r.Context(), request)
	if err != nil {
		return measurementError(err)
	}
	writeJSON(w, http.StatusOK, analysisResponse{
		Analysis: analysis,
		// Three, not all of them: a proof is two aggregates, and nobody acts
		// on the fourth-ranked location before the first three.
		Proofs: s.codeIntel.ProvenHotspots(r.Context(), request, analysis.Hotspots, 3),
	})
	return nil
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
	// The token is the one field Repository refuses to decode, so it can
	// never be echoed back by accident; it is read here, on the way in only.
	var secret struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(body, &secret)
	repo.AccessToken = secret.AccessToken
	// The id and every indexing field are server-owned. Accepting them would
	// let a caller declare a repository "ready" at a commit nothing parsed.
	repo.ID, repo.Status, repo.IndexedCommit, repo.LastError = 0, "", "", ""

	// A hosted repository is checked before it is stored: a typo in the URL
	// or a token without read access is said now, on the form, rather than
	// later as an empty timeline nobody can explain.
	repo = repo.Normalize()
	if err := repo.Validate(); err != nil {
		return badRequest("%v", err)
	}
	// Only a repository linked by URL alone: one with a clone is read through
	// git, and the provider is only where its links point.
	if repo.Provider.Hosted() && repo.LocalPath == "" && r.URL.Query().Get("verify") != "false" {
		if _, err := s.repositoryCommits(r.Context(), repo, scm.ListOptions{Limit: 1}); err != nil {
			return badRequest("the repository could not be read: %v", err)
		}
	}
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

	// Queued rather than run here, when the caller asks for it and the
	// deployment has a queue. A full run of a monorepo is minutes of parsing,
	// and minutes is longer than every proxy between this handler and the
	// browser is willing to hold a connection open. The repository's own
	// indexing_status is what the console then polls.
	if r.URL.Query().Get("async") == "true" {
		err := s.codeIntel.SubmitIndex(r.Context(), id, full)
		switch {
		case errors.Is(err, code.ErrNoQueue):
			// Falls through to the synchronous path: an instance without a
			// queue still indexes, and refusing would be a worse answer than
			// the one this endpoint has always given.
		case errors.Is(err, code.ErrAlreadyQueued):
			writeJSON(w, http.StatusAccepted, map[string]any{"status": "already_queued", "repository_id": id})
			return nil
		case errors.Is(err, code.ErrQueueFull):
			return &httpError{
				status:  http.StatusServiceUnavailable,
				code:    codeUnavailable,
				message: "the indexing queue is full; try again once a run finishes",
			}
		case err != nil:
			return repositoryError(id, err)
		default:
			writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "repository_id": id})
			return nil
		}
	}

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

// analysisResponse embeds the analysis so the proofs are an addition to the
// document rather than a wrapper the console has to unwrap when they are absent.
type analysisResponse struct {
	code.Analysis
	Proofs []code.Proof `json:"proofs,omitempty"`
}

// measurementError separates the three ways a measured request can fail to
// produce an answer, because they need three different fixes: connect a
// repository, attach a telemetry store, or look at the logs.
func measurementError(err error) error {
	switch {
	case errors.Is(err, code.ErrNotConfigured):
		return notFound("%v", err)
	case errors.Is(err, code.ErrNoRuntime):
		return &httpError{
			status:  http.StatusServiceUnavailable,
			code:    codeUnavailable,
			message: "this instance has no telemetry store, so code cannot be measured",
		}
	default:
		return err
	}
}

func repositoryID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("repository id must be a positive integer")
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
	// SubmitIndex hands a run to the indexing queue instead of running it on
	// this request's goroutine. It returns code.ErrNoQueue when the
	// deployment has none, and the handler falls back to the synchronous run.
	SubmitIndex(ctx context.Context, id int64, full bool) error
	Symbols(ctx context.Context, id int64, file string) ([]code.Symbol, error)
	Locate(ctx context.Context, request code.LocateRequest) (code.LocateResult, error)
	Analyze(ctx context.Context, request code.AnalyzeRequest) (code.Analysis, error)
	ProvenHotspots(ctx context.Context, request code.AnalyzeRequest, hotspots []code.Hotspot, top int) []code.Proof
}
