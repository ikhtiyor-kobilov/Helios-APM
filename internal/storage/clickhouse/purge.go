package clickhouse

import (
	"context"
	"fmt"
	"strings"
)

/*
 * Deleting one service's telemetry.
 *
 * Retention answers "how long is anything kept". This answers a different
 * question — "that service is gone, take its data with it" — and it is the one
 * destructive operation the API can ask of ClickHouse. It is built the same way
 * retention is: a pure function that produces the statements, so what a purge
 * would delete can be read in a test instead of discovered on a live server.
 *
 * Every delete is a mutation. ClickHouse runs those in the background, so the
 * rows are gone when the merges say they are, not when the call returns; the
 * API reports which tables were asked rather than claiming the data is already
 * gone. That is the same honesty retention's response already practises.
 */

// PurgeStatement is one ALTER ... DELETE, paired with what it clears and the
// values that bind it.
type PurgeStatement struct {
	Table string
	SQL   string
	Args  []any
}

// purgeTarget pairs a table with the predicate that selects one service's rows
// in it, and with the arguments that predicate binds.
//
// The predicate is written out per table rather than generated, because three
// of them are not "service_name = x": an edge names two services, a trace names
// every service it passed through, and both need saying rather than deriving.
//
// `where` may contain dbToken where it needs the quoted database name, and
// nothing else is substituted into it. A format verb was the obvious way to do
// that and the wrong one: the ten predicates that need no substitution then
// carry a Sprintf argument they never consume, and Go writes `%!(EXTRA ...)`
// into the middle of a DELETE without failing anything.
type purgeTarget struct {
	table string
	where string
	args  func(service, environment string) []any
}

// dbToken stands for the quoted database name inside a predicate.
const dbToken = "{db}"

// byService is the predicate almost every table uses: one service, in one
// environment.
func byService(table string) purgeTarget {
	return byServiceColumn(table, "service_name")
}

// byServiceColumn is byService for a table that names its service column
// otherwise — the transaction rollups call it `service`, because there it is
// the transaction's entry point rather than the reporter of a span.
func byServiceColumn(table, column string) purgeTarget {
	return purgeTarget{
		table: table,
		where: column + " = ? AND deployment_env = ?",
		args:  func(service, environment string) []any { return []any{service, environment} },
	}
}

// byEdge matches a service at either end of a call. A purge that only matched
// the caller would leave the service drawn on the map as somebody else's
// neighbour.
func byEdge(table string) purgeTarget {
	return purgeTarget{
		table: table,
		where: "deployment_env = ? AND (client_service = ? OR server_service = ?)",
		args: func(service, environment string) []any {
			return []any{environment, service, service}
		},
	}
}

// purgeTargets is every table that stores a service name, in the order a purge
// issues them. The list is compared against the retention register in
// purge_test.go, so a table added to one and forgotten in the other fails.
var purgeTargets = []purgeTarget{
	byService("spans"),
	traceIndexTarget(),
	byService("service_ops_1m"),
	byService("service_ops_1h"),
	byEdge("service_edges_raw"),
	byEdge("service_edges_1m"),
	byEdge("service_edges_1h"),
	byService("logs"),
	byService("log_patterns_1m"),
	byService("metrics"),
	byService("metric_series"),
	byService("profiles"),
	byService("slo_events_1m"),
	byService("slo_events_1h"),
	byServiceColumn("transactions_1m", "service"),
	byServiceColumn("transactions_1h", "service"),
	byService("instances_1m"),
	// A RUM app's events, under the app's name (its service.name).
	byServiceColumn("rum_events", "app"),
	entityFacetsTarget(),
}

// entityFacetsTarget removes what the map knew about the service: its icon,
// its language, its runtime.
//
// Its key column is `name` rather than `service_name`, because the same table
// holds a row for every database and broker on the map and those have no
// service name. Purging `checkout` therefore takes checkout's row and leaves
// `postgresql`'s, which is right: nobody asked for the database to be
// forgotten.
//
// It carries no TTL, so nothing else would ever remove this row. A purge is
// the only way a name leaves this table, which is exactly the promise a purge
// makes.
func entityFacetsTarget() purgeTarget {
	return purgeTarget{
		table: "entity_facets",
		where: "deployment_env = ? AND name = ?",
		args: func(service, environment string) []any {
			return []any{environment, service}
		},
	}
}

// traceIndexTarget deletes only the traces that belong to this service alone.
//
// trace_index holds one row per trace, and a trace crosses services: a checkout
// span and a cart span share one. `has(services, 'checkout')` would therefore
// delete cart's trace as well. The subquery re-aggregates the index — which is
// what makes it correct across unmerged parts, since a mutation sees parts
// individually and a single part can hold half of a trace's service set — and
// keeps only the traces whose entire set is the service being purged. A trace
// that is genuinely shared keeps its index row; its purged spans are gone, so
// it renders as the partial trace it now is.
func traceIndexTarget() purgeTarget {
	return purgeTarget{
		table: "trace_index",
		where: `deployment_env = ? AND trace_id IN (
	SELECT trace_id FROM ` + dbToken + ".`trace_index`" + `
	WHERE deployment_env = ? AND has(services, ?)
	GROUP BY trace_id
	HAVING groupUniqArrayArray(services) = [?]
)`,
		args: func(service, environment string) []any {
			return []any{environment, environment, service, service}
		},
	}
}

// PurgeStatements builds what PurgeService would run.
func PurgeStatements(database, service, environment string) []PurgeStatement {
	quoted := quoteIdent(database)
	statements := make([]PurgeStatement, 0, len(purgeTargets))
	for _, target := range purgeTargets {
		where := strings.ReplaceAll(target.where, dbToken, quoted)
		statements = append(statements, PurgeStatement{
			Table: target.table,
			SQL: fmt.Sprintf("ALTER TABLE %s.%s DELETE WHERE %s",
				quoted, quoteIdent(target.table), where),
			Args: target.args(service, environment),
		})
	}
	return statements
}

// PurgeTables lists what a purge touches, in the order it touches them, so the
// API can name them instead of asking the reader to trust it.
func PurgeTables() []string {
	tables := make([]string, 0, len(purgeTargets))
	for _, target := range purgeTargets {
		tables = append(tables, target.table)
	}
	return tables
}

// PurgeService deletes one service's telemetry from every table that holds it.
//
// The service and environment are refused when empty rather than treated as a
// wildcard: an empty predicate here is an emptied instance, and a purge is the
// one call where a missing argument must not mean "all of them".
func (q *Queries) PurgeService(ctx context.Context, service, environment string) ([]string, error) {
	if service == "" || environment == "" {
		return nil, fmt.Errorf("clickhouse: a purge needs a service and an environment, got %q in %q",
			service, environment)
	}

	purged := make([]string, 0, len(purgeTargets))
	for _, statement := range PurgeStatements(q.client.Database, service, environment) {
		if err := q.client.Conn.Exec(ctx, statement.SQL, statement.Args...); err != nil {
			// Named rather than wrapped alone: a purge that fails halfway has
			// deleted from the tables before it, and the operator needs to know
			// which one to retry from.
			return purged, fmt.Errorf("purge %s from %s: %w", service, statement.Table, err)
		}
		purged = append(purged, statement.Table)
	}
	return purged, nil
}

// PurgeTables satisfies the API's interface alongside PurgeService, so a caller
// cannot hold one without the other.
func (q *Queries) PurgeTables() []string { return PurgeTables() }
