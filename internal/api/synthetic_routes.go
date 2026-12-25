package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/synthetic"
)

// Synthetic checks: URLs SIRIUS asks on a schedule. Read and written with the
// alert permissions, because a check exists to be alerted on.

// SyntheticChecks is the store behind the endpoints.
type SyntheticChecks interface {
	Checks(ctx context.Context) ([]synthetic.Check, error)
	Check(ctx context.Context, id int64) (synthetic.Check, error)
	SaveCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error)
	DeleteCheck(ctx context.Context, id int64) error
	RecordResult(ctx context.Context, r synthetic.Result) error
	Results(ctx context.Context, checkID int64, limit int) ([]synthetic.Result, error)
	Summaries(ctx context.Context, since time.Time) (map[int64]synthetic.Summary, error)
}

func (s *Server) syntheticRoutes(mux *http.ServeMux) {
	if s.synthetics == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/synthetic-checks", auth.PermAlertsRead, s.handleListChecks)
	s.route(mux, http.MethodPost, "/api/v1/synthetic-checks", auth.PermAlertsWrite, s.handleSaveCheck)
	s.route(mux, http.MethodPut, "/api/v1/synthetic-checks/{id}", auth.PermAlertsWrite, s.handleSaveCheck)
	s.route(mux, http.MethodDelete, "/api/v1/synthetic-checks/{id}", auth.PermAlertsWrite, s.handleDeleteCheck)
	s.route(mux, http.MethodGet, "/api/v1/synthetic-checks/{id}/results", auth.PermAlertsRead, s.handleCheckResults)
	if s.prober != nil {
		s.route(mux, http.MethodPost, "/api/v1/synthetic-checks/{id}/run", auth.PermAlertsWrite, s.handleRunCheck)
	}
}

// checkRow is a check with its last day, which is what the list is read for.
type checkRow struct {
	synthetic.Check
	Day *synthetic.Summary `json:"last_24h"`
}

func (s *Server) handleListChecks(w http.ResponseWriter, r *http.Request) error {
	checks, err := s.synthetics.Checks(r.Context())
	if err != nil {
		return err
	}
	summaries, err := s.synthetics.Summaries(r.Context(), s.now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	rows := make([]checkRow, 0, len(checks))
	for _, check := range checks {
		if !checkVisible(r, check) {
			continue
		}
		row := checkRow{Check: check}
		if summary, ok := summaries[check.ID]; ok {
			row.Day = &summary
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": rows})
	return nil
}

// checkVisible applies service scoping: a check about a service the caller
// may not see is not listed, and one about no service is everyone's.
func checkVisible(r *http.Request, check synthetic.Check) bool {
	return check.Service == "" || requireServiceInScope(r, check.Service) == nil
}

func (s *Server) handleSaveCheck(w http.ResponseWriter, r *http.Request) error {
	var id int64
	if r.Method == http.MethodPut {
		var err error
		if id, err = pathID(r, "id"); err != nil {
			return err
		}
		if _, err := s.changeableCheck(r, id); err != nil {
			return err
		}
	}
	var check synthetic.Check
	if err := decodeJSON(w, r, &check); err != nil {
		return err
	}
	check.ID = id
	if err := validateCheck(&check); err != nil {
		return err
	}
	if check.Service == "" && principal(r).AllowedServices() != nil {
		return badRequest("a scoped caller's checks name one of their services")
	}
	if err := requireServiceInScope(r, check.Service); check.Service != "" && err != nil {
		return err
	}
	saved, err := s.synthetics.SaveCheck(r.Context(), check)
	if err != nil {
		return syntheticError(err)
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
	return nil
}

// validateCheck fills the defaults and refuses what could never pass or
// would load the checked service more than a check should.
func validateCheck(c *synthetic.Check) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return badRequest("a check needs a name")
	}
	parsed, err := url.Parse(c.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return badRequest("url must be an absolute http or https URL")
	}
	switch c.Method = strings.ToUpper(c.Method); c.Method {
	case "":
		c.Method = http.MethodGet
	case http.MethodGet, http.MethodHead:
	default:
		// A check that writes would write every minute.
		return badRequest("method must be GET or HEAD")
	}
	if c.ExpectStatus != 0 && (c.ExpectStatus < 100 || c.ExpectStatus > 599) {
		return badRequest("expect_status must be an HTTP status, or 0 for any 2xx or 3xx")
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = int(synthetic.DefaultInterval.Seconds())
	}
	// The table's own constraint: more often than every 30 s is load on the
	// checked service, not monitoring.
	if c.IntervalSeconds < 30 || c.IntervalSeconds > 3600 {
		return badRequest("interval_seconds must be between 30 and 3600")
	}
	if c.TimeoutMS == 0 {
		c.TimeoutMS = int(synthetic.DefaultTimeout.Milliseconds())
	}
	if c.TimeoutMS < 100 || c.TimeoutMS > 30000 {
		return badRequest("timeout_ms must be between 100 and 30000")
	}
	return nil
}

func (s *Server) handleDeleteCheck(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	check, err := s.changeableCheck(r, id)
	if err != nil {
		return err
	}
	if err := s.synthetics.DeleteCheck(r.Context(), check.ID); err != nil {
		return syntheticError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleCheckResults(w http.ResponseWriter, r *http.Request) error {
	check, err := s.visibleCheck(r)
	if err != nil {
		return err
	}
	limit, err := parseLimit(r.URL.Query())
	if err != nil {
		return err
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	results, err := s.synthetics.Results(r.Context(), check.ID, limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
	return nil
}

// handleRunCheck runs a check now and records it like a scheduled run, so a
// check can be tried while it is being written.
func (s *Server) handleRunCheck(w http.ResponseWriter, r *http.Request) error {
	check, err := s.visibleCheck(r)
	if err != nil {
		return err
	}
	result := s.prober.Probe(r.Context(), check)
	result.At = s.now().UTC()
	if err := s.synthetics.RecordResult(r.Context(), result); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

func (s *Server) visibleCheck(r *http.Request) (synthetic.Check, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return synthetic.Check{}, err
	}
	return s.visibleCheckByID(r, id)
}

// changeableCheck is a visible check the caller may also rewrite or delete.
// One naming no service is everybody's to read, so it is not a scoped caller's
// to point elsewhere.
func (s *Server) changeableCheck(r *http.Request, id int64) (synthetic.Check, error) {
	check, err := s.visibleCheckByID(r, id)
	if err != nil {
		return synthetic.Check{}, err
	}
	if check.Service == "" && principal(r).AllowedServices() != nil {
		return synthetic.Check{}, &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "this check belongs to no one service; changing it needs access to every service"}
	}
	return check, nil
}

func (s *Server) visibleCheckByID(r *http.Request, id int64) (synthetic.Check, error) {
	if s.synthetics == nil {
		return synthetic.Check{}, notFound("no such synthetic check")
	}
	check, err := s.synthetics.Check(r.Context(), id)
	if err != nil {
		return synthetic.Check{}, syntheticError(err)
	}
	if !checkVisible(r, check) {
		return synthetic.Check{}, notFound("no such synthetic check")
	}
	return check, nil
}

func syntheticError(err error) error {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such synthetic check")
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict", message: "a check with that name already exists"}
	default:
		return err
	}
}
