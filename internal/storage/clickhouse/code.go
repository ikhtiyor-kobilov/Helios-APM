package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/code"
)

// The measurements behind code intelligence.
//
// Phase 20 indexed repositories and scored whatever runtime numbers it was
// handed; this is where those numbers come from. No new table and no change to
// ingest: OpenTelemetry SDKs already put the file, line and function on the
// span, and until now nothing had asked the fact table to group by them.

const (
	// defaultCodeLocationLimit is how many distinct source locations a scan
	// returns. A hot service touches thousands over an hour and the long tail
	// is noise; the console renders a few dozen.
	defaultCodeLocationLimit = 200
	maxCodeLocationLimit     = 2000

	// failingTraceSampleForCode bounds the failed-trace share. The same
	// reasoning as the coverage query beside it: ten thousand traces settle a
	// percentage to within a point, and an unbounded IN over an incident's
	// worth of traces does not finish.
	failingTraceSampleForCode = 10000
)

// The semantic convention was renamed: `code.filepath` / `code.lineno` /
// `code.function` became `code.file.path` / `code.line.number` /
// `code.function.name`. Both spellings are in the wild right now — an SDK a
// year apart from its neighbour emits the other one — so every expression
// reads the old key first and falls back to the new one. Honouring only one
// would silently lose half a fleet's locations, which looks exactly like an
// uninstrumented service.
const (
	codeFileExpr     = `if(span_attrs['code.filepath'] != '', span_attrs['code.filepath'], span_attrs['code.file.path'])`
	codeFunctionExpr = `if(span_attrs['code.function'] != '', span_attrs['code.function'], span_attrs['code.function.name'])`
	codeLineExpr     = `toInt32OrZero(if(span_attrs['code.lineno'] != '', span_attrs['code.lineno'], span_attrs['code.line.number']))`
)

// codeTimeoutExpr is what counts as a timeout without a learned model behind
// it: the status text, the exception type, or a status code that only ever
// means one thing. It is deliberately broad on wording and narrow on codes —
// a false positive here weakens a proof, and a proof that overstates is worse
// than one that says "not enough evidence".
const codeTimeoutExpr = `(positionCaseInsensitive(status_message, 'timeout') > 0
		OR positionCaseInsensitive(status_message, 'deadline') > 0
		OR positionCaseInsensitive(span_attrs['exception.type'], 'timeout') > 0
		OR positionCaseInsensitive(span_attrs['exception.type'], 'deadline') > 0
		OR http_status_code IN (408, 504))`

func boundedCodeLimit(n int) int {
	switch {
	case n <= 0:
		return defaultCodeLocationLimit
	case n > maxCodeLocationLimit:
		return maxCodeLocationLimit
	default:
		return n
	}
}

// codeWindowPredicates is the filter every query here shares.
func codeWindowPredicates(service, environment string, from, to time.Time, allowed []string) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", from, to)
	p.addIf(service != "", "service_name = ?", service)
	p.addIf(environment != "", "deployment_env = ?", environment)
	p.addScope("service_name", allowed)
	return p
}

func buildCodeLocationsQuery(db string, q code.RuntimeQuery) (string, []any) {
	p := codeWindowPredicates(q.Service, q.Environment, q.From, q.To, q.AllowedServices)
	p.add(codeFileExpr + " != ''")

	// Ordered by error count first and total latency second, which is the
	// order the hotspot score itself weights them in: a location that fails is
	// more interesting than one that is merely slow.
	sql := fmt.Sprintf(`SELECT
	%s AS file,
	%s AS line_number,
	%s AS function_name,
	count()                            AS executions,
	countIf(status_code = 'error')     AS errors,
	sum(duration_ns)                   AS latency_ns
FROM %s.spans%s
GROUP BY file, line_number, function_name
ORDER BY errors DESC, latency_ns DESC
LIMIT %d`,
		codeFileExpr, codeLineExpr, codeFunctionExpr, db, p.where(), boundedCodeLimit(q.Limit))

	return sql, p.args
}

// CodeLocations returns the measured behaviour of every source location one
// service executed in a window.
func (q *Queries) CodeLocations(ctx context.Context, query code.RuntimeQuery) ([]code.LocationStats, error) {
	sql, args := buildCodeLocationsQuery(q.db(), query)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query code locations: %w", err)
	}
	defer rows.Close()

	stats := []code.LocationStats{}
	for rows.Next() {
		var (
			file, function      string
			line                int32
			executions, errored uint64
			latency             float64
		)
		if err := rows.Scan(&file, &line, &function, &executions, &errored, &latency); err != nil {
			return nil, fmt.Errorf("scan code location: %w", err)
		}
		stats = append(stats, code.LocationStats{
			File: file, Line: int(line), Function: function,
			Executions: int(executions), Errors: int(errored), LatencyNS: latency,
		})
	}
	return stats, rows.Err()
}

