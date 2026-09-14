package clickhouse

import (
	"strings"
	"testing"
)

/*
 * What a purge deletes, asserted on the statements rather than on a live
 * server. A purge is irreversible, so the predicate that decides which rows go
 * is worth reading in a test rather than discovering afterwards.
 */

func purgeFor(t *testing.T, table string) PurgeStatement {
	t.Helper()
	for _, statement := range PurgeStatements("helios", "checkout", "production") {
		if statement.Table == table {
			return statement
		}
	}
	t.Fatalf("no purge statement touches %s", table)
	return PurgeStatement{}
}

func TestPurgeStatements_CoverEveryTableThatNamesAService(t *testing.T) {
	// The list is the point: a table added later that carries a service name
	// and is not here leaks the service after it was purged. Retention's table
	// list is the nearest thing to a register of what holds telemetry, so the
	// two are compared.
	purged := make(map[string]bool)
	for _, statement := range PurgeStatements("helios", "checkout", "production") {
		purged[statement.Table] = true
	}

	for _, table := range RetentionTables() {
		if !purged[table] {
			t.Errorf("%s expires under retention but is not purged", table)
		}
	}
}

func TestPurgeStatements_BindTheServiceRatherThanInliningIt(t *testing.T) {
	// A service name arrives from an OTLP resource attribute, which is to say
	// from outside. It is never concatenated into the SQL.
	for _, statement := range PurgeStatements("helios", "'; DROP TABLE spans --", "production") {
		if strings.Contains(statement.SQL, "DROP TABLE") {
			t.Fatalf("%s inlined the service name: %s", statement.Table, statement.SQL)
		}
		if strings.Count(statement.SQL, "?") != len(statement.Args) {
			t.Errorf("%s has %d placeholders for %d arguments: %s",
				statement.Table, strings.Count(statement.SQL, "?"), len(statement.Args), statement.SQL)
		}
	}
}

func TestPurgeStatements_ScopeEveryDeleteToOneEnvironment(t *testing.T) {
	// Purging checkout in staging must not touch checkout in production: they
	// are separate registry rows and separate decisions.
	for _, statement := range PurgeStatements("helios", "checkout", "production") {
		if !strings.Contains(statement.SQL, "deployment_env = ?") {
			t.Errorf("%s deletes across every environment: %s", statement.Table, statement.SQL)
		}
	}
}

func TestPurgeStatements_TakeBothSidesOfAnEdge(t *testing.T) {
	// An edge names a caller and a callee. A purge that only matched one side
	// would leave the service on the map as somebody else's neighbour.
	for _, table := range []string{"service_edges_raw", "service_edges_1m"} {
		sql := purgeFor(t, table).SQL
		if !strings.Contains(sql, "client_service = ?") || !strings.Contains(sql, "server_service = ?") {
			t.Errorf("%s does not match both ends of an edge: %s", table, sql)
		}
	}
}

func TestPurgeStatements_LeaveTracesThatOtherServicesShare(t *testing.T) {
	// trace_index is one row per trace, not per service: a checkout span and a
	// cart span share a trace. Deleting by `has(services, 'checkout')` would
	// take cart's trace with it, so the delete is scoped to traces whose whole
	// service set is the one being purged.
	sql := purgeFor(t, "trace_index").SQL
	if !strings.Contains(sql, "groupUniqArrayArray(services) = [?]") {
		t.Fatalf("trace_index is not restricted to single-service traces: %s", sql)
	}
	if strings.Contains(sql, "DELETE WHERE deployment_env = ? AND has(services") {
		t.Fatalf("trace_index deletes every trace the service touched: %s", sql)
	}
}

func TestPurgeStatements_QualifyAndQuoteTheDatabase(t *testing.T) {
	for _, statement := range PurgeStatements("my-db", "checkout", "production") {
		if !strings.HasPrefix(statement.SQL, "ALTER TABLE `my-db`.`") {
			t.Errorf("%s is not qualified: %s", statement.Table, statement.SQL)
		}
	}
}

func TestPurgeStatements_AreFinishedSQL(t *testing.T) {
	// The first version of this built every predicate through Sprintf, and the
	// ten that had nothing to substitute were handed an argument anyway: Go
	// appended `%!(EXTRA string=...)` to the end of each DELETE. Nothing else
	// here noticed, because the damage is past the last placeholder and inside
	// no clause any other assertion reads.
	for _, statement := range PurgeStatements("helios", "checkout", "production") {
		if strings.Contains(statement.SQL, "%") {
			t.Errorf("%s carries an unresolved format directive: %s", statement.Table, statement.SQL)
		}
		if strings.Contains(statement.SQL, dbToken) {
			t.Errorf("%s left the database token unsubstituted: %s", statement.Table, statement.SQL)
		}
	}
}

func TestPurgeTables_MatchTheStatements(t *testing.T) {
	statements := PurgeStatements("helios", "checkout", "production")
	tables := PurgeTables()
	if len(tables) != len(statements) {
		t.Fatalf("PurgeTables lists %d tables for %d statements", len(tables), len(statements))
	}
	for i, statement := range statements {
		if tables[i] != statement.Table {
			t.Errorf("table %d is %s in the list and %s in the statements", i, tables[i], statement.Table)
		}
	}
}
