package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/model"
)

// TierNodesStore is the per-service instance health the flow map rings each
// tier with. Optional on the store, like EdgeSeries.
type TierNodesStore interface {
	TierNodes(ctx context.Context, f model.TierNodesFilter) (map[string]model.TierNodes, error)
}

// handleTierNodes is GET /api/v1/topology/nodes: for every service on the map,
// how many of its instances are fine, warning, failing and idle.
//
// Scoped the way the topology is: a reader sees the instances of the services
// they may see and no others, so the response can never name a service the
// map itself would not draw.
func (s *Server) handleTierNodes(w http.ResponseWriter, r *http.Request) error {
	store, ok := s.store.(TierNodesStore)
	if !ok {
		return notFound("node health is not available")
	}
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	tiers, err := store.TierNodes(r.Context(), model.TierNodesFilter{
		Range:           window,
		Environment:     q.Get("env"),
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if tiers == nil {
		tiers = map[string]model.TierNodes{}
	}
	writeJSON(w, http.StatusOK, struct {
		Range    model.TimeRange            `json:"range"`
		Services map[string]model.TierNodes `json:"services"`
	}{window, tiers})
	return nil
}