// codeLocationPredicates narrows a query to one location.
//
// The line is optional on purpose: a stack frame that survived a minifier, or
// a mapping that only reached function granularity, still has to be provable,
// and binding line = 0 would match nothing at all.
func codeLocationPredicates(p *predicates, q code.ProofQuery) {
	p.addIf(q.File != "", codeFileExpr+" = ?", q.File)
	p.addIf(q.Line > 0, codeLineExpr+" = ?", int32(q.Line))
	p.addIf(q.Line <= 0 && q.Function != "", codeFunctionExpr+" = ?", q.Function)
}

// joinClauses folds a predicate set into one boolean expression, for the
// places a condition belongs inside an aggregate rather than in WHERE.
func joinClauses(clauses []string) string { return strings.Join(clauses, " AND ") }

func buildCodeProofQuery(db string, q code.ProofQuery) (string, []any) {
	p := codeWindowPredicates(q.Service, q.Environment, q.From, q.To, q.AllowedServices)
	codeLocationPredicates(p, q)

	// The dependency percentile is restricted to outbound spans: at a call
	// site, the client span *is* the dependency's response time, while the
	// enclosing server span would measure this service's own work and make
	// every location look slower than what it calls.
	sql := fmt.Sprintf(`SELECT
	count()                                                                  AS executions,
	countIf(status_code = 'error')                                           AS failures,
	countIf(%s)                                                              AS timeouts,
	quantileIf(0.99)(duration_ns, span_kind IN ('client', 'producer'))       AS dependency_p99_ns,
	any(%s)                                                                  AS function_name
FROM %s.spans%s`,
		codeTimeoutExpr, codeFunctionExpr, db, p.where())

	return sql, p.args
}

// buildCodeTraceShareQuery counts how many of the window's failing traces pass
// through the location.
//
// Two aggregates over one scan rather than two queries: the denominator and
// the numerator have to come from the same sample of traces, or the share can
// exceed one when the sample shifts between reads.
func buildCodeTraceShareQuery(db string, q code.ProofQuery) (string, []any) {
	outer := codeWindowPredicates(q.Service, q.Environment, q.From, q.To, q.AllowedServices)

	inner := codeWindowPredicates(q.Service, q.Environment, q.From, q.To, q.AllowedServices)
	inner.add("status_code = 'error'")

	location := &predicates{}
	codeLocationPredicates(location, q)
	locationExpr := "1 = 1"
	if len(location.clauses) > 0 {
		locationExpr = "(" + joinClauses(location.clauses) + ")"
	}

	sql := fmt.Sprintf(`SELECT
	uniqExact(trace_id)                AS failing_traces,
	uniqExactIf(trace_id, %s)          AS traces_with_location
FROM %s.spans%s AND trace_id IN (
	SELECT DISTINCT trace_id FROM %s.spans%s LIMIT %d
)`,
		locationExpr, db, outer.where(), db, inner.where(), failingTraceSampleForCode)

	// The location arguments bind inside the first aggregate, so they come
	// before the outer window's and the inner sample's, in the order the SQL
	// reads them.
	args := append([]any{}, location.args...)
	args = append(args, outer.args...)
	args = append(args, inner.args...)
	return sql, args
}

// CodeProof measures the case for or against one source location.
func (q *Queries) CodeProof(ctx context.Context, query code.ProofQuery) (code.ProofInput, error) {
	input := code.ProofInput{File: query.File, Line: query.Line, Function: query.Function}

	sql, args := buildCodeProofQuery(q.db(), query)
	row := q.client.Conn.QueryRow(ctx, sql, args...)
	var (
		executions, failures, timeouts uint64
		dependencyP99                  float64
		function                       string
	)
	if err := row.Scan(&executions, &failures, &timeouts, &dependencyP99, &function); err != nil {
		return code.ProofInput{}, fmt.Errorf("scan code proof: %w", err)
	}
	input.Executions, input.Failures, input.Timeouts = int(executions), int(failures), int(timeouts)
	input.DependencyP99MS = dependencyP99 / 1e6
	if input.Function == "" {
		input.Function = function
	}

	shareSQL, shareArgs := buildCodeTraceShareQuery(q.db(), query)
	var failingTraces, tracesWithLocation uint64
	if err := q.client.Conn.QueryRow(ctx, shareSQL, shareArgs...).Scan(&failingTraces, &tracesWithLocation); err != nil {
		return code.ProofInput{}, fmt.Errorf("scan code trace share: %w", err)
	}
	if failingTraces > 0 {
		input.FailedTraceShare = float64(tracesWithLocation) / float64(failingTraces)
	}
	return input, nil
}
