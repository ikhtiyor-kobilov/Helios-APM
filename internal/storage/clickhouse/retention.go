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

// retentionPillars pairs each pillar with the tables that hold its hot rows and
// the tables that hold the aggregate outliving them.
//
// They are listed rather than discovered because a table added later must be a
// deliberate decision about which pillar pays for it and how long its data is
// worth keeping.
var retentionPillars = []pillarTargets{
	{
		pillar: model.PillarTraces,
		hot: []retentionTarget{
			{table: "spans", expression: "toDateTime(timestamp)"},
			{table: "trace_index", expression: "toDateTime(start_ts)"},
			{table: "service_edges_raw", expression: "toDateTime(timestamp)"},
		},
		aggregated: []retentionTarget{
			{table: "service_ops_1m", expression: "ts"},
			{table: "service_edges_1m", expression: "ts"},
			{table: "service_ops_1h", expression: "ts"},
			{table: "service_edges_1h", expression: "ts"},
		},
	},
	{
		pillar: model.PillarLogs,
		hot:    []retentionTarget{{table: "logs", expression: "toDateTime(timestamp)"}},
		aggregated: []retentionTarget{
			{table: "log_patterns_1m", expression: "ts"},
		},
	},
	{
		pillar: model.PillarMetrics,
		// No hot tier. A metric point is already an aggregate: a month of them
		// costs a fraction of a week of spans, and "was it always like this" is
		// the question they exist to answer — which a raw window cannot.
		aggregated: []retentionTarget{{table: "metrics", expression: "toDateTime(timestamp)"}},
	},
	{
		pillar: model.PillarProfiles,
		// No aggregate. A flamegraph is built from the samples; there is
		// nothing to roll a profile up into that still answers "which function".
		hot: []retentionTarget{{table: "profiles", expression: "toDateTime(timestamp)"}},
	},
}

// retentionTarget pairs a table with the column its TTL is measured from.
type retentionTarget struct {
	table      string
	expression string
}

// pillarTargets is one signal's two tiers.
type pillarTargets struct {
	pillar     model.Pillar
	hot        []retentionTarget
	aggregated []retentionTarget
}

// ApplyRetention rewrites the TTL on every table, per pillar.
//
// Both instance-wide numbers are validated by the caller; this refuses zero as
// a safety interlock rather than as validation, because "keep for 0 days"
// reaching a TTL would delete the instance's history at the next merge. The
// per-pillar overrides go through the same check after they have been resolved,
// so an override of zero is the default rather than an emptied table.
func (q *Queries) ApplyRetention(ctx context.Context, policy model.RetentionPolicy) error {
	if policy.RawDays <= 0 || policy.RollupDays <= 0 {
		return fmt.Errorf("clickhouse: retention must be at least one day, got raw=%d rollup=%d",
			policy.RawDays, policy.RollupDays)
	}

	for _, statement := range RetentionStatements(q.db(), policy) {
		if err := q.client.Conn.Exec(ctx, statement.SQL); err != nil {
			return fmt.Errorf("apply retention to %s: %w", statement.Table, err)
		}
	}
	return nil
}

// RetentionStatement is one ALTER, paired with what it touches.
type RetentionStatement struct {
	Pillar model.Pillar
	Table  string
	Days   int
	SQL    string
}

// RetentionStatements builds what ApplyRetention would run.
//
// It is separate from the execution so the tier can be asserted in a unit test
// rather than by running an ALTER against a live server — which is the only way
// a per-pillar policy gets checked at all, since the wrong TTL is invisible
// until the day the data it should have kept is gone.
func RetentionStatements(database string, policy model.RetentionPolicy) []RetentionStatement {
	statements := make([]RetentionStatement, 0, 8)
	for _, pillar := range retentionPillars {
		tier := policy.For(pillar.pillar)
		for _, group := range []struct {
			days    int
			targets []retentionTarget
		}{
			{tier.HotDays, pillar.hot},
			{tier.AggregatedDays, pillar.aggregated},
		} {
			for _, target := range group.targets {
				statements = append(statements, RetentionStatement{
					Pillar: pillar.pillar,
					Table:  target.table,
					Days:   group.days,
					SQL: fmt.Sprintf("ALTER TABLE %s.%s MODIFY TTL %s + INTERVAL %d DAY DELETE",
						database, quoteIdent(target.table), target.expression, group.days),
				})
			}
		}
	}
	return statements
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
	names := make([]string, 0, 8)
	for _, pillar := range retentionPillars {
		for _, group := range [][]retentionTarget{pillar.hot, pillar.aggregated} {
			for _, target := range group {
				names = append(names, target.table)
			}
		}
	}
	return names
}
