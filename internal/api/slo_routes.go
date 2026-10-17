package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// SLOs over HTTP: the promises, what each has spent, and the shape of the
// spending over time.
//
// The list carries every objective's budget rather than only its definition. A
// list of names nobody can rank is a list nobody opens twice, and the ranking —
// worst budget first — is the only thing an operator wants from it.
//
// Scoping is the same rule as everywhere else: an objective about a service the
// caller may not see is not listed, and asking for one by id is a 404 rather
// than a 403, so the API does not confirm that it exists.

func (s *Server) sloRoutes(mux *http.ServeMux) {
	if s.slos == nil || s.sli == nil {
		return
	}

	s.route(mux, http.MethodGet, "/api/v1/slos", auth.PermSLORead, s.handleListSLOs)
	s.route(mux, http.MethodPost, "/api/v1/slos", auth.PermSLOWrite, s.handleCreateSLO)
	s.route(mux, http.MethodGet, "/api/v1/slos/{id}", auth.PermSLORead, s.handleGetSLO)
	s.route(mux, http.MethodPut, "/api/v1/slos/{id}", auth.PermSLOWrite, s.handleUpdateSLO)
	s.route(mux, http.MethodDelete, "/api/v1/slos/{id}", auth.PermSLOWrite, s.handleDeleteSLO)
	s.route(mux, http.MethodGet, "/api/v1/slos/{id}/burndown", auth.PermSLORead, s.handleSLOBurndown)
	// slo:read rather than a permission of its own: the pipeline key that posts
	// change events is an editor's, and asking before shipping is reading.
	s.route(mux, http.MethodGet, "/api/v1/deploy-gate", auth.PermSLORead, s.handleDeployGate)
}

// --- payloads ----------------------------------------------------------------

type sloResponse struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Operation   string `json:"operation,omitempty"`
	// Subject is "service" or "transaction": whether the promise is about what
	// one service serves, or about one thing the system is asked to do,
	// measured end to end. On a transaction objective Operation is the
	// transaction's name and Service is where it enters.
	Subject            string  `json:"subject"`
	Kind               string  `json:"kind"`
	LatencyThresholdMs int     `json:"latency_threshold_ms,omitempty"`
	Objective          float64 `json:"objective"`
	WindowDays         int     `json:"window_days"`
	Enabled            bool    `json:"enabled"`
	// Origin is "automatic" when HELIOS provisioned this objective on
	// discovering the service, and "manual" when a person wrote it. The console
	// says which; nothing else behaves differently.
	Origin string `json:"origin"`

	// The budget, so a list can be ranked without a request per row.
	Budget *budgetResponse `json:"budget,omitempty"`
}

type budgetResponse struct {
	Total uint64 `json:"total"`
	Good  uint64 `json:"good"`
	Bad   uint64 `json:"bad"`
	// SLI and Objective are both fractions; the console renders the percentage.
	SLI               float64 `json:"sli"`
	Allowed           float64 `json:"allowed"`
	Remaining         float64 `json:"remaining"`
	RemainingFraction float64 `json:"remaining_fraction"`
	// WindowBurnRate is the average over the objective's own window, which is
	// exactly 1 minus RemainingFraction; CurrentBurnRate is the last hour, and
	// it is the one the projection uses.
	WindowBurnRate  float64 `json:"window_burn_rate"`
	CurrentBurnRate float64 `json:"current_burn_rate"`
	// ExhaustedIn is empty when the current rate is one the window absorbs.
	ExhaustedIn string     `json:"exhausted_in,omitempty"`
	ExhaustedAt *time.Time `json:"exhausted_at,omitempty"`
	// Summary is the sentence a row shows when nobody reads the numbers. The
	// window pairs are deliberately not evaluated here: they are seven more
	// queries per objective, and the evaluator already computes them on its
	// own tick for the rules that care.
	Summary string `json:"summary"`
}

