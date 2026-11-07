package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/intelligence/resource"
	"github.com/helios-io/helios/internal/model"
)

// Resources reads what each service holds of its machine, from the metric
// pillar. Optional: without it the route is not registered.
type Resources interface {
	ResourceFootprints(ctx context.Context, f model.ResourceFilter) ([]model.ServiceFootprint, error)
}

func (s *Server) resourceRoutes(mux *http.ServeMux) {
	if s.resources == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/resources", auth.PermTelemetryRead, s.handleResources)
}

// handleResources answers, for every service in the window: how much of the
// machine, why, and what to change. The judgement is computed here rather than
// stored, like the heap verdict: it is a pure function of the readings, and a
// window the reader widens is a different question.
func (s *Server) handleResources(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	allowed, err := s.viewServices(r)
	if err != nil {
		return err
	}

	footprints, err := s.resources.ResourceFootprints(r.Context(), model.ResourceFilter{
		Range: window, Environment: q.Get("env"), AllowedServices: allowed,
		Step: trendStep(window.Duration(), heapBuckets),
	})
	if err != nil {
		return err
	}

	services := make([]model.ServiceResources, 0, len(footprints))
	for _, footprint := range footprints {
		services = append(services, resource.Diagnose(footprint))
	}
	resource.Rank(services)
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "services": services})
	return nil
}
