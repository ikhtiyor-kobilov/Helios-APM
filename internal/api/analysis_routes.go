package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

/*
 * The latency heatmap and attribute diffing.
 *
 * Both read through PermTelemetryRead and are scoped like everything else: a
 * caller who may not see a service does not see its distribution or the
 * attributes that explain it.
 */

func (s *Server) analysisRoutes(mux *http.ServeMux) {
	if s.analysis != nil {
		s.route(mux, http.MethodGet, "/api/v1/analysis/heatmap", auth.PermTelemetryRead, s.handleHeatmap)
		s.route(mux, http.MethodPost, "/api/v1/analysis/attributes", auth.PermTelemetryRead, s.handleAttributeDiff)
	}
}

// --- heatmap ----------------------------------------------------------------

func (s *Server) handleHeatmap(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	// The step is optional here in a way it is not for a line chart: the
	// heatmap picks a column width from the range when none is given, because
	// its resolution is a drawing decision and not a query the caller made.
	var step time.Duration
	if q.Get("step") != "" {
		if step, err = parseStep(q); err != nil {
			return err
		}
	}

	exemplars, err := parseInt(q, "exemplars")
	if err != nil {
		return err
	}

	onlyErrors := false
	if raw := q.Get("status"); raw != "" {
		status, err := parseStatus(q)
		if err != nil {
			return err
		}
		onlyErrors = status == model.StatusFilterError
	}

	heatmap, err := s.analysis.Heatmap(r.Context(), model.HeatmapFilter{
		Range:           window,
		Service:         q.Get("service"),
		Operation:       q.Get("operation"),
		Environment:     q.Get("env"),
		OnlyErrors:      onlyErrors,
		Step:            step,
		Exemplars:       exemplars,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if heatmap.Cells == nil {
		heatmap.Cells = []model.HeatmapCell{}
	}

	writeJSON(w, http.StatusOK, heatmap)
	return nil
}

// --- attribute diffing ------------------------------------------------------

// diffBody is the posted comparison. It is a POST because the request carries
// two populations, each with its own window and duration band; the same thing
// as a query string would be unreadable in a browser's address bar and in a
// log line.
type diffBody struct {
	// The top-level fields are defaults for both sides, so the common case —
	// one service, one window, split by a duration threshold — is three
	// numbers rather than two full population objects.
	Service     string     `json:"service"`
	Operation   string     `json:"operation"`
	Environment string     `json:"env"`
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`

	Selection populationBody `json:"selection"`
	Baseline  populationBody `json:"baseline"`

	TopValues int `json:"top_values"`
	Limit     int `json:"limit"`
}

type populationBody struct {
	Service     string     `json:"service"`
	Operation   string     `json:"operation"`
	Environment string     `json:"env"`
	From        *time.Time `json:"from"`
	To          *time.Time `json:"to"`

	MinDurationNS int64 `json:"min_duration_ns"`
	MaxDurationNS int64 `json:"max_duration_ns"`
	OnlyErrors    bool  `json:"only_errors"`
}

func (s *Server) handleAttributeDiff(w http.ResponseWriter, r *http.Request) error {
	var body diffBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return badRequest("a selection and a baseline are required in the request body")
		}
		return badRequest("body: %s", err)
	}

	defaultRange, err := defaultDiffRange(body, s.now())
	if err != nil {
		return err
	}

	selection, err := body.Selection.population(body, defaultRange)
	if err != nil {
		return err
	}
	baseline, err := body.Baseline.population(body, defaultRange)
	if err != nil {
		return err
	}

	// Two identical populations produce a table of zeros, which reads as "the
	// slow requests are not different" rather than as "you did not describe a
	// selection".
	if selection == baseline {
		return badRequest("the selection and the baseline are the same population: split them by duration, status or window")
	}

	for _, name := range []string{selection.Service, baseline.Service} {
		if name == "" {
			continue
		}
		if err := requireServiceInScope(r, name); err != nil {
			return err
		}
	}

	result, err := s.analysis.AttributeDiff(r.Context(), model.AttributeDiffFilter{
		Selection:       selection,
		Baseline:        baseline,
		TopValues:       body.TopValues,
		Limit:           body.Limit,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if result.Attributes == nil {
		result.Attributes = []model.AttributeDiff{}
	}

	writeJSON(w, http.StatusOK, result)
	return nil
}

func defaultDiffRange(body diffBody, now time.Time) (model.TimeRange, error) {
	window := model.TimeRange{From: now.Add(-defaultWindow), To: now}
	if body.From != nil {
		window.From = *body.From
	}
	if body.To != nil {
		window.To = *body.To
	}
	if !window.To.After(window.From) {
		return model.TimeRange{}, badRequest("to must be after from")
	}
	return window, nil
}

// population resolves one side against the shared defaults.
func (p populationBody) population(body diffBody, defaultRange model.TimeRange) (model.SpanPopulation, error) {
	window := defaultRange
	if p.From != nil {
		window.From = *p.From
	}
	if p.To != nil {
		window.To = *p.To
	}
	if !window.To.After(window.From) {
		return model.SpanPopulation{}, badRequest("to must be after from")
	}

	if p.MinDurationNS < 0 || p.MaxDurationNS < 0 {
		return model.SpanPopulation{}, badRequest("durations must not be negative")
	}
	if p.MaxDurationNS > 0 && p.MinDurationNS >= p.MaxDurationNS {
		return model.SpanPopulation{}, badRequest("min_duration_ns must be below max_duration_ns")
	}

	out := model.SpanPopulation{
		Range:         window,
		Service:       body.Service,
		Operation:     body.Operation,
		Environment:   body.Environment,
		MinDurationNS: p.MinDurationNS,
		MaxDurationNS: p.MaxDurationNS,
		OnlyErrors:    p.OnlyErrors,
	}
	if p.Service != "" {
		out.Service = p.Service
	}
	if p.Operation != "" {
		out.Operation = p.Operation
	}
	if p.Environment != "" {
		out.Environment = p.Environment
	}
	return out, nil
}