type sloRequest struct {
	Name               string  `json:"name"`
	Service            string  `json:"service"`
	Environment        string  `json:"environment"`
	Operation          string  `json:"operation"`
	Subject            string  `json:"subject"`
	Kind               string  `json:"kind"`
	LatencyThresholdMs int     `json:"latency_threshold_ms"`
	Objective          float64 `json:"objective"`
	WindowDays         int     `json:"window_days"`
	Enabled            *bool   `json:"enabled"`
}

func (req sloRequest) objective(id int64) slo.Objective {
	objective := slo.Objective{
		ID: id, Name: req.Name, Service: req.Service, Environment: req.Environment,
		Operation: req.Operation, Subject: slo.Subject(req.Subject).OrDefault(),
		Kind:               slo.Kind(req.Kind),
		LatencyThresholdMs: req.LatencyThresholdMs, Target: req.Objective,
		WindowDays: req.WindowDays, Enabled: true,
	}
	if objective.Environment == "" {
		objective.Environment = "production"
	}
	if objective.WindowDays == 0 {
		objective.WindowDays = 30
	}
	if req.Enabled != nil {
		objective.Enabled = *req.Enabled
	}
	return objective
}

func toSLOResponse(objective slo.Objective) sloResponse {
	return sloResponse{
		ID: objective.ID, Name: objective.Name, Service: objective.Service,
		Environment: objective.Environment, Operation: objective.Operation,
		Subject: string(objective.Subject.OrDefault()),
		Kind:    string(objective.Kind), LatencyThresholdMs: objective.LatencyThresholdMs,
		Objective: objective.Target, WindowDays: objective.WindowDays, Enabled: objective.Enabled,
		Origin: string(objective.Origin),
	}
}

// --- handlers ----------------------------------------------------------------

func (s *Server) handleListSLOs(w http.ResponseWriter, r *http.Request) error {
	objectives, err := s.slos.SLOs(r.Context())
	if err != nil {
		return err
	}

	allowed, err := s.viewServices(r)
	if err != nil {
		return err
	}
	visible := make([]slo.Objective, 0, len(objectives))
	for _, objective := range objectives {
		if serviceVisible(allowed, objective.Service) {
			visible = append(visible, objective)
		}
	}
	// Every row's budget and last-hour burn in one read for the lot (per
	// subject kind): ranking is the only reason to open the list during an
	// incident, and a read per row was a thousand reads on an estate.
	now := s.now()
	counts := slo.ReadWindowsMany(r.Context(), s.sli, visible, now, []time.Duration{time.Hour})
	out := make([]sloResponse, len(visible))
	for i, objective := range visible {
		out[i] = toSLOResponse(objective)
		read, ok := counts[objective.ID]
		if !ok {
			s.logger.Warn("budget could not be computed", "slo", objective.ID)
			continue
		}
		budget := budgetFrom(objective, read[objective.Window()], read[time.Hour], now)
		out[i].Budget = &budget
	}
	writeJSON(w, http.StatusOK, map[string]any{"slos": out})
	return nil
}

func (s *Server) handleGetSLO(w http.ResponseWriter, r *http.Request) error {
	objective, err := s.sloInScope(r)
	if err != nil {
		return err
	}

	response := toSLOResponse(objective)
	budget, err := s.budgetOf(r.Context(), objective)
	if err != nil {
		return err
	}
	response.Budget = &budget
	writeJSON(w, http.StatusOK, response)
	return nil
}

func (s *Server) handleCreateSLO(w http.ResponseWriter, r *http.Request) error {
	var req sloRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	objective := req.objective(0)
	if err := objective.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	if err := requireServiceInScope(r, objective.Service); err != nil {
		return err
	}

	saved, err := s.slos.SaveSLO(r.Context(), objective)
	if err != nil {
		return sloError(err)
	}
	writeJSON(w, http.StatusCreated, toSLOResponse(saved))
	return nil
}

