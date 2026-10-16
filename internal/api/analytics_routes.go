package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/helios-io/helios/internal/analytics"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// The analytics query language: the one question no page asks.
//
// telemetry:read, because a query reads what the trace list reads and no
// more: the window, the environment and the caller's scope are this
// handler's, not the query's (analytics.Filter), so a query cannot widen
// them. A query that does not parse is refused with where it went wrong —
// `pos` is a byte offset into the text — so the console can point at it.

// Analytics runs a parsed query.
type Analytics interface {
	Analytics(ctx context.Context, query *analytics.Query, f analytics.Filter) (analytics.Result, error)
}

func (s *Server) analyticsRoutes(mux *http.ServeMux) {
	if s.analytics == nil {
		return
	}
	s.route(mux, http.MethodPost, "/api/v1/analytics/query", auth.PermTelemetryRead, s.handleAnalyticsQuery)
}

func (s *Server) handleAnalyticsQuery(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Query string `json:"query"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		return err
	}
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	query, err := analytics.Parse(body.Query)
	var perr *analytics.Error
	if errors.As(err, &perr) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{"code": "invalid_query", "message": perr.Message, "pos": perr.Pos},
		})
		return nil
	}
	if err != nil {
		return err
	}
	users := s.businessUserAttrs
	if len(users) == 0 {
		users = model.DefaultUserAttributes
	}
	result, err := s.analytics.Analytics(r.Context(), query, analytics.Filter{
		From: window.From, To: window.To, Environment: q.Get("env"),
		AllowedServices: principal(r).AllowedServices(), UserAttributes: users,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "result": result})
	return nil
}
