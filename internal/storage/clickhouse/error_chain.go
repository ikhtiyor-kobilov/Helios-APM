package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// One failure, told once, and the cause before the symptom.
//
// A request that dies on a Redis error fails three spans: the Redis call, the
// endpoint that made it and the gateway in front of that. Listed as they are
// stored, one bug is three rows with three counts, and the most useless of them
// (`gateway GET`, no message at all) is on top because it has the most traffic.
// This file makes the list say what happened: the rows that are the same failure
// become one row, and a row that only reports a failure from further down names it.

const (
	// chainTraceSample is how many failing traces are read to link rows. A link
	// is a proportion, so this many answers it as well as all of them would.
	chainTraceSample = 5000
	// chainSpanLimit bounds the rows that sample can bring back.
	chainSpanLimit = 50000
	// chainMinShare is how much of a row must trace back to one failure before
	// the row is called its symptom. Half: below that it fails for several
	// reasons, and naming one would hide the others.
	chainMinShare = 0.5
)

type errorKey struct{ service, kind, message string }

func keyOf(class model.ErrorClass) errorKey {
	return errorKey{class.Service, class.Type, class.Message}
}

// mergeSpansOfOneFailure folds a client span's row into the endpoint's row that
// recorded the same exception.
//
// The client span is the less useful of the two. Its stack starts inside the
// instrumentation that caught the exception, so it holds no line of the
// application's own code, and the endpoint's stack does. Its name is kept on the
// row, because "this is HGETALL failing" is still worth knowing.
func mergeSpansOfOneFailure(classes []model.ErrorClass) []model.ErrorClass {
	endpoints := map[errorKey][]int{}
	for i, class := range classes {
		if class.Type != "" && class.Kind == model.KindServer.String() {
			endpoints[keyOf(class)] = append(endpoints[keyOf(class)], i)
		}
	}

	out := make([]model.ErrorClass, 0, len(classes))
	absorbed := map[int]bool{}
	for i, class := range classes {
		rows := endpoints[keyOf(class)]
		if class.Type == "" || class.Kind == model.KindServer.String() || len(rows) == 0 {
			continue
		}
		absorbed[i] = true
		for _, row := range rows {
			classes[row].AlsoOn = append(classes[row].AlsoOn, class.Operation)
		}
	}
	for i, class := range classes {
		if !absorbed[i] {
			out = append(out, class)
		}
	}
	return out
}

// errorSpan is one failed span of a sampled trace.
type errorSpan struct {
	trace, span, parent string
	service, operation  string
	kind, message       string
}

// linkCauses names, on each row that only reports a failure from further down,
// the failure it reports, and puts the causes first.
//
// A trace's origin is its deepest failed span that says what went wrong. Depth
// rather than time: an outer span ends after an inner one and can start before
// it, and the parent link is the one thing that says which called which.
func linkCauses(classes []model.ErrorClass, spans []errorSpan) []model.ErrorClass {
	byTrace := map[string][]errorSpan{}
	for _, span := range spans {
		byTrace[span.trace] = append(byTrace[span.trace], span)
	}

	type rowKey struct {
		service, operation string
		key                errorKey
	}
	totals := map[rowKey]int{}
	origins := map[rowKey]map[errorKey]int{}

	for _, trace := range byTrace {
		origin, found := originOf(trace)
		originKey := errorKey{origin.service, origin.kind, origin.message}
		seen := map[rowKey]bool{}
		for _, span := range trace {
			row := rowKey{span.service, span.operation, errorKey{span.service, span.kind, span.message}}
			if seen[row] {
				continue
			}
			seen[row] = true
			totals[row]++
			if found && row.key != originKey {
				if origins[row] == nil {
					origins[row] = map[errorKey]int{}
				}
				origins[row][originKey]++
			}
		}
	}

	byKey := map[errorKey]*model.ErrorClass{}
	for i := range classes {
		key := keyOf(classes[i])
		// The row with the most occurrences speaks for the failure, and that is
		// the first one: they arrive ordered by it.
		if _, taken := byKey[key]; !taken {
			byKey[key] = &classes[i]
		}
	}

	for i := range classes {
		row := rowKey{classes[i].Service, classes[i].Operation, keyOf(classes[i])}
		best, count := errorKey{}, 0
		for key, n := range origins[row] {
			if n > count || (n == count && key.message < best.message) {
				best, count = key, n
			}
		}
		if count == 0 || float64(count)/float64(totals[row]) < chainMinShare {
			continue
		}
		cause := &model.ErrorCause{
			Service: best.service, Type: best.kind, Message: best.message,
			Share: float64(count) / float64(totals[row]),
		}
		if origin := byKey[best]; origin != nil {
			cause.Operation = origin.Operation
			cause.Location, cause.InLibrary = origin.Location, origin.InLibrary
			cause.SampleMessage = origin.SampleMessage
			cause.Plain = origin.Plain
		}
		classes[i].CausedBy = cause
	}

	sort.SliceStable(classes, func(a, b int) bool {
		if (classes[a].CausedBy == nil) != (classes[b].CausedBy == nil) {
			return classes[a].CausedBy == nil
		}
		return classes[a].Occurrences > classes[b].Occurrences
	})
	return classes
}

