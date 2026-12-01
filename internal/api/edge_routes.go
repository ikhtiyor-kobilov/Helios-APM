package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/model"
)

// EdgeSeries is the series of one call relationship. Optional on the store:
// the span store has it, and a fake without it answers 404 for the route.
type EdgeSeries interface {
	EdgeRED(ctx context.Context, f model.EdgeREDFilter) (model.REDSeries, error)
}

// handleEdgeRED is the load, errors and latency of the calls from one node to
// another over the window — what the map shows when a line is picked — or,
// with no client, of every call into one node: a database's own series.
//
// Scope: the caller must be allowed to see the caller of the edge, and the
// callee must be either a service they may see or something that is not a
// service at all (a database, a broker). An edge from a visible service into
// a hidden one would tell them the hidden one exists, which the map itself
// never does (see visibleEdges).
func (s *Server) handleEdgeRED(w http.ResponseWriter, r *http.Request) error {
	edges, ok := s.store.(EdgeSeries)
	if !ok {
		return notFound("edge series are not available")
	}
	q := r.URL.Query()
	client, server := q.Get("client"), q.Get("server")
	if server == "" {
		return badRequest("server is required")
	}
	// Without a client this is every caller of server summed: a database's
	// own series. A scoped reader gets only their callers' share of it.
	if client != "" {
		if err := requireServiceInScope(r, client); err != nil {
			return err
		}
	}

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

	if allowed := principal(r).AllowedServices(); allowed != nil && requireServiceInScope(r, server) != nil {
		hidden, err := s.isService(r.Context(), server, q.Get("env"), window)
		if err != nil {
			return err
		}
		if hidden {
			return notFound("no such edge: %s -> %s", client, server)
		}
	}

	filter := model.EdgeREDFilter{
		Range:          window,
		Client:         client,
		Server:         server,
		ConnectionType: q.Get("connection_type"),
		Environment:    q.Get("env"),
		Step:           step,
	}
	if client == "" {
		filter.AllowedClients = principal(r).AllowedServices()
	}
	series, err := edges.EdgeRED(r.Context(), filter)
	if err != nil {
		return err
	}
	if series.Points == nil {
		series.Points = []model.REDPoint{}
	}
	writeJSON(w, http.StatusOK, series)
	return nil
}

// isService reports whether a name reported spans of its own in the window,
// unscoped. The answer never leaves the server.
func (s *Server) isService(ctx context.Context, name, env string, window model.TimeRange) (bool, error) {
	services, err := s.store.Services(ctx, model.ServiceFilter{Range: window, Environment: env})
	if err != nil {
		return false, err
	}
	for _, svc := range services {
		if svc.Name == name {
			return true, nil
		}
	}
	return false, nil
}
