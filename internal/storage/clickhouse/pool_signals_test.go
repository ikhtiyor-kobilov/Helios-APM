package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// An instrumented connection pool reports what it holds as two counts, used
// and its maximum, under the semantic conventions' names. Neither is a
// fraction, so neither alone says the pool ran out: their ratio does, exactly
// as PostgreSQL's backends over its connection limit.
func TestResourcesDeriveAPoolsUtilisationFromSemconvCounts(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "checkout", metric: "db.client.connection.count", unit: "{connection}", state: "used", peak: 10, trough: 2},
		{service: "checkout", metric: "db.client.connection.count", unit: "{connection}", state: "idle", peak: 8, trough: 0},
		{service: "checkout", metric: "db.client.connection.max", unit: "{connection}", peak: 10, trough: 10},
		{service: "checkout", metric: "db.client.connection.pending_requests", unit: "{request}", peak: 7, trough: 0},
	})
	s := got["checkout"]
	if s.PoolUtilisation != 1 {
		t.Errorf("pool utilisation = %v, want 1: 10 used of 10", s.PoolUtilisation)
	}
	if s.WaitingConnections != 7 {
		t.Errorf("waiting = %v, want 7 pending requests", s.WaitingConnections)
	}
	if !s.Saturated() {
		t.Error("a pool with every connection in use is not saturated")
	}
}

// The OpenTelemetry Java agent and the Python SQLAlchemy instrumentation still
// send the names from before the conventions settled.
func TestResourcesReadThePoolNamesBeforeTheConventionSettled(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "billing", metric: "db.client.connections.usage", unit: "{connection}", state: "used", peak: 8, trough: 1},
		{service: "billing", metric: "db.client.connections.max", unit: "{connection}", peak: 10, trough: 10},
		{service: "billing", metric: "db.client.connections.pending_requests", unit: "{request}", peak: 3, trough: 0},
	})
	s := got["billing"]
	if s.PoolUtilisation != 0.8 {
		t.Errorf("pool utilisation = %v, want 0.8", s.PoolUtilisation)
	}
	if s.WaitingConnections != 3 {
		t.Errorf("waiting = %v, want 3", s.WaitingConnections)
	}
}

// Idle connections are the pool's headroom, not its load: a quiet pool holds
// ten idle connections, and reading those as used made it look full.
func TestIdleConnectionsAreNotPoolLoad(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "checkout", metric: "db.client.connection.count", unit: "{connection}", state: "idle", peak: 10, trough: 8},
		{service: "checkout", metric: "db.client.connection.count", unit: "{connection}", state: "used", peak: 2, trough: 0},
		{service: "checkout", metric: "db.client.connection.max", unit: "{connection}", peak: 10, trough: 10},
	})
	if u := got["checkout"].PoolUtilisation; u != 0.2 {
		t.Errorf("pool utilisation = %v, want 0.2: 2 used of 10", u)
	}
}

// The settled conventions name the state attribute db.client.connection.state,
// not state. Read without it, used and idle fold into one row and the peak of
// the two is taken as the load.
func TestResourceQueryReadsThePoolStateAttribute(t *testing.T) {
	sql, args := buildResourceQuery("helios", model.SignalFilter{Range: window})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "attrs['db.client.connection.state']") {
		t.Fatalf("the query does not read db.client.connection.state:\n%s", sql)
	}
}

// Two pools in one service, a small one full and a large one quiet. Folded by
// service the full pool's 5 was divided by the large pool's 50 and read as a
// tenth: each pool is now divided by its own maximum.
func TestEachPoolIsJudgedAgainstItsOwnMaximum(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "orders", metric: "db.client.connection.count", pool: "reports", state: "used", peak: 5},
		{service: "orders", metric: "db.client.connection.max", pool: "reports", peak: 5, trough: 5},
		{service: "orders", metric: "db.client.connection.count", pool: "main", state: "used", peak: 6},
		{service: "orders", metric: "db.client.connection.max", pool: "main", peak: 50, trough: 50},
	})
	if u := got["orders"].PoolUtilisation; u != 1 {
		t.Errorf("pool utilisation = %v, want 1: the reports pool used 5 of its 5", u)
	}
}

// The pool's name is db.client.connection.pool.name in the settled
// conventions and pool.name before them.
func TestResourceQueryKeepsPoolsApart(t *testing.T) {
	sql, args := buildResourceQuery("helios", model.SignalFilter{Range: window})
	assertBindable(t, sql, args)
	for _, want := range []string{"attrs['db.client.connection.pool.name']", "attrs['pool.name']", "AS pool", ", pool"} {
		if !strings.Contains(sql, want) {
			t.Errorf("the query lacks %q:\n%s", want, sql)
		}
	}
}
