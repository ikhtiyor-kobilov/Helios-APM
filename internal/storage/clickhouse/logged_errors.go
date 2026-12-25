package clickhouse

import (
	"context"
	"fmt"
	"sort"

	"github.com/sirius-io/sirius/internal/causal"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/playbook"
)

// Errors a service logged, where no span said it failed.
//
// A request can answer 200 and still write `ERROR payment declined` to its
// log; a worker with no trace at all can log nothing else. A classic APM counts
// an ERROR or FATAL line as an error of its own, inside a business transaction
// or outside one, and lists it beside the exceptions. Sirius does the same:
// such a line is a row on the errors page, grouped by service, logger,
// exception type and the line's shape, and named by what the line said.
//
// A line in a trace where the same service has a failed span is not a row of
// its own: it is that failure's account, and the span's row already shows it
// (addErrorLogs). Listed again it would count one failure twice.

// SourceLog marks an error row read from the log alone.
const SourceLog = "log"

// loggedErrors reads the window's ERROR lines that no failed span accounts for.
func (q *Queries) loggedErrors(ctx context.Context, f model.ErrorFilter, limit int) ([]model.ErrorClass, error) {
	sql, args := buildLoggedErrorsQuery(q.db(), f, limit)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query logged errors: %w", err)
	}
	defer rows.Close()

	var classes []model.ErrorClass
	for rows.Next() {
		var (
			class                          model.ErrorClass
			trace                          []byte
			codeFile, codeFunction, codeLn string
			sample                         string
		)
		if err := rows.Scan(&class.Service, &class.Operation, &class.Type, &class.Message,
			&class.Occurrences, &class.FirstSeen, &class.LastSeen, &trace,
			&class.Stack, &codeFile, &codeFunction, &codeLn, &sample, &class.Hosts, &class.Trend, &class.ServiceVersion); err != nil {
			return nil, fmt.Errorf("scan logged error: %w", err)
		}
		classes = append(classes, loggedErrorClass(class, trace, sample, codeFile, codeFunction, codeLn))
	}
	return classes, rows.Err()
}

// loggedErrorClass finishes a row read from the log: where it was thrown, the
// real line with its secrets out, and what kind of failure it says it is.
func loggedErrorClass(class model.ErrorClass, trace []byte, sample, codeFile, codeFunction, codeLine string) model.ErrorClass {
	class.Source = SourceLog
	copy(class.SampleTrace[:], trace)
	class.Type = causal.ExceptionType(class.Type, sample, class.Stack)
	place := errorPlaceOf(class.Stack, codeFile, codeFunction, codeLine)
	class.Location, class.File, class.Line, class.InLibrary = place.location, place.file, place.line, place.library
	if redacted := errorLogText(causal.RedactText(sample)); redacted != class.Message {
		class.SampleMessage = redacted
	}
	text := class.SampleMessage
	if text == "" {
		text = class.Message
	}
	class.Advice = playbook.AdviceForSpan(class.Type, text, 0)
	if class.Advice == playbook.AdviceUnknown || class.Advice == playbook.AdviceNoDetail {
		// What a line no rule names calls for: its own steps, which do not
		// send the reader to a trace or a thrown line it may not have.
		class.Advice = playbook.AdviceLogged
	}
	class.Plain = playbook.PlainFailure(class.Type, class.Message, class.SampleMessage, "")
	return class
}

func buildLoggedErrorsQuery(db string, f model.ErrorFilter, limit int) (string, []any) {
	where, args := loggedErrorsWhere(db, f)
	// The line's first maxErrorLogRunes characters name it; a payload dumped
	// after them would make a row per request.
	body := fmt.Sprintf("trimBoth(substringUTF8(body, 1, %d))", maxErrorLogRunes)
	attr := func(current, deprecated string) string {
		return fmt.Sprintf("if(log_attrs['%[1]s'] != '', log_attrs['%[1]s'], log_attrs['%[2]s'])", current, deprecated)
	}
	sql := fmt.Sprintf(`SELECT
	service_name AS service,
	toString(scope_name) AS operation,
	log_attrs['exception.type'] AS type,
	%s AS message,
	count() AS occurrences,
	min(timestamp) AS first_seen,
	max(timestamp) AS last_seen,
	argMax(trace_id, timestamp) AS sample_trace,
	argMax(log_attrs['exception.stacktrace'], timestamp) AS stack,
	argMax(%s, timestamp) AS code_file,
	argMax(%s, timestamp) AS code_function,
	argMax(%s, timestamp) AS code_line,
	argMax(%s, timestamp) AS sample_message,
	%s AS hosts,
	%s AS trend,
	argMax(toString(service_version), timestamp) AS version
FROM %s.logs%s
GROUP BY service, operation, type, message
ORDER BY occurrences DESC
LIMIT %d`, errorShapeExpr(body), attr("code.file.path", "code.filepath"), attr("code.function.name", "code.function"),
		attr("code.line.number", "code.lineno"), body, hostsExpr, trendExpr(f.Range), db, where, limit)
	return sql, args
}

// loggedErrorsWhere is the filter of the ERROR lines no failed span accounts
// for, shared by the errors list and the exceptions view.
func loggedErrorsWhere(db string, f model.ErrorFilter) (string, []any) {
	p := &predicates{}
	p.add("severity_number >= ?", uint8(model.SeverityError))
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	// The failed spans' own lines are theirs. The span window is wider by the
	// lag a request takes to log its failure, on both sides.
	failed := &predicates{}
	failed.add("status_code = 'error'")
	failed.add("timestamp >= ? AND timestamp < ?", f.Range.From.Add(-errorLogLag), f.Range.To.Add(errorLogLag))
	failed.addIf(f.Service != "", "service_name = ?", f.Service)
	failed.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	failed.addScope("service_name", f.AllowedServices)
	p.add(fmt.Sprintf("(trace_id = toFixedString('', 16) OR (service_name, trace_id) NOT IN (SELECT service_name, trace_id FROM %s.spans%s))", db, failed.where()), failed.args...)
	return p.where(), p.args
}

// withLoggedErrors puts the logged rows among the span rows, most frequent
// first, and keeps the list to its limit.
func withLoggedErrors(classes, logged []model.ErrorClass, limit int) []model.ErrorClass {
	if len(logged) == 0 {
		return classes
	}
	out := append(classes, logged...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Occurrences > out[j].Occurrences })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
