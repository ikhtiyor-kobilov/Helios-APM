package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

/*
 * The retention tier, asserted on the statements rather than on a live server.
 *
 * A wrong TTL is invisible until the day the data it should have kept is gone,
 * so it is checked here: which table belongs to which pillar, and which number
 * each one ends up with.
 */

func statementFor(t *testing.T, policy model.RetentionPolicy, table string) RetentionStatement {
	t.Helper()
	for _, statement := range RetentionStatements("helios", policy) {
		if statement.Table == table {
			return statement
		}
	}
	t.Fatalf("no retention statement touches %s", table)
	return RetentionStatement{}
}

func TestRetentionStatements_FallBackToTheInstanceDefault(t *testing.T) {
	policy := model.RetentionPolicy{RawDays: 7, RollupDays: 30}

	// A policy with no override has to reproduce exactly what the migrations
	// created, or upgrading into this phase would silently retune every table.
	for table, want := range map[string]int{
		"spans":            7,
		"trace_index":      7,
		"logs":             7,
		"profiles":         7,
		"service_ops_1m":   30,
		"log_patterns_1m":  30,
		"metrics":          30,
		"service_edges_1m": 30,
	} {
		if got := statementFor(t, policy, table).Days; got != want {
			t.Errorf("%s kept for %d days, want %d", table, got, want)
		}
	}
}

func TestRetentionStatements_HonourAPerPillarOverride(t *testing.T) {
	policy := model.RetentionPolicy{RawDays: 7, RollupDays: 30}
	policy.Pillars.Logs = model.PillarRetention{HotDays: 2, AggregatedDays: 90}
	policy.Pillars.Traces = model.PillarRetention{HotDays: 3}

	if got := statementFor(t, policy, "logs").Days; got != 2 {
		t.Errorf("logs kept for %d days, want the override's 2", got)
	}
	if got := statementFor(t, policy, "log_patterns_1m").Days; got != 90 {
		t.Errorf("log patterns kept for %d days, want the override's 90", got)
	}
	if got := statementFor(t, policy, "spans").Days; got != 3 {
		t.Errorf("spans kept for %d days, want the override's 3", got)
	}
	// The halves fall back separately: overriding the hot window for traces
	// must not restate the rollup one.
	if got := statementFor(t, policy, "service_ops_1m").Days; got != 30 {
		t.Errorf("trace rollups kept for %d days, want the default 30", got)
	}
	// And an untouched pillar keeps the default.
	if got := statementFor(t, policy, "metrics").Days; got != 30 {
		t.Errorf("metrics kept for %d days, want the default 30", got)
	}
}

func TestRetentionStatements_AreDeleteTTLsOnTheNamedDatabase(t *testing.T) {
	for _, statement := range RetentionStatements("helios", model.RetentionPolicy{RawDays: 1, RollupDays: 1}) {
		if !strings.HasPrefix(statement.SQL, "ALTER TABLE helios.") {
			t.Errorf("%s does not name the database: %s", statement.Table, statement.SQL)
		}
		if !strings.HasSuffix(statement.SQL, "DAY DELETE") {
			t.Errorf("%s is not a DELETE TTL: %s", statement.Table, statement.SQL)
		}
	}
}

// Every table the retention endpoint reports is a table something actually
// alters; the console shows that list as "what was changed".
func TestRetentionTables_MatchTheStatements(t *testing.T) {
	statements := RetentionStatements("helios", model.RetentionPolicy{RawDays: 7, RollupDays: 30})
	if len(RetentionTables()) != len(statements) {
		t.Fatalf("%d tables reported, %d altered", len(RetentionTables()), len(statements))
	}
}
