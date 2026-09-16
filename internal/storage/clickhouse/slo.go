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
	// Subject decides which rollup answers. A service objective is counted
	// from the service's own spans; a transaction objective is counted from
	// the entry points, end to end. Empty means service.
	Subject slo.Subject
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

// sliSource is where an objective's counts come from.
//
// Two rollups answer the same question about different things, and they were
// built for different reasons rather than to be interchangeable: slo_events_1m
// counts a service's own spans, transactions_1m counts root spans. What they
// have in common is the shape — a total, an error count, and the same fixed
// latency ladder — so the two queries differ in their FROM and their column
// names and in nothing else.
type sliSource struct {
	table string
	// service and name are the columns the subject is identified by.
	service string
	name    string
	// total is the column holding the event count.
	total string
	// byKind is true where the table stores a span kind to filter on. A
	// transaction has no span kind to choose: it is the root span, and there
	// is one per trace whatever kind it is.
	byKind bool
}

func sourceFor(f SLIFilter) sliSource {
	if f.Subject.OrDefault() == slo.SubjectTransaction {
		return sliSource{table: "transactions_1m", service: "service", name: "name", total: "calls"}
	}
	return sliSource{table: "slo_events_1m", service: "service_name", name: "span_name", total: "total", byKind: true}
}

// predicatesFor is everything both reads filter on, which is everything except
// the bucketing.
func predicatesFor(f SLIFilter) *predicates {
	source := sourceFor(f)

	p := &predicates{}
	p.add(source.service+" = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(source.byKind, "span_kind = ?", f.spanKind())
	p.addIf(f.Operation != "", source.name+" = ?", f.Operation)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope(source.service, f.Services)
	return p
}

// goodExpression is the SELECT term that counts good events.
//
// For latency it indexes the merged ladder array. ClickHouse arrays are
// 1-based, which is the off-by-one this expression exists to contain: every
// other place in the codebase counts from zero.
func goodExpression(f SLIFilter) string {
	// Both are wrapped, because the two branches have different types —
	// a merged sumForEach element and a difference of sums — and the row is
	// scanned once, into one of them. Without the cast an availability budget
	// fails to compute on every evaluator tick and the objective silently has
	// no number.
	if f.Kind == slo.KindLatency {
		return fmt.Sprintf("toFloat64(sumForEachMerge(fast)[%d])", f.LadderIndex+1)
	}
	return fmt.Sprintf("toFloat64(sum(%s) - sum(errors))", sourceFor(f).total)
}

func buildSLICountsQuery(db string, f SLIFilter) (string, []any) {
	source := sourceFor(f)
	p := predicatesFor(f)

	// The alias may not be the count column's own name: ClickHouse would then
	// read the column inside the good expression as the alias, and refuse the
	// query as an aggregate inside an aggregate.
	sql := fmt.Sprintf(`SELECT
	sum(%s) AS events,
	%s AS good
FROM %s.%s%s`, source.total, goodExpression(f), db, source.table, p.where())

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

	source := sourceFor(f)
	p := predicatesFor(f)

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(%s) AS events,
	%s AS good
FROM %s.%s%s
GROUP BY bucket
ORDER BY bucket`, source.total, goodExpression(f), db, source.table, p.where())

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
		Subject:     objective.Subject,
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
		Subject:     objective.Subject,
		Kind:        objective.Kind,
		LadderIndex: index,
		Step:        step,
	})
}
