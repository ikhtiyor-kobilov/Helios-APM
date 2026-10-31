package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

const (
	// defaultSlowTraces and maxSlowTraces bound the sample the slow-methods
	// panel reads: the slowest twenty are where a method's cost shows, and
	// fifty is already a few hundred thousand spans for a busy batch job.
	defaultSlowTraces = 20
	maxSlowTraces     = 50
)

// callGraphAttributes are the span attributes a call graph reads. The rest of
// span_attrs is left in the table: twenty traces of every attribute is most
// of the read for nothing.
var callGraphAttributes = []string{
	"is_inferred",
	"code.function", "code.function.name", "code.namespace",
	"code.filepath", "code.file.path", "code.lineno", "code.line.number",
	"code.stacktrace",
}

func boundedSlowTraces(k int) int {
	switch {
	case k <= 0:
		return defaultSlowTraces
	case k > maxSlowTraces:
		return maxSlowTraces
	default:
		return k
	}
}

func buildSlowTraceIndexQuery(db string, f model.TransactionDetailFilter) (string, []any) {
	p := &predicates{}
	p.add("start_ts >= ? AND start_ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	having := &predicates{}
	having.add("max(root_service) = ?", f.Service)
	having.add(fmt.Sprintf(transactionNameExpr, "max(root_operation)")+" = ?", f.Name)

	sql := fmt.Sprintf(`SELECT
	trace_id,
	min(start_ts)                 AS started,
	max(end_ts)                   AS ended,
	max(duration_ns)              AS duration_ns,
	sum(span_count)               AS spans,
	sum(error_count)              AS errors,
	groupUniqArrayArray(services) AS services
FROM %s.trace_index%s
GROUP BY trace_id
%s
ORDER BY duration_ns DESC
LIMIT %d`, db, p.where(), having.join("HAVING"), boundedSlowTraces(f.Sample))

	return sql, append(p.args, having.args...)
}

func buildSlowTraceSpansQuery(db string, ids []string, window model.TimeRange) (string, []any) {
	keys := make([]string, len(callGraphAttributes))
	for i, key := range callGraphAttributes {
		keys[i] = "'" + key + "'"
	}
	sql := fmt.Sprintf(`SELECT
	trace_id, span_id, parent_span_id,
	service_name, span_name, toString(span_kind),
	timestamp, duration_ns, toString(status_code),
	mapFilter((k, v) -> k IN (%s), span_attrs),
	arrayMap(x -> lower(hex(x)), link_trace_id),
	arrayMap(x -> lower(hex(x)), link_span_id)
FROM %s.spans
WHERE trace_id IN ?
  AND timestamp >= fromUnixTimestamp64Nano(?)
  AND timestamp <= fromUnixTimestamp64Nano(?)`, strings.Join(keys, ", "), db)

	return sql, []any{ids, window.From.UnixNano(), window.To.UnixNano()}
}

// SlowTraces reads the slowest traces of one transaction, slowest first, each
// with the spans a call graph needs. f.Sample is how many (default 20, at most
// 50). A trace of more than model.MaxSlowTraceSpans spans comes back with its
// summary and no spans: one ten-thousand-span batch would cost more than the
// other nineteen.
func (q *Queries) SlowTraces(ctx context.Context, f model.TransactionDetailFilter) ([]model.Trace, error) {
	sql, args := buildSlowTraceIndexQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query slow traces: %w", err)
	}

	var (
		traces []model.Trace
		ids    []string // FixedString(16) binds from a string, not a byte slice
		window model.TimeRange
	)
	for rows.Next() {
		var (
			t  model.Trace
			id []byte
		)
		if err := rows.Scan(&id, &t.Start, &t.End, &t.DurationNS, &t.SpanCount, &t.ErrorCount, &t.Services); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan slow trace: %w", err)
		}
		copy(t.TraceID[:], id)
		t.RootService, t.RootOperation = f.Service, f.Name
		traces = append(traces, t)
		if t.SpanCount > model.MaxSlowTraceSpans {
			continue
		}
		ids = append(ids, fixedString(id))
		if window.From.IsZero() || t.Start.Before(window.From) {
			window.From = t.Start
		}
		if t.End.After(window.To) {
			window.To = t.End
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return traces, nil
	}

	// The same margin as the transaction breakdown: a trace's spans can start
	// before its index row and finish after it.
	window.From, window.To = window.From.Add(-traceSpanMargin), window.To.Add(traceSpanMargin)
	sql, args = buildSlowTraceSpansQuery(q.db(), ids, window)
	spanRows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query slow trace spans: %w", err)
	}
	defer spanRows.Close()

	index := make(map[model.TraceID]int, len(traces))
	for i := range traces {
		index[traces[i].TraceID] = i
	}
	for spanRows.Next() {
		var (
			s                         model.TraceSpan
			traceID, spanID, parentID []byte
			linkTraces, linkSpans     []string
		)
		if err := spanRows.Scan(&traceID, &spanID, &parentID, &s.Service, &s.Operation, &s.Kind,
			&s.Start, &s.DurationNS, &s.Status, &s.Attributes, &linkTraces, &linkSpans); err != nil {
			return nil, fmt.Errorf("scan slow trace span: %w", err)
		}
		var id model.TraceID
		copy(id[:], traceID)
		i, ok := index[id]
		if !ok {
			continue
		}
		copy(s.SpanID[:], spanID)
		copy(s.ParentSpanID[:], parentID)
		s.Links = parseLinks(linkTraces, linkSpans)
		traces[i].Spans = append(traces[i].Spans, s)
	}
	return traces, spanRows.Err()
}
