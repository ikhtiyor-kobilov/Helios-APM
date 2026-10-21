package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Both halves of the comparison are scoped: a caller who may see no services
// must not learn a statement from the baseline side of the join either.
func TestStatementShiftsQueryRefusesAnEmptyScopeOnBothSides(t *testing.T) {
	f := model.StatementFilter{
		Range:           window,
		Baseline:        model.TimeRange{From: window.From.Add(-time.Hour), To: window.From},
		SlowFactor:      3,
		AllowedServices: []string{},
	}
	sql, args := buildStatementShiftsQuery("helios", f)
	assertBindable(t, sql, args)
	if n := strings.Count(sql, "1 = 0"); n != 2 {
		t.Fatalf("the empty scope is applied %d times, want once per side:\n%s", n, sql)
	}
}

// PostgreSQL reports how many backends are connected and how many it allows
// as two counts, neither a fraction. Their ratio is the database's connection
// utilisation, which is what "the database ran out of connections" needs.
func TestResourcesDeriveADatabasesConnectionUtilisation(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "postgresql", metric: "postgresql.backends", unit: "1", peak: 95, trough: 12},
		{service: "postgresql", metric: "postgresql.connection.max", unit: "{connections}", peak: 100, trough: 100},
		{service: "checkout", metric: "process.cpu.utilization", unit: "1", peak: 0.4, trough: 0.1},
	})
	if u := got["postgresql"].PoolUtilisation; u != 0.95 {
		t.Errorf("postgresql pool utilisation = %v, want 0.95", u)
	}
	if !got["postgresql"].Saturated() {
		t.Error("a database at 95% of its connections is not saturated")
	}
	if got["checkout"].CPU != 0.4 {
		t.Errorf("checkout cpu = %v, want 0.4: the other rows are read as before", got["checkout"].CPU)
	}
}

// A backend count alone says nothing: 95 of what.
func TestResourcesNeedBothCountsForAUtilisation(t *testing.T) {
	got := snapshotsFrom([]resourceRow{
		{service: "postgresql", metric: "postgresql.backends", unit: "1", peak: 95, trough: 12},
	})
	if u := got["postgresql"].PoolUtilisation; u != 0 {
		t.Errorf("pool utilisation = %v from a count with no limit, want 0", u)
	}
}

// A statement is graded the way a transaction is: each call against the
// statement's own baseline median, failures counted only as failures, and no
// grade at all without a baseline to grade against.
func TestStatementShiftsQueryGradesEachCallAgainstItsOwnMedian(t *testing.T) {
	f := model.StatementFilter{
		Range:      window,
		Baseline:   model.TimeRange{From: window.From.Add(-time.Hour), To: window.From},
		SlowFactor: 3,
	}
	sql, args := buildStatementShiftsQuery("helios", f)
	assertBindable(t, sql, args)
	for _, want := range []string{
		"toUInt64(quantile(0.5)(duration_ns)) AS p50",
		"NOT w.is_error AND b.p50 > 0",
		"w.duration_ns > 3 * b.p50 AND w.duration_ns <= 5 * b.p50) AS slow",
		"w.duration_ns > 5 * b.p50 AND w.duration_ns <= 10 * b.p50) AS very_slow",
		"w.duration_ns > 10 * b.p50) AS stalled",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q:\n%s", want, sql)
		}
	}
}
