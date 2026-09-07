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
	s.route(mux, http.MethodGet, "/api/v1/code/analysis", auth.PermTelemetryRead, s.handleCodeAnalysis)
	// A locate is a POST because it carries a stack trace, which does not fit
	// in a query string, not because it changes anything. A proof is a POST
	// for the same shape of reason: a file path, a line and a timeout the
	// caller knows are a body, not a query string.
	s.route(mux, http.MethodPost, "/api/v1/code/locate", auth.PermTelemetryRead, s.handleCodeLocate)
	s.route(mux, http.MethodPost, "/api/v1/code/prove", auth.PermTelemetryRead, s.handleCodeProve)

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

// handleCodeAnalysis measures a window of one service's code and fuses it with
// the index.
//
// It is a GET because it is a read: the window is stored on the way through so
// the hotspot list and the incident view agree, but nothing a caller can see
// changes, and a console that re-renders on a time-range change must be able
// to make this request as often as it likes.
func (s *Server) handleCodeAnalysis(w http.ResponseWriter, r *http.Request) error {
	query := r.URL.Query()
	service := query.Get("service")
	if service == "" {
		return badRequest("service is required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	window, err := parseTimeRange(query, s.now())
	if err != nil {
		return err
	}
	limit, err := parseLimit(query)
	if err != nil {
		return err
	}

	request := code.AnalyzeRequest{
		Service: service, Environment: query.Get("env"),
		From: window.From, To: window.To,
		SinceCommit: query.Get("since_commit"), Limit: limit,
		AllowedServices: principal(r).AllowedServices(),
	}
	if raw := query.Get("repository_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return badRequest("repository_id must be a positive integer")
		}
		request.RepositoryID = id
	}

	analysis, err := s.codeIntel.Analyze(r.Context(), request)
	if err != nil {
		return measurementError(err)
	}

	// The proofs are opt-in: each one is two more aggregates over the window,
	// and the hotspot list itself is useful without them.
	if prove := provenCount(query.Get("prove")); prove > 0 {
		if proofs := s.codeIntel.ProvenHotspots(r.Context(), request, analysis.Hotspots, prove); len(proofs) > 0 {
			writeJSON(w, http.StatusOK, analysisResponse{Analysis: analysis, Proofs: proofs})
			return nil
		}
	}
	writeJSON(w, http.StatusOK, analysis)
	return nil
}

// analysisResponse embeds the analysis so the proofs are an addition to the
// document rather than a wrapper the console has to unwrap when they are absent.
type analysisResponse struct {
	code.Analysis
	Proofs []code.Proof `json:"proofs,omitempty"`
}

// maxProofsPerAnalysis bounds the opt-in proofs. Ten is already more locations
// than an operator reads before acting, and every one of them is two queries.
const maxProofsPerAnalysis = 10

func provenCount(raw string) int {
	switch raw {
	case "":
		return 0
	case "true":
		return 3
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	if n > maxProofsPerAnalysis {
		return maxProofsPerAnalysis
	}
	return n
}

func (s *Server) handleCodeProve(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return badRequest("read body: %v", err)
	}
	var request code.ProveRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return badRequest("decode body: %v", err)
	}
	if request.File == "" {
		return badRequest("file is required")
	}
	if request.Service == "" && request.RepositoryID == 0 {
		return badRequest("service or repository_id is required")
	}
	if request.Service != "" {
		if err := requireServiceInScope(r, request.Service); err != nil {
			return err
		}
	}
	// A proof with no window would measure the whole retention period, which
	// is not what "prove this incident" means. The default matches every other
	// read on this API.
	if request.To.IsZero() {
		request.To = s.now()
	}
	if request.From.IsZero() {
		request.From = request.To.Add(-defaultWindow)
	}
	request.AllowedServices = principal(r).AllowedServices()

	proof, err := s.codeIntel.ProveLocation(r.Context(), request)
	if err != nil {
		return measurementError(err)
	}
	writeJSON(w, http.StatusOK, proof)
	return nil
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
	// SubmitIndex hands a run to the indexing queue instead of running it on
	// this request's goroutine. It returns code.ErrNoQueue when the
	// deployment has none, and the handler falls back to the synchronous run.
	SubmitIndex(ctx context.Context, id int64, full bool) error
	Symbols(ctx context.Context, id int64, file string) ([]code.Symbol, error)
	Routes(ctx context.Context, id int64) ([]code.Route, error)
	Findings(ctx context.Context, filter code.FindingFilter) ([]code.Finding, error)
	Hotspots(ctx context.Context, id int64, limit int) ([]code.Hotspot, error)
	Locate(ctx context.Context, request code.LocateRequest) (code.LocateResult, error)
	Blame(ctx context.Context, id int64, file string, start, end int) ([]code.BlameLine, error)
	Commits(ctx context.Context, id int64, file string, limit int) ([]code.Commit, error)
	Diff(ctx context.Context, id int64, from, to, file string) ([]code.Hunk, error)
	Analyze(ctx context.Context, request code.AnalyzeRequest) (code.Analysis, error)
	ProveLocation(ctx context.Context, request code.ProveRequest) (code.Proof, error)
	ProvenHotspots(ctx context.Context, request code.AnalyzeRequest, hotspots []code.Hotspot, top int) []code.Proof
}