func (s *Server) handleUpdateSLO(w http.ResponseWriter, r *http.Request) error {
	existing, err := s.sloInScope(r)
	if err != nil {
		return err
	}

	var req sloRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	objective := req.objective(existing.ID)
	if err := objective.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	// Both ends: a caller may not move an objective they can see onto a
	// service they cannot.
	if err := requireServiceInScope(r, objective.Service); err != nil {
		return err
	}

	saved, err := s.slos.SaveSLO(r.Context(), objective)
	if err != nil {
		return sloError(err)
	}
	writeJSON(w, http.StatusOK, toSLOResponse(saved))
	return nil
}

func (s *Server) handleDeleteSLO(w http.ResponseWriter, r *http.Request) error {
	objective, err := s.sloInScope(r)
	if err != nil {
		return err
	}
	if err := s.slos.DeleteSLO(r.Context(), objective.ID); err != nil {
		return sloError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// burndownPoint is one bucket of the burndown: what was spent in it, and what
// was left of the allowance after it.
type burndownPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Total     uint64    `json:"total"`
	Good      uint64    `json:"good"`
	Bad       uint64    `json:"bad"`
	// RemainingFraction is the running answer: 1 at the start of the window,
	// 0 when the allowance is gone, negative when it was overspent. It is the
	// shape that says whether an incident was survived or is still being paid
	// for, which a per-bucket error rate does not.
	RemainingFraction float64 `json:"remaining_fraction"`
}

func (s *Server) handleSLOBurndown(w http.ResponseWriter, r *http.Request) error {
	objective, err := s.sloInScope(r)
	if err != nil {
		return err
	}

	now := s.now()
	from := now.Add(-objective.Window())
	// One bucket an hour for a 30-day window is 720 points, which draws
	// smoothly and stays inside the series cap. A day-long window would be 24,
	// so the step follows the window rather than being fixed.
	step := objective.Window() / 720
	if step < time.Minute {
		step = time.Minute
	}

	points, err := s.sli.SLIBuckets(r.Context(), objective, from, now, step)
	if err != nil {
		return err
	}

	// The allowance is over the whole window, so the running total is against
	// the window's total traffic — which is only known once every bucket has
	// been read. Two passes over 720 points is nothing, and the alternative is
	// a burndown whose scale changes as it is drawn.
	var total uint64
	for _, point := range points {
		total += point.Total
	}
	allowed := float64(total) * (1 - objective.Target)

	out := make([]burndownPoint, 0, len(points))
	var spent float64
	for _, point := range points {
		spent += float64(point.Bad())
		bucket := burndownPoint{
			Timestamp: point.Timestamp, Total: point.Total, Good: point.Good, Bad: point.Bad(),
			RemainingFraction: 1,
		}
		if allowed > 0 {
			bucket.RemainingFraction = (allowed - spent) / allowed
		}
		out = append(out, bucket)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"slo":          toSLOResponse(objective),
		"range":        model.TimeRange{From: from, To: now},
		"step_seconds": int(step.Seconds()),
		"allowed":      allowed,
		"points":       out,
	})
	return nil
}

// --- helpers -----------------------------------------------------------------

