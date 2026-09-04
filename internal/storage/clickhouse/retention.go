package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// Retention is a TTL, and a TTL lives in the table definition. Changing it from
// the console therefore means an ALTER, not a row in a settings table that
// something later reads: a retention setting that does not reach the storage
// engine is a number an operator believes and disk that fills anyway.
//
// The ALTER itself is cheap — it rewrites metadata and lets the background
// merges apply the new expression — but it is not instant in its effect, which
// is why the API reports what was applied rather than claiming data is already
// gone.

// retentionTargets pairs each table with the column its TTL is measured from.
// They are listed rather than discovered because a table added later must be a
// deliberate decision about how long its data is worth keeping.
var retentionTargets = struct {
	raw    []retentionTarget
	rollup []retentionTarget
}{
	raw: []retentionTarget{
		{table: "spans", expression: "toDateTime(timestamp)"},
		{table: "trace_index", expression: "toDateTime(start_ts)"},
		{table: "service_edges_raw", expression: "toDateTime(timestamp)"},
		{table: "logs", expression: "toDateTime(timestamp)"},
	},
	rollup: []retentionTarget{
		{table: "service_ops_1m", expression: "ts"},
		{table: "service_edges_1m", expression: "ts"},
		{table: "log_patterns_1m", expression: "ts"},
		// Metric points are raw rows but belong to the rollup budget: a point
		// is already an aggregate, a month of them costs a fraction of a week
		// of spans, and "was it always like this" is the question they exist to
		// answer — which a seven-day raw window cannot.
		{table: "metrics", expression: "toDateTime(timestamp)"},
	},
}

type retentionTarget struct {
	table      string
	expression string
}

// ApplyRetention rewrites the TTL on every span and rollup table.
//
// Both numbers are validated by the caller; this refuses zero as a safety
// interlock rather than as validation, because "keep for 0 days" reaching a
// TTL would delete the instance's history at the next merge.
func (q *Queries) ApplyRetention(ctx context.Context, policy model.RetentionPolicy) error {
	if policy.RawDays <= 0 || policy.RollupDays <= 0 {
		return fmt.Errorf("clickhouse: retention must be at least one day, got raw=%d rollup=%d",
			policy.RawDays, policy.RollupDays)
	}

	for _, group := range []struct {
		days    int
		targets []retentionTarget
	}{
		{policy.RawDays, retentionTargets.raw},
		{policy.RollupDays, retentionTargets.rollup},
	} {
		for _, target := range group.targets {
			stmt := fmt.Sprintf("ALTER TABLE %s.%s MODIFY TTL %s + INTERVAL %d DAY DELETE",
				q.db(), quoteIdent(target.table), target.expression, group.days)
			if err := q.client.Conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("apply retention to %s: %w", target.table, err)
			}
		}
	}
	return nil
}

// RetentionTables lists what ApplyRetention touches, so the API can say what it
// changed instead of asking the reader to trust it.
//
// It is a method rather than a package function so Queries satisfies the API's
// Retention interface whole, and the caller does not have to remember to pair
// two things that only make sense together.
func (q *Queries) RetentionTables() []string { return RetentionTables() }

// RetentionTables is the same list, for callers that have no Queries.
func RetentionTables() []string {
	names := make([]string, 0, len(retentionTargets.raw)+len(retentionTargets.rollup))
	for _, t := range retentionTargets.raw {
		names = append(names, t.table)
	}
	for _, t := range retentionTargets.rollup {
		names = append(names, t.table)
	}
	return names
}
