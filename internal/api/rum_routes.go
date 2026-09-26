package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// RUM reads what the browser agent sent. Optional: without it the routes are
// not registered.
type RUM interface {
	RUMApps(ctx context.Context, f model.RUMFilter) ([]model.RUMApp, error)
	RUMOverview(ctx context.Context, f model.RUMFilter) (model.RUMOverview, error)
}

func (s *Server) rumRoutes(mux *http.ServeMux) {
	if s.rum == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/rum", auth.PermTelemetryRead, s.handleRUMApps)
	s.route(mux, http.MethodGet, "/api/v1/rum/{service}", auth.PermTelemetryRead, s.handleRUMOverview)
}

func (s *Server) handleRUMApps(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	apps, err := s.rum.RUMApps(r.Context(), model.RUMFilter{
		Range: window, Environment: q.Get("env"), AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if apps == nil {
		apps = []model.RUMApp{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "apps": apps})
	return nil
}

func (s *Server) handleRUMOverview(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	service := r.PathValue("service")
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	overview, err := s.rum.RUMOverview(r.Context(), model.RUMFilter{
		Range: window, Service: service, Environment: q.Get("env"),
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "overview": overview})
	return nil
}