// sloInScope reads the objective named in the path, or answers 404 — both for
// one that does not exist and for one about a service the caller may not see.
// handleDeployGate answers a pipeline's "may I ship this service now?" from
// the error budgets of its objectives in one environment. The answer is
// always 200 with a decision in the body: a 4xx would read to a CI job as
// HELIOS being broken, and the job, not the server, decides what a block
// costs (fail, or carry on with an override).
func (s *Server) handleDeployGate(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service := strings.TrimSpace(q.Get("service"))
	if service == "" {
		return badRequest("service is required")
	}
	kind := q.Get("kind")
	if kind == "" {
		kind = model.ChangeDeploy
	}
	if !model.ValidChangeKind(kind) {
		return badRequest("kind: %q is not one of %s", kind, strings.Join(model.ChangeKinds(), ", "))
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	env := q.Get("env")

	objectives, err := s.slos.SLOs(r.Context())
	if err != nil {
		return err
	}
	covering := make([]slo.Objective, 0, 4)
	for _, objective := range objectives {
		// A disabled objective is a promise somebody withdrew; it does not get
		// to stop a deploy.
		if objective.Enabled && objective.Service == service && (env == "" || objective.Environment == env) {
			covering = append(covering, objective)
		}
	}

	now := s.now()
	counts := slo.ReadWindowsMany(r.Context(), s.sli, covering, now, slo.Durations())
	readings := make([]slo.GateReading, 0, len(covering))
	for _, objective := range covering {
		read, ok := counts[objective.ID]
		if !ok {
			// Failing closed on a read error would let a flaky ClickHouse stop
			// every deploy; failing open silently would hide it. Say so.
			s.logger.Warn("deploy gate could not read a budget", "slo", objective.ID)
			continue
		}
		readings = append(readings, slo.GateReading{Objective: objective, Counts: read})
	}
	result := slo.Gate(readings, kind == model.ChangeRollback)
	if unread := len(covering) - len(readings); unread > 0 {
		result.Reasons = append(result.Reasons, fmt.Sprintf("%d objective(s) could not be read and were not judged", unread))
	}

	writeJSON(w, http.StatusOK, struct {
		Service     string    `json:"service"`
		Environment string    `json:"environment,omitempty"`
		Kind        string    `json:"kind"`
		At          time.Time `json:"at"`
		slo.GateResult
	}{service, env, kind, now, result})
	return nil
}

func (s *Server) sloInScope(r *http.Request) (slo.Objective, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return slo.Objective{}, badRequest("id must be a number")
	}
	objective, err := s.slos.SLO(r.Context(), id)
	if err != nil {
		return slo.Objective{}, sloError(err)
	}
	if err := requireServiceInScope(r, objective.Service); err != nil {
		return slo.Objective{}, err
	}
	return objective, nil
}

// budgetOf reads the two windows a budget needs: the objective's own, and the
// last hour. They are different windows on purpose — see slo.Exhaustion.
func (s *Server) budgetOf(ctx context.Context, objective slo.Objective) (budgetResponse, error) {
	now := s.now()
	// The budget to date and the last hour's burn, in one read.
	read, err := slo.ReadWindows(ctx, s.sli, objective, now, []time.Duration{objective.Window(), time.Hour})
	if err != nil {
		return budgetResponse{}, err
	}
	window, recent := read[objective.Window()], read[time.Hour]

	return budgetFrom(objective, window, recent, now), nil
}

// budgetFrom is a row's budget from its window to date and its last hour.
func budgetFrom(objective slo.Objective, window, recent slo.Counts, now time.Time) budgetResponse {
	budget := slo.Compute(objective, window)
	current := slo.BurnRate(objective, recent)
	response := budgetResponse{
		Total: budget.Total, Good: budget.Good, Bad: budget.Bad(),
		SLI: budget.SLI, Allowed: budget.Allowed, Remaining: budget.Remaining,
		RemainingFraction: budget.RemainingFraction,
		WindowBurnRate:    budget.BurnRate, CurrentBurnRate: current,
		Summary: slo.FormatBudget(budget, current),
	}
	if left, at, ok := slo.Exhaustion(objective, budget, current, now); ok {
		response.ExhaustedIn = left.Round(time.Minute).String()
		exhaustedAt := at
		response.ExhaustedAt = &exhaustedAt
	}
	return response
}

func sloError(err error) error {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such SLO")
	case errors.Is(err, model.ErrInvalid), strings.HasPrefix(errString(err), "slo: "):
		// The store validates too, and a promise it refuses is the caller's
		// mistake rather than the server's.
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict",
			message: "an SLO with that name already exists for this service"}
	default:
		return err
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
