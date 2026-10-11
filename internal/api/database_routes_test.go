package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeDatabaseReads struct {
	statementFilter model.StatementFilter
	shifts          []model.StatementShift
	resources       map[string]model.ResourceSnapshot
}

func (f *fakeDatabaseReads) StatementShifts(_ context.Context, filter model.StatementFilter) ([]model.StatementShift, error) {
	f.statementFilter = filter
	return f.shifts, nil
}

func (f *fakeDatabaseReads) Resources(context.Context, model.SignalFilter) (map[string]model.ResourceSnapshot, error) {
	return f.resources, nil
}

func TestDatabases_ListsOnlyDatabasesAndGradesTheirStatements(t *testing.T) {
	store := &fakeStore{backends: []model.Backend{
		{Name: "orders-db", ConnectionType: "db", RED: model.RED{Calls: 9000}},
		{Name: "kafka", ConnectionType: "messaging", RED: model.RED{Calls: 100}},
	}}
	reads := &fakeDatabaseReads{
		resources: map[string]model.ResourceSnapshot{"orders-db": {Service: "orders-db", PoolUtilisation: 0.9}},
		shifts: []model.StatementShift{{
			Service: "checkout", Dependency: "orders-db", Statement: "SELECT ?",
			Calls: 4000, Traces: 100, BaselineCalls: 200, BaselineTraces: 100,
			P95NS: 2e6, BaselineP95NS: 2e6,
		}},
	}
	srv, err := api.NewServer(api.Options{
		Store: store, Databases: reads,
		Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	rec := get(t, srv, "/api/v1/databases?range=1h")
	assertStatus(t, rec, http.StatusOK)
	var body model.Databases
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Databases) != 1 || body.Databases[0].Name != "orders-db" || !body.Databases[0].Saturated {
		t.Errorf("databases = %+v, want orders-db with its full pool", body.Databases)
	}
	// Forty calls per request against two: the N+1 the page exists to find.
	if len(body.Statements) != 1 || body.Statements[0].CallsPerRequest != 40 ||
		len(body.Statements[0].Verdicts) == 0 || body.Statements[0].Verdicts[0] != model.StatementAmplified {
		t.Errorf("statements = %+v", body.Statements)
	}
	// The baseline is the window before, as long as the window.
	if reads.statementFilter.Baseline.Duration() != reads.statementFilter.Range.Duration() {
		t.Errorf("baseline = %+v", reads.statementFilter.Baseline)
	}
}
