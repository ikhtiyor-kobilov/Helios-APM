package clickhouse

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/analysis"
	"github.com/helios-io/helios/internal/model"
)

const (
	defaultExemplars = 3
	maxExemplars     = 10
	// defaultPairLimit bounds the attribute scan. Ranking happens in Go over
	// what comes back, so this is "how many candidates are worth carrying",
	// not "how many rows the operator sees".
	defaultPairLimit = 500
	maxPairLimit     = 5000
)

func boundedExemplars(n int) int {
	switch {
	case n <= 0:
		return defaultExemplars
	case n > maxExemplars:
		return maxExemplars
	default:
		return n
	}
}

// exemplarExpr packs a trace reference into one string so the whole exemplar
// travels through a single aggregate.
//
// The obvious alternative — one groupArraySample per field — samples each
// column independently, and the duration would then belong to a different
// trace than the id beside it.
const exemplarExpr = `concat(hex(trace_id), ':', toString(duration_ns), ':', if(status_code = 'error', '1', '0'))`

// bucketExpr is the SQL twin of analysis.BucketOf. The two are written out
// separately because one runs in ClickHouse and one in Go; the shared test
// asserts a value lands in the band the other computes.
const bucketExpr = `toInt32(floor(log10(greatest(duration_ns, 1)) * 2))`

func buildHeatmapQuery(db string, f model.HeatmapFilter) (string, []any) {
	step := analysis.HeatmapStep(f.Range, f.Step)
	stepSeconds := int64(step.Seconds())
	exemplars := boundedExemplars(f.Exemplars)

	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Operation != "", "span_name = ?", f.Operation)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.OnlyErrors, "status_code = 'error'")
	p.addScope("service_name", f.AllowedServices)

	// The sample size is a parametric argument, which cannot be bound: it is
	// an int this package computed, never caller text.
	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS ts,
	%s AS bucket,
	count() AS matches,
	countIf(status_code = 'error') AS errors,
	groupArraySampleIf(%d)(%s, status_code = 'error') AS error_exemplars,
	groupArraySample(%d)(%s) AS exemplars
FROM %s.spans%s
GROUP BY ts, bucket
ORDER BY ts, bucket`,
		bucketExpr, exemplars, exemplarExpr, exemplars, exemplarExpr, db, p.where())

	return sql, append([]any{stepSeconds, stepSeconds}, p.args...)
}

// Heatmap returns the latency distribution over time with a handful of traces
// behind every cell.
func (q *Queries) Heatmap(ctx context.Context, f model.HeatmapFilter) (model.Heatmap, error) {
	step := analysis.HeatmapStep(f.Range, f.Step)
	sql, args := buildHeatmapQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.Heatmap{}, fmt.Errorf("query heatmap: %w", err)
	}
	defer rows.Close()

	out := model.Heatmap{StepSeconds: int(step.Seconds())}
	for rows.Next() {
		var (
			cell     model.HeatmapCell
			bucket   int32
			errored  []string
			sampled  []string
			matches  uint64
			errCount uint64
			ts       time.Time
		)
		if err := rows.Scan(&ts, &bucket, &matches, &errCount, &errored, &sampled); err != nil {
			return model.Heatmap{}, fmt.Errorf("scan heatmap cell: %w", err)
		}

		cell.TS = ts.UTC()
		cell.Bucket = int(bucket)
		cell.LowNS, cell.HighNS = analysis.BucketBounds(cell.Bucket)
		cell.Count = matches
		cell.Errors = errCount
		cell.Exemplars = mergeExemplars(errored, sampled, boundedExemplars(f.Exemplars))

		if cell.Count > out.MaxCount {
			out.MaxCount = cell.Count
		}
		out.Total += cell.Count
		out.Cells = append(out.Cells, cell)
	}
	if err := rows.Err(); err != nil {
		return model.Heatmap{}, fmt.Errorf("iterate heatmap cells: %w", err)
	}
	return out, nil
}

// parseExemplar reads what exemplarExpr packed.
func parseExemplar(s string) (model.Exemplar, bool) {
	id, rest, ok := strings.Cut(s, ":")
	if !ok || id == "" {
		return model.Exemplar{}, false
	}
	durationText, flag, ok := strings.Cut(rest, ":")
	if !ok || strings.Contains(flag, ":") {
		return model.Exemplar{}, false
	}
	duration, err := strconv.ParseInt(durationText, 10, 64)
	if err != nil {
		return model.Exemplar{}, false
	}
	return model.Exemplar{
		// hex() upper-cases; every trace id the API hands out is lower-case,
		// and a link built from the other one 404s.
		TraceID:    strings.ToLower(id),
		DurationNS: duration,
		Error:      flag == "1",
	}, true
}

// mergeExemplars puts failures first and fills the rest from the uniform
// sample, without listing a trace twice.
func mergeExemplars(errored, sampled []string, limit int) []model.Exemplar {
	seen := make(map[string]struct{}, limit)
	out := make([]model.Exemplar, 0, limit)

	for _, group := range [][]string{errored, sampled} {
		for _, raw := range group {
			if len(out) == limit {
				return out
			}
			ex, ok := parseExemplar(raw)
			if !ok {
				continue
			}
			if _, dup := seen[ex.TraceID]; dup {
				continue
			}
			seen[ex.TraceID] = struct{}{}
			out = append(out, ex)
		}
	}
	return out
}

// --- attribute diffing ------------------------------------------------------

// diffColumns are the hoisted columns worth comparing. service_instance_id and
// service_version are in the list because "one pod" and "the new build" are
// the two answers an operator most wants to be handed.
//
// http_url and db_statement are deliberately absent: both are effectively
// unique per request, so every value would be its own population of one.
var diffColumns = []struct{ label, column string }{
	{"service.name", "service_name"},
	{"service.version", "service_version"},
	{"service.instance.id", "service_instance_id"},
	{"deployment.environment", "deployment_env"},
	{"span.name", "span_name"},
	{"span.status", "toString(status_code)"},
	{"http.method", "http_method"},
	{"http.route", "http_route"},
	{"http.status_code", "toString(http_status_code)"},
	{"rpc.system", "rpc_system"},
	{"rpc.method", "rpc_method"},
	{"db.system", "db_system"},
	{"db.name", "db_name"},
	{"db.operation", "db_operation"},
	{"messaging.system", "messaging_system"},
	{"messaging.operation", "messaging_operation"},
	{"peer.service", "peer_service"},
	{"net.peer.name", "net_peer_name"},
}

func populationPredicates(pop model.SpanPopulation, allowed []string) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", pop.Range.From, pop.Range.To)
	p.addIf(pop.Service != "", "service_name = ?", pop.Service)
	p.addIf(pop.Operation != "", "span_name = ?", pop.Operation)
	p.addIf(pop.Environment != "", "deployment_env = ?", pop.Environment)
	p.addIf(pop.OnlyErrors, "status_code = 'error'")
	// The band is half-open, so a threshold used as both the ceiling of the
	// fast population and the floor of the slow one counts every span once.
	p.addIf(pop.MinDurationNS > 0, "duration_ns >= ?", pop.MinDurationNS)
	p.addIf(pop.MaxDurationNS > 0, "duration_ns < ?", pop.MaxDurationNS)
	p.addScope("service_name", allowed)
	return p
}

func buildAttributeCountsQuery(db string, pop model.SpanPopulation, allowed []string, limit int) (string, []any) {
	p := populationPredicates(pop, allowed)

	pairs := make([]string, 0, len(diffColumns))
	for _, c := range diffColumns {
		pairs = append(pairs, fmt.Sprintf("('%s', toString(%s))", c.label, c.column))
	}

	switch {
	case limit <= 0:
		limit = defaultPairLimit
	case limit > maxPairLimit:
		limit = maxPairLimit
	}

	// Both attribute maps are unrolled beside the hoisted columns in one pass:
	// a second query per map would double the scan of the same rows, and the
	// scan is the whole cost.
	sql := fmt.Sprintf(`SELECT
	pair.1 AS key,
	pair.2 AS value,
	count() AS matches
