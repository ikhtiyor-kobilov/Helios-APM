package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Infrastructure reads the hosts and containers under the services. Optional:
// an instance with no metric pillar has nothing to read it from, and the route
// is not registered.
type Infrastructure interface {
	Infrastructure(ctx context.Context, f model.InfrastructureFilter) (model.Infrastructure, error)
}

func (s *Server) infrastructureRoutes(mux *http.ServeMux) {
	if s.infrastructure == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/infrastructure", auth.PermTelemetryRead, s.handleInfrastructure)
}

// handleInfrastructure is every host and container in the window.
//
// Scoped on the service that reported each row. Hostmetrics report under a
// service of their own — "infra" in the documented setup — so a caller scoped
// to their own services sees their containers and not the hosts, which is the
// honest answer: a host is shared, and its other tenants are not theirs.
func (s *Server) handleInfrastructure(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	step, err := stepFor(q, window)
	if err != nil {
		return err
	}
	if err := checkBuckets(window, step); err != nil {
		return err
	}

	infra, err := s.infrastructure.Infrastructure(r.Context(), model.InfrastructureFilter{
		Range: window, Environment: q.Get("env"), Step: step,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, infra)
	return nil
}
