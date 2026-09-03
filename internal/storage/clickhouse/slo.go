package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// SLI counts, read from the slo_events_1m rollup.
//
// Two queries answer everything the phase needs: the counts over one window,
// which every burn rate and budget is computed from, and the same counts
// bucketed over time, which the burndown chart draws. Both read the rollup
// rather than raw spans — a 30-day window over raw spans is a scan nobody
// should run from a web request, and the spans are not there anyway.

// SLIFilter names the events an objective is about.
type SLIFilter struct {
	Range       model.TimeRange
	Service     string
	Operation   string
	Environment string
	// Kind decides what "good" means: availability counts anything that did
	// not fail, latency additionally requires the rung.
	Kind slo.Kind
	// LadderIndex is the position of the objective's threshold in
	// slo.LatencyLadder. Ignored for availability.
	LadderIndex int
	// SpanKind restricts to one kind. Server is the meaningful default: an SLO
	// is a promise about what a service serves, not about what it calls.
	SpanKind string
	Step     time.Duration
	// Services scopes the read to what a principal may see, like every other
	// query here.
	Services []string
}

func (f SLIFilter) spanKind() string {
	if f.SpanKind == "" {
		return "server"
	}
	return f.SpanKind
}

// goodExpression is the SELECT term that counts good events.
//
// For latency it indexes the merged ladder array. ClickHouse arrays are
// 1-based, which is the off-by-one this expression exists to contain: every
// other place in the codebase counts from zero.
func goodExpression(f SLIFilter) string {
	if f.Kind == slo.KindLatency {
		return fmt.Sprintf("sumForEachMerge(fast)[%d]", f.LadderIndex+1)
	}
	return "sum(total) - sum(errors)"
}

func buildSLICountsQuery(db string, f SLIFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.add("span_kind = ?", f.spanKind())
	p.addIf(f.Operation != "", "span_name = ?", f.Operation)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.Services)

	// The alias may not be `total`: ClickHouse would then read the `total` in
	// the good expression as the alias rather than the column, and refuse the
	// query as an aggregate inside an aggregate.
	sql := fmt.Sprintf(`SELECT
	sum(total) AS events,
	%s AS good
FROM %s.slo_events_1m%s`, goodExpression(f), db, p.where())

	return sql, p.args
}

// SLICounts totals one window.
func (q *Queries) SLICounts(ctx context.Context, f SLIFilter) (slo.Counts, error) {
	sql, args := buildSLICountsQuery(q.db(), f)

	var (
		total uint64
		good  float64 // sumForEachMerge yields Float64 for the merged array
	)
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&total, &good); err != nil {
		return slo.Counts{}, fmt.Errorf("query sli counts for %s: %w", f.Service, err)
	}
	counts := slo.Counts{Total: total, Good: uint64(good)}
	if counts.Good > counts.Total {
		// Cannot happen from consistent rows, but a merged aggregate and a sum
		// read at different granularities is exactly where it would, and a
		// negative bad count would produce a budget above 100%.
		counts.Good = counts.Total
	}
	return counts, nil
}

func buildSLISeriesQuery(db string, f SLIFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())

	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.add("span_kind = ?", f.spanKind())
	p.addIf(f.Operation != "", "span_name = ?", f.Operation)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.Services)

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(total) AS events,
	%s AS good
FROM %s.slo_events_1m%s
GROUP BY bucket
ORDER BY bucket`, goodExpression(f), db, p.where())

	return sql, append([]any{stepSeconds, stepSeconds}, p.args...)
}

// SLISeries returns the counts bucketed over time.
//
// The burndown is drawn from this by accumulating: the budget remaining at any
// point is the allowance minus everything spent before it, which is a running
// total the caller does rather than something the database can express without
// a window function over a merged aggregate.
func (q *Queries) SLISeries(ctx context.Context, f SLIFilter) ([]slo.Bucket, error) {
	sql, args := buildSLISeriesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query sli series for %s: %w", f.Service, err)
	}
	defer rows.Close()

	points := make([]slo.Bucket, 0, 64)
	for rows.Next() {
		var (
			point slo.Bucket
			total uint64
			good  float64
		)
		if err := rows.Scan(&point.Timestamp, &total, &good); err != nil {
			return nil, fmt.Errorf("scan sli point: %w", err)
		}
		point.Counts = slo.Counts{Total: total, Good: uint64(good)}
		if point.Good > point.Total {
			point.Good = point.Total
		}
		points = append(points, point)
	}
	return points, rows.Err()
}

// SLIWindow counts one window for one objective.
//
// It is the shape the alert evaluator needs — an objective and two instants,
// rather than a filter it would have to assemble itself — so the alerting
// package can depend on a two-method interface instead of on this one.
func (q *Queries) SLIWindow(ctx context.Context, objective slo.Objective, from, to time.Time) (slo.Counts, error) {
	index, _ := slo.LadderIndex(objective.LatencyThresholdMs)
	return q.SLICounts(ctx, SLIFilter{
		Range:       model.TimeRange{From: from, To: to},
		Service:     objective.Service,
		Operation:   objective.Operation,
		Environment: objective.Environment,
		Kind:        objective.Kind,
		LadderIndex: index,
	})
}

// SLIBuckets is the burndown's read: the same counts, over time.
func (q *Queries) SLIBuckets(ctx context.Context, objective slo.Objective, from, to time.Time, step time.Duration) ([]slo.Bucket, error) {
	index, _ := slo.LadderIndex(objective.LatencyThresholdMs)
	return q.SLISeries(ctx, SLIFilter{
		Range:       model.TimeRange{From: from, To: to},
		Service:     objective.Service,
		Operation:   objective.Operation,
		Environment: objective.Environment,
		Kind:        objective.Kind,
		LadderIndex: index,
		Step:        step,
	})
}