FROM (
	SELECT arrayJoin(arrayConcat(
		[%s],
		arrayZip(arrayMap(k -> toString(k), mapKeys(span_attrs)), arrayMap(v -> toString(v), mapValues(span_attrs))),
		arrayZip(arrayMap(k -> toString(k), mapKeys(resource_attrs)), arrayMap(v -> toString(v), mapValues(resource_attrs)))
	)) AS pair
	FROM %s.spans%s
)
WHERE value != ''
GROUP BY key, value
ORDER BY matches DESC
LIMIT ?`, strings.Join(pairs, ",\n\t\t "), db, p.where())

	return sql, append(p.args, limit)
}

func buildPopulationTotalQuery(db string, pop model.SpanPopulation, allowed []string) (string, []any) {
	p := populationPredicates(pop, allowed)
	return fmt.Sprintf("SELECT count() FROM %s.spans%s", db, p.where()), p.args
}

// AttributeDiff counts both populations and ranks what separates them.
//
// The counting is SQL and the ranking is Go: the score has to be explained,
// tested and changed, and none of that is true of an expression buried in a
// query string.
func (q *Queries) AttributeDiff(ctx context.Context, f model.AttributeDiffFilter) (model.AttributeDiffResult, error) {
	selection, selectionTotal, err := q.attributeCounts(ctx, f.Selection, f.AllowedServices, f.Limit)
	if err != nil {
		return model.AttributeDiffResult{}, fmt.Errorf("selection: %w", err)
	}
	baseline, baselineTotal, err := q.attributeCounts(ctx, f.Baseline, f.AllowedServices, f.Limit)
	if err != nil {
		return model.AttributeDiffResult{}, fmt.Errorf("baseline: %w", err)
	}

	return model.AttributeDiffResult{
		SelectionTotal: selectionTotal,
		BaselineTotal:  baselineTotal,
		Attributes:     analysis.Rank(selection, baseline, selectionTotal, baselineTotal, f.TopValues, f.Limit),
	}, nil
}

func (q *Queries) attributeCounts(ctx context.Context, pop model.SpanPopulation, allowed []string, limit int) ([]analysis.Count, uint64, error) {
	totalSQL, totalArgs := buildPopulationTotalQuery(q.db(), pop, allowed)
	var total uint64
	if err := q.client.Conn.QueryRow(ctx, totalSQL, totalArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count spans: %w", err)
	}
	if total == 0 {
		// No rows means no shares to compute; the attribute scan would be a
		// full pass over the window for a division by zero.
		return nil, 0, nil
	}

	sql, args := buildAttributeCountsQuery(q.db(), pop, allowed, pairLimitFor(limit))
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("count attributes: %w", err)
	}
	defer rows.Close()

	var out []analysis.Count
	for rows.Next() {
		var c analysis.Count
		if err := rows.Scan(&c.Key, &c.Value, &c.Count); err != nil {
			return nil, 0, fmt.Errorf("scan attribute count: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate attribute counts: %w", err)
	}
	return out, total, nil
}

// pairLimitFor carries more candidates than the caller will see, because
// ranking reorders them: cutting at the requested row count would throw away
// the value that would have come first.
func pairLimitFor(limit int) int {
	if limit <= 0 {
		return defaultPairLimit
	}
	if n := limit * 10; n < maxPairLimit {
		return n
	}
	return maxPairLimit
}
