package clickhouse

import (
	"context"
	"fmt"
	"path"
	"strconv"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/logs"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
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
	classes, err := scanErrorClasses(rows)
	if err != nil {
		return nil, err
	}
	classes = mergeSpansOfOneFailure(classes)

	// The links are an improvement to a list that is already right. A window
	// this cannot read still has the list.
	spans, err := q.errorChain(ctx, f)
	if err != nil {
		return classes, nil
	}
	return linkCauses(classes, spans), nil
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
			sample                         string
		)
		if err := rows.Scan(&class.Service, &class.Operation, &class.Type, &class.Message,
			&class.Occurrences, &class.FirstSeen, &class.LastSeen, &trace,
			&class.Stack, &codeFile, &codeFunction, &codeLn, &class.Kind, &sample); err != nil {
			return nil, fmt.Errorf("scan error class: %w", err)
		}
		copy(class.SampleTrace[:], trace)
		class.Type = causal.ExceptionType(class.Type, sample, class.Stack)
		place := errorPlaceOf(class.Stack, codeFile, codeFunction, codeLn)
		class.Location, class.File, class.Line, class.InLibrary = place.location, place.file, place.line, place.library
		// The shape groups the row and hides what it replaced: which host, which
		// port. One real message answers that, once the secrets are out of it.
		if redacted := causal.RedactText(sample); redacted != class.Message {
			class.SampleMessage = redacted
		}
		class.Advice = playbook.AdviceFor(class.Type, class.Message)
		classes = append(classes, class)
	}
	return classes, rows.Err()
}

// errorPlace is where a failure was thrown.
type errorPlace struct {
	location string
	file     string
	line     int
	function string
	library  bool
}

// errorPlaceOf names the line somebody opens first. A frame of the application's
// own code in a parsed stack is preferred to the span's code attributes: the
// attributes say where the span was started, the stack says where the exception
// was thrown, and those are different lines whenever the failure is a call or
// two deep.
//
// A stack made only of a library's frames is the last resort, and it says so.
// That is what a client span's stack is, since it starts inside the
// instrumentation that caught the exception, and a file in site-packages is not
// a line anybody can fix.
func errorPlaceOf(stack, file, function, line string) errorPlace {
	place := errorPlace{file: file, function: function}
	if n, err := strconv.Atoi(line); err == nil {
		place.line = n
	}

	frames := logs.ParseFrames(stack)
	frame, found := logs.Culprit(frames)
	switch {
	case found && frame.App:
		place.file, place.function, place.line = frame.File, frame.Function, frame.Line
	case file != "" || function != "":
		// The span's own attributes are the application's, a library's frame is not.
	case found:
		place.file, place.function, place.line = frame.File, frame.Function, frame.Line
		place.library = true
	}

	where := ""
	if place.file != "" {
		where = path.Base(place.file)
		if place.line > 0 {
			where += ":" + strconv.Itoa(place.line)
		}
	}
	switch {
	case where != "" && place.function != "":
		place.location = where + " · " + place.function
	case where != "":
		place.location = where
	default:
		place.location = place.function
	}
	return place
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
	const first = exceptionEventIndex
	at := fmt.Sprintf("greatest(%s, 1)", first)
	exceptionType := errorTypeExpr()
	message := errorMessageExpr()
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
	argMax(%s, timestamp) AS code_line,
	toString(any(span_kind)) AS kind,
	argMax(trimBoth(%s), timestamp) AS sample_message`, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), exceptionType, errorShapeExpr(message),
		stack, attr("code.file.path", "code.filepath"), attr("code.function.name", "code.function"), attr("code.line.number", "code.lineno"), message)
}

// exceptionEventIndex is the position of a span's first exception event.
const exceptionEventIndex = "arrayFirstIndex(name -> name = 'exception', event_name)"

func errorTypeExpr() string {
	return fmt.Sprintf("if(%[1]s > 0, event_attrs[greatest(%[1]s, 1)]['exception.type'], '')", exceptionEventIndex)
}

func errorMessageExpr() string {
	return fmt.Sprintf("if(%[1]s > 0, event_attrs[greatest(%[1]s, 1)]['exception.message'], status_message)", exceptionEventIndex)
}

// errorShapeExpr is shapeExpr plus long hex ids, which a statement does not
// have and an error message does: `ref=c365384de5a1` in every message would make
// a row per request.
func errorShapeExpr(column string) string {
	return fmt.Sprintf(`replaceRegexpAll(%s, '\\b[0-9a-fA-F]{8,}\\b', '?')`, shapeExpr(column))
}
