package clickhouse

import (
	"context"
	"fmt"
	"path"
	"strconv"

	"github.com/helios-io/helios/internal/logs"
	"github.com/helios-io/helios/internal/model"
)

const (
	defaultErrorClassLimit = 25
	maxErrorClassLimit     = 100
)

// Errors groups a window's failures into the kinds of failure they are.
//
// An error rate says a service is failing; it does not say what the failure
// is, and the distance between those two facts is most of an incident. Four
// hundred timeouts against one database and four hundred null dereferences in
// one handler are the same 2% on a chart and two entirely different
// afternoons.
//
// The read is over spans rather than a rollup, because no rollup keeps an
// exception type — there is no bounded set of them to keep. That ties the
// answer to span retention, which is the same limit the trace list has and the
// same limit the thing being asked about needs: nobody debugs last month's
// stack trace.
func (q *Queries) Errors(ctx context.Context, f model.ErrorFilter) ([]model.ErrorClass, error) {
	sql, args := buildErrorsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query errors: %w", err)
	}
	defer rows.Close()
	return scanErrorClasses(rows)
}

// errorRows is the part of a driver result set scanErrorClasses needs.
type errorRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

// scanErrorClasses reads the columns errorClassColumns selects.
func scanErrorClasses(rows errorRows) ([]model.ErrorClass, error) {
	classes := make([]model.ErrorClass, 0, 32)
	for rows.Next() {
		var (
			class                          model.ErrorClass
			trace                          []byte
			codeFile, codeFunction, codeLn string
		)
		if err := rows.Scan(&class.Service, &class.Operation, &class.Type, &class.Message,
			&class.Occurrences, &class.FirstSeen, &class.LastSeen, &trace,
			&class.Stack, &codeFile, &codeFunction, &codeLn); err != nil {
			return nil, fmt.Errorf("scan error class: %w", err)
		}
		copy(class.SampleTrace[:], trace)
		class.Location = errorLocation(class.Stack, codeFile, codeFunction, codeLn)
		classes = append(classes, class)
	}
	return classes, rows.Err()
}

// errorLocation names the line somebody opens first. A parsed stack is
// preferred to the span's code attributes: the attributes say where the span
// was started, the stack says where the exception was thrown, and those are
// different lines whenever the failure is a call or two deep.
func errorLocation(stack, file, function, line string) string {
	if frame, ok := logs.Culprit(logs.ParseFrames(stack)); ok {
		file, function, line = frame.File, frame.Function, ""
		if frame.Line > 0 {
			line = strconv.Itoa(frame.Line)
		}
	}
	where := ""
	if file != "" {
		where = path.Base(file)
		if line != "" && line != "0" {
			where += ":" + line
		}
	}
	switch {
	case where != "" && function != "":
		return where + " · " + function
	case where != "":
		return where
	}
	return function
}

func buildErrorsQuery(db string, f model.ErrorFilter) (string, []any) {
	p := &predicates{}
	p.add("status_code = 'error'")
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	limit := f.Limit
	switch {
	case limit <= 0:
		limit = defaultErrorClassLimit
	case limit > maxErrorClassLimit:
		limit = maxErrorClassLimit
	}

	sql := fmt.Sprintf(`SELECT
%s
FROM %s.spans%s
GROUP BY service, operation, type, message
ORDER BY occurrences DESC
LIMIT %d`, errorClassColumns(), db, p.where(), limit)

	return sql, p.args
}

// errorClassColumns is the select list one error class is read from, shared by
// the window-wide list and a transaction's own.
//
// The type and message come from the first exception event on the span, where
// there is one. A span can record several — a retry loop, a wrapped cause —
// and the first is the one that happened; the rest are what was done about it.
//
// This is an expression rather than an ARRAY JOIN because the two cases have
// to stay one row. A span that failed with no exception event at all — a
// returned error, a 500 with no throw — is still a failure, and an ARRAY JOIN
// over its empty event array would drop it silently.
//
// The index is clamped to 1 before it is used. ClickHouse arrays are 1-based
// and both branches of an if() are evaluated, so `event_attrs[0]` on a span
// with no exception event raises rather than taking the other branch; an
// out-of-range positive index is simply a default value.
func errorClassColumns() string {
	const first = "arrayFirstIndex(name -> name = 'exception', event_name)"
	at := fmt.Sprintf("greatest(%s, 1)", first)
	exceptionType := fmt.Sprintf("if(%s > 0, event_attrs[%s]['exception.type'], '')", first, at)
	message := fmt.Sprintf(`if(%s > 0, event_attrs[%s]['exception.message'], status_message)`, first, at)
	// OTel SDKs put the stack on the exception event; a hand-rolled span may
	// carry it as a span attribute instead.
	stack := fmt.Sprintf(`if(%s > 0, event_attrs[%s]['exception.stacktrace'], span_attrs['exception.stacktrace'])`, first, at)
	// The current semantic-convention name first, then the deprecated one:
	// agents in the field send either.
	attr := func(current, deprecated string) string {
		return fmt.Sprintf("if(span_attrs['%[1]s'] != '', span_attrs['%[1]s'], span_attrs['%[2]s'])", current, deprecated)
	}

	// The operation is named the way a transaction is: `GET /orders/8412`
	// and `GET /orders/8413` failing the same way are one kind of failure, and
	// keyed by the raw name they would be one row per order.
	return fmt.Sprintf(`	service_name AS service,
	%s AS operation,
	%s AS type,
	trimBoth(%s) AS message,
	count()        AS occurrences,
	min(timestamp) AS first_seen,
	max(timestamp) AS last_seen,
	argMax(trace_id, timestamp) AS sample_trace,
	argMax(%s, timestamp) AS stack,
	argMax(%s, timestamp) AS code_file,
	argMax(%s, timestamp) AS code_function,
	argMax(%s, timestamp) AS code_line`, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), exceptionType, shapeExpr(message),
		stack, attr("code.file.path", "code.filepath"), attr("code.function.name", "code.function"), attr("code.line.number", "code.lineno"))
}
