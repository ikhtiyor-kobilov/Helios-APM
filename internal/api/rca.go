package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/sirius-io/sirius/internal/intelligence/rca"
	"github.com/sirius-io/sirius/internal/model"
)

// maxRequestBody bounds what a POST may send. The RCA request is a handful of
// fields; anything larger is a mistake or an attempt.
const maxRequestBody = 64 << 10

// rcaBody is the JSON form of an RCA request.
//
// It is flat rather than nested so the endpoint can also be driven from a
// query string during an incident, when the fastest thing anyone can type is a
// curl with no body.
type rcaBody struct {
	Service     string `json:"service"`
	Operation   string `json:"operation"`
	Metric      string `json:"metric"`
	From        string `json:"from"`
	To          string `json:"to"`
	Environment string `json:"env"`
	MaxHops     int    `json:"max_hops"`
	MaxCauses   int    `json:"max_causes"`
	StepSeconds int    `json:"step_seconds"`
}

// handleRCA ranks the causes of one symptom.
func (s *Server) handleRCA(w http.ResponseWriter, r *http.Request) error {
	if s.rca == nil {
		return &httpError{
			status:  http.StatusServiceUnavailable,
			code:    codeUnavailable,
			message: "root cause analysis is not available: this server has no analyzer configured",
		}
	}

	req, err := parseRCARequest(w, r, s.now())
	if err != nil {
		return err
	}
	// Root cause analysis walks the dependency graph outward from the symptom,
	// so a scoped caller asking about a service they cannot see would be
	// handed the neighbourhood of one.
	if err := requireServiceInScope(r, req.Symptom.Service); err != nil {
		return err
	}

	result, err := s.rca.Analyze(r.Context(), req)
	if errors.Is(err, model.ErrNotFound) {
		// Too little of the symptom is an answer, not a missing resource: as
		// a 404 every quiet service page logged a failed request.
		result = model.RCAResult{Status: model.RCAInsufficient, Symptom: req.Symptom, Range: req.Range, Causes: []model.RCACause{}, Narrative: err.Error()}
	} else if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, rca.Restrict(result, principal(r).AllowedServices()))
	return nil
}

// parseRCARequest reads the request from the body, falling back to the query
// string for anything the body did not set.
func parseRCARequest(w http.ResponseWriter, r *http.Request, now time.Time) (model.RCARequest, error) {
	var body rcaBody
	if r.Body != nil {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
		// A typo in a field name is a request that would otherwise be answered
		// about the wrong service, which is worse than a 400.
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			return model.RCARequest{}, badRequest("body: %s", err)
		}
	}

	q := r.URL.Query()
	service := firstNonEmpty(body.Service, q.Get("service"))
	if service == "" {
		return model.RCARequest{}, badRequest("service is required")
	}

	metric, err := model.ParseMetricKind(firstNonEmpty(body.Metric, q.Get("metric")))
	if err != nil {
		return model.RCARequest{}, badRequest("metric: %s", err)
	}

	window, err := parseTimeRange(rangeValues(body, q), now)
	if err != nil {
		return model.RCARequest{}, err
	}

	step := time.Duration(body.StepSeconds) * time.Second
	if step <= 0 {
		if step, err = stepFor(q, window); err != nil {
			return model.RCARequest{}, err
		}
	}

	maxHops, err := pickCount(body.MaxHops, q, "max_hops")
	if err != nil {
		return model.RCARequest{}, err
	}
	maxCauses, err := pickCount(body.MaxCauses, q, "max_causes")
	if err != nil {
		return model.RCARequest{}, err
	}

	return model.RCARequest{
		Symptom: model.RCASymptom{
			Service:   service,
			Operation: firstNonEmpty(body.Operation, q.Get("operation")),
			Metric:    metric,
		},
		Range:       window,
		Environment: firstNonEmpty(body.Environment, q.Get("env")),
		MaxHops:     maxHops,
		MaxCauses:   maxCauses,
		Step:        step,
	}, nil
}

// rangeValues lets the body's window go through the same parser as a query
// string's, so both accept RFC 3339 and Unix seconds and both are bounded by
// the retention window.
func rangeValues(body rcaBody, q url.Values) url.Values {
	values := url.Values{}
	for _, key := range []string{"from", "to"} {
		if v := q.Get(key); v != "" {
			values.Set(key, v)
		}
	}
	if body.From != "" {
		values.Set("from", body.From)
	}
	if body.To != "" {
		values.Set("to", body.To)
	}
	return values
}

func pickCount(fromBody int, q url.Values, key string) (int, error) {
	if fromBody != 0 {
		if fromBody < 0 {
			return 0, badRequest("%s must not be negative", key)
		}
		return fromBody, nil
	}
	return parseInt(q, key)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