// originOf picks a trace's deepest failed span that says what went wrong.
func originOf(trace []errorSpan) (errorSpan, bool) {
	byID := make(map[string]errorSpan, len(trace))
	for _, span := range trace {
		byID[span.span] = span
	}
	depth := func(span errorSpan) int {
		n := 0
		for n <= len(trace) {
			parent, ok := byID[span.parent]
			if !ok {
				return n
			}
			span = parent
			n++
		}
		return n
	}

	var best errorSpan
	bestDepth, found := -1, false
	for _, span := range trace {
		if span.kind == "" && span.message == "" {
			continue
		}
		// A named exception beats a bare status message at any depth: a client
		// that reports only "500" knows less than the server behind it.
		better := !found ||
			(span.kind != "" && best.kind == "") ||
			((span.kind != "") == (best.kind != "") && depth(span) > bestDepth)
		if better {
			best, bestDepth, found = span, depth(span), true
		}
	}
	return best, found
}

func buildErrorChainQuery(db string, f model.ErrorFilter) (string, []any) {
	failing := &predicates{}
	failing.add("status_code = 'error'")
	failing.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	failing.addIf(f.Service != "", "service_name = ?", f.Service)
	failing.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	failing.addScope("service_name", f.AllowedServices)

	// Not narrowed by service: a gateway's rows are explained by the service
	// behind it. The scope still applies, because it is about permission.
	spans := &predicates{}
	spans.add("status_code = 'error'")
	spans.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	spans.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	spans.addScope("service_name", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	lower(hex(trace_id)),
	lower(hex(span_id)),
	lower(hex(parent_span_id)),
	service_name,
	%s,
	%s,
	trimBoth(%s)
FROM %s.spans%s AND trace_id IN (SELECT DISTINCT trace_id FROM %s.spans%s LIMIT %d)
LIMIT %d`, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), errorTypeExpr(), errorShapeExpr(errorMessageExpr()),
		db, spans.where(), db, failing.where(), chainTraceSample, chainSpanLimit)

	args := append([]any{}, spans.args...)
	return sql, append(args, failing.args...)
}

// errorChain reads the failed spans of a sample of the window's failing traces.
func (q *Queries) errorChain(ctx context.Context, f model.ErrorFilter) ([]errorSpan, error) {
	sql, args := buildErrorChainQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query error chain: %w", err)
	}
	defer rows.Close()

	spans := make([]errorSpan, 0, 1024)
	for rows.Next() {
		var span errorSpan
		if err := rows.Scan(&span.trace, &span.span, &span.parent, &span.service, &span.operation, &span.kind, &span.message); err != nil {
			return nil, fmt.Errorf("scan error chain: %w", err)
		}
		spans = append(spans, span)
	}
	return spans, rows.Err()
}

// CacheWriters lists where a service writes to a cache and with which command.
//
// It answers the question a WRONGTYPE leaves open: the failing call is a read,
// and what broke it is a write somewhere else, in a request that succeeded. Key
// names do not survive into the statement, which instrumentation sanitises, so
// this names the suspects rather than proving one. That is exactly as far as
// the telemetry goes, and the console says so.
func (q *Queries) CacheWriters(ctx context.Context, f model.CacheWriterFilter) ([]model.CacheWriter, error) {
	sql, args := buildCacheWritersQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query cache writers: %w", err)
	}
	defer rows.Close()

	out := make([]model.CacheWriter, 0, 8)
	for rows.Next() {
		var (
			writer model.CacheWriter
			last   time.Time
		)
		if err := rows.Scan(&writer.Command, &writer.Operation, &writer.Calls, &last); err != nil {
			return nil, fmt.Errorf("scan cache writer: %w", err)
		}
		writer.LastSeen = last.UTC()
		writer.Type = model.CacheWriteType(writer.Command)
		out = append(out, writer)
	}
	return out, rows.Err()
}

func buildCacheWritersQuery(db string, f model.CacheWriterFilter) (string, []any) {
	window := &predicates{}
	window.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	window.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	window.add("service_name = ?", f.Service)

	writes := &predicates{}
	writes.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	writes.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	writes.add("service_name = ?", f.Service)
	writes.add("db_system IN ('redis', 'memcached', 'valkey')")
	writes.addIn("span_name", model.CacheWriteCommands())

	sql := fmt.Sprintf(`SELECT toString(c.span_name) AS command, p.name AS operation, count() AS calls, max(c.timestamp) AS last
FROM (SELECT span_name, parent_span_id, timestamp FROM %s.spans%s) AS c
INNER JOIN (SELECT span_id, %s AS name FROM %s.spans%s) AS p ON c.parent_span_id = p.span_id
GROUP BY command, operation
ORDER BY calls DESC
LIMIT 20`, db, writes.where(), fmt.Sprintf(transactionNameExpr, "toString(span_name)"), db, window.where())

	args := append([]any{}, writes.args...)
	return sql, append(args, window.args...)
}
