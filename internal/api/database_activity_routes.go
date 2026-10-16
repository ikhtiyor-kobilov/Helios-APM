package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// A database's own activity: its wait states and its top statements with
// their plans, from the PostgreSQL receiver's events.
//
// Unlike the databases list, which is its callers' calls and so can be cut to
// a scoped reader's own callers, this is what the database did for everyone:
// another team's statements and their text. A scoped reader therefore gets it
// only for a database filed under their services in the registry, and a 404
// otherwise, as for any name they may not see.

// DatabaseActivity reads one database's activity.
type DatabaseActivity interface {
	DatabaseActivity(ctx context.Context, f model.DatabaseActivityFilter) (model.DatabaseActivity, error)
}

func (s *Server) databaseActivityRoutes(mux *http.ServeMux) {
	if s.databaseActivity == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/databases/{name}/activity", auth.PermTelemetryRead, s.handleDatabaseActivity)
}

func (s *Server) handleDatabaseActivity(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if allowed := principal(r).AllowedServices(); allowed != nil && !slices.Contains(allowed, name) {
		return notFound("no database named %q", name)
	}
	activity, err := s.databaseActivity.DatabaseActivity(r.Context(), model.DatabaseActivityFilter{
		Range: window, Environment: q.Get("env"), Name: name, Limit: databaseLimit,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, activity)
	return nil
}
