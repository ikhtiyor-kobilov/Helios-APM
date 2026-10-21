package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// maxStatementShifts bounds how many statements an investigation compares.
// They are ranked by the time spent in them, and the fiftieth-costliest
// statement in a window is not where an incident is hiding.
const maxStatementShifts = 50

// statementKeys are the columns a statement is identified by on both sides of
// the comparison: the same shape, from the same service, to the same
// database, named as the map names it. The shape is not truncated here — two statements that share their
// first kilobyte are still two statements.
var statementKeys = fmt.Sprintf(`service_name AS service,
	%s AS dependency,
	trimBoth(%s) AS statement`, componentExpr, shapeExpr("db_statement"))

// statementScope is the narrowing both sides share. It is built once per side
// because each binds its own window, and rebuilt rather than copied so the
// arguments cannot be bound to the wrong half.
func statementScope(f model.StatementFilter, window model.TimeRange) *predicates {
	p := &predicates{}
	p.add("span_kind = 'client'")
	p.add("db_system != '' AND db_statement != ''")
	p.add("timestamp >= ? AND timestamp < ?", window.From, window.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIn("service_name", f.Services)
	p.addScope("service_name", f.AllowedServices)
	return p
}

// statementGrades sorts each call into the grades a transaction's calls are
// sorted into, against the statement's own baseline median: a fixed
// millisecond line cannot be right for both a primary-key lookup and a
// monthly report. A failed call is a failure and nothing else, and a
// statement with no baseline is not graded — the LEFT JOIN's p50 is then 0.
var statementGrades = fmt.Sprintf(`countIf(NOT w.is_error AND b.p50 > 0 AND w.duration_ns > %[1]d * b.p50 AND w.duration_ns <= %[2]d * b.p50) AS slow,
	countIf(NOT w.is_error AND b.p50 > 0 AND w.duration_ns > %[2]d * b.p50 AND w.duration_ns <= %[3]d * b.p50) AS very_slow,
	countIf(NOT w.is_error AND b.p50 > 0 AND w.duration_ns > %[3]d * b.p50) AS stalled`,
	model.SlowMultiple, model.VerySlowMultiple, model.StalledMultiple)

func buildStatementShiftsQuery(db string, f model.StatementFilter) (string, []any) {
	base := statementScope(f, f.Baseline)
	window := statementScope(f, f.Range)

	limit := f.Limit
	if limit <= 0 || limit > maxStatementShifts {
		limit = maxStatementShifts
	}

	// The baseline is aggregated first and joined to the window's raw rows,
	// which is what lets the window find its first call that was slow *for
	// this statement* — a threshold that differs per row of the result.
	sql := fmt.Sprintf(`WITH base AS (
	SELECT
		%[1]s,
		count()                          AS calls,
		countIf(status_code = 'error')   AS errors,
		uniqExact(trace_id)              AS traces,
		toUInt64(quantile(0.95)(duration_ns)) AS p95,
		toUInt64(quantile(0.5)(duration_ns)) AS p50
	FROM %[2]s.spans%[3]s
	GROUP BY service, dependency, statement
)
SELECT
	w.service,
	w.dependency,
	any(w.db_system)                        AS db_system,
	w.statement,
	count()                                 AS calls,
	countIf(w.is_error)                     AS errors,
	uniqExact(w.trace_id)                   AS traces,
	toUInt64(quantile(0.95)(w.duration_ns)) AS p95,
	any(b.calls)                            AS baseline_calls,
	any(b.errors)                           AS baseline_errors,
	any(b.traces)                           AS baseline_traces,
	any(b.p95)                              AS baseline_p95,
	min(w.timestamp)                        AS first_at,
	minIf(w.timestamp, b.calls > 0 AND w.duration_ns >= ? * b.p95) AS first_slow_at,
	lower(hex(argMax(w.trace_id, w.duration_ns))) AS sample_trace,
	%[6]s
FROM (
	SELECT
		%[1]s,
		toString(db_system)     AS db_system,
		status_code = 'error'   AS is_error,
		trace_id,
		duration_ns,
		timestamp
	FROM %[2]s.spans%[4]s
) AS w
LEFT JOIN base AS b
	ON w.service = b.service AND w.dependency = b.dependency AND w.statement = b.statement
GROUP BY w.service, w.dependency, w.statement
ORDER BY sum(w.duration_ns) DESC
LIMIT %[5]d`, statementKeys, db, base.where(), window.where(), limit, statementGrades)

	args := make([]any, 0, len(base.args)+len(window.args)+1)
	args = append(args, base.args...)
	args = append(args, f.SlowFactor)
	args = append(args, window.args...)
	return sql, args
}

// StatementShifts reads every database statement made in the window beside
// what the same statement cost in the baseline before it.
//
// It reads spans rather than a rollup, as the backends page does, because no
// rollup keeps statement text.
func (q *Queries) StatementShifts(ctx context.Context, f model.StatementFilter) ([]model.StatementShift, error) {
	sql, args := buildStatementShiftsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query statement shifts: %w", err)
	}
	defer rows.Close()

	out := make([]model.StatementShift, 0, 16)
	for rows.Next() {
		var s model.StatementShift
		if err := rows.Scan(&s.Service, &s.Dependency, &s.DBSystem, &s.Statement,
			&s.Calls, &s.Errors, &s.Traces, &s.P95NS,
			&s.BaselineCalls, &s.BaselineErrors, &s.BaselineTraces, &s.BaselineP95NS,
			&s.FirstAt, &s.FirstSlowAt, &s.SampleTrace,
			&s.Slow, &s.VerySlow, &s.Stalled); err != nil {
			return nil, fmt.Errorf("scan statement shift: %w", err)
		}
		s.FirstAt = s.FirstAt.UTC()
		// minIf over no rows is the epoch, which is "never" said wrongly.
		if s.FirstSlowAt.Unix() <= 0 {
			s.FirstSlowAt = time.Time{}
		} else {
			s.FirstSlowAt = s.FirstSlowAt.UTC()
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate statement shifts: %w", err)
	}
	return out, nil
}
