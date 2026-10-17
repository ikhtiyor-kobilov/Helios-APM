package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

// DatabaseReads is what the databases view needs on top of the store: the
// statements, read from spans, and the databases' own metrics. Optional.
type DatabaseReads interface {
	StatementShifts(ctx context.Context, f model.StatementFilter) ([]model.StatementShift, error)
	Resources(ctx context.Context, f model.SignalFilter) (map[string]model.ResourceSnapshot, error)
}

// databaseLimit bounds both lists. Past fifty, a statement is not where the
// time goes.
const databaseLimit = 50

func (s *Server) databaseRoutes(mux *http.ServeMux) {
	if s.databases == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/databases", auth.PermTelemetryRead, s.handleDatabases)
}

// handleDatabases lists the databases the estate calls and the statements it
// makes to them, each against the window before.
func (s *Server) handleDatabases(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	env := q.Get("env")
	allowed, err := s.viewServices(r)
	if err != nil {
		return err
	}
	baseline := window.Previous()

	backends, err := s.store.Backends(r.Context(), model.BackendFilter{
		Range: window, Environment: env, Limit: databaseLimit, AllowedServices: allowed,
	})
	if err != nil {
		return err
	}
	// The databases' own metrics name them as the map does: a PostgreSQL
	// receiver reporting under the backend's name, as docs/ulanish says.
	resources, err := s.databases.Resources(r.Context(), model.SignalFilter{
		Range: window, Environment: env, AllowedServices: allowed,
	})
	if err != nil {
		return err
	}
	out := model.Databases{Range: window, Baseline: baseline,
		Databases: []model.Database{}, Statements: []model.DatabaseStatement{}}
	for _, backend := range backends {
		if backend.ConnectionType != "db" {
			continue
		}
		db := model.Database{Backend: backend}
		if snapshot, ok := resources[backend.Name]; ok {
			db.PoolUtilisation = snapshot.PoolUtilisation
			db.Saturated = snapshot.Saturated()
		}
		out.Databases = append(out.Databases, db)
	}

	shifts, err := s.databases.StatementShifts(r.Context(), model.StatementFilter{
		Range: window, Baseline: baseline, Environment: env,
		SlowFactor: causal.StatementSlowFactor, Limit: databaseLimit, AllowedServices: allowed,
	})
	if err != nil {
		return err
	}
	out.Statements = model.NewDatabaseStatements(shifts, causal.GradeStatements(shifts))
	writeJSON(w, http.StatusOK, out)
	return nil
}
