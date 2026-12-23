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
	classes, spans, err := scanErrorClasses(rows)
	if err != nil {
		return nil, err
	}
	q.addErrorLogs(ctx, classes, spans, f.Range)
	classes = mergeSpansOfOneFailure(classes)

	// The links are an improvement to a list that is already right. A window
	// this cannot read still has the list.
	if chain, err := q.errorChain(ctx, f); err == nil {
		classes = linkCauses(classes, chain)
	}
	// So are the errors only a log said: a log store that cannot be read
	// leaves the spans' list as it was.
	limit := errorClassLimit(f.Limit)
	if logged, err := q.loggedErrors(ctx, f, limit); err == nil {
		classes = withLoggedErrors(classes, logged, limit)
	}
	q.addErrorTransactions(ctx, classes, f.Range)
	return classes, nil
}

// errorClassLimit is the number of rows a list asks for, defaulted and capped.
func errorClassLimit(n int) int {
	switch {
	case n <= 0:
		return defaultErrorClassLimit
	case n > maxErrorClassLimit:
		return maxErrorClassLimit
	}
	return n
}

// errorRows is the part of a driver result set scanErrorClasses needs.
type errorRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

// scanErrorClasses reads the columns errorClassColumns selects. spans[i] is
// row i's sampled span id, raw, for the log lookup.
func scanErrorClasses(rows errorRows) (classes []model.ErrorClass, spans []string, err error) {
	classes = make([]model.ErrorClass, 0, 32)
	for rows.Next() {
		var (
			class                          model.ErrorClass
			trace, span                    []byte
			codeFile, codeFunction, codeLn string
			sample                         string
			statuses                       []uint16
		)
		if err := rows.Scan(&class.Service, &class.Operation, &class.Type, &class.Message,
			&class.Occurrences, &class.FirstSeen, &class.LastSeen, &trace, &span,
			&class.Stack, &codeFile, &codeFunction, &codeLn, &class.Kind, &sample,
			&statuses, &class.Target, &class.URL, &class.Hosts, &class.Trend, &class.ServiceVersion); err != nil {
			return nil, nil, fmt.Errorf("scan error class: %w", err)
		}
		class.URL = causal.RedactText(class.URL)
		spans = append(spans, string(span))
		copy(class.SampleTrace[:], trace)
		class.Type = causal.ExceptionType(class.Type, sample, class.Stack)
		place := errorPlaceOf(class.Stack, codeFile, codeFunction, codeLn)
		class.Location, class.File, class.Line, class.InLibrary = place.location, place.file, place.line, place.library
		// The shape groups the row and hides what it replaced: which host, which
		// port. One real message answers that, once the secrets are out of it.
		if redacted := causal.RedactText(sample); redacted != class.Message {
			class.SampleMessage = redacted
		}
		for _, status := range statuses {
			class.HTTPStatuses = append(class.HTTPStatuses, int(status))
		}
		class.Advice = playbook.AdviceForSpan(class.Type, class.Message, worstStatus(class))
		if class.Kind != model.KindClient.String() && class.Kind != model.KindProducer.String() {
			class.Target = ""
		}
		class.Plain = playbook.PlainFailure(class.Type, class.Message, class.SampleMessage, class.Target)
		classes = append(classes, class)
	}
	return classes, spans, rows.Err()
}

// worstStatus is the highest HTTP status a row recorded, and only for a row
// with no exception: an exception names the failure better than any status.
func worstStatus(class model.ErrorClass) int {
	if class.Type != "" || class.Stack != "" || len(class.HTTPStatuses) == 0 {
		return 0
	}
	return class.HTTPStatuses[len(class.HTTPStatuses)-1]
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

	limit := errorClassLimit(f.Limit)

	sql := fmt.Sprintf(`SELECT
%s
FROM %s.spans%s
GROUP BY service, operation, type, message
ORDER BY occurrences DESC
LIMIT %d`, errorClassColumns(f.Range), db, p.where(), limit)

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
func errorClassColumns(window model.TimeRange) string {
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
	argMax(span_id, timestamp) AS sample_span,
	argMax(%s, timestamp) AS stack,
	argMax(%s, timestamp) AS code_file,
	argMax(%s, timestamp) AS code_function,
	argMax(%s, timestamp) AS code_line,
	toString(any(span_kind)) AS kind,
	argMax(trimBoth(%s), timestamp) AS sample_message,
	arraySort(arrayFilter(code -> code > 0, groupUniqArray(4)(http_status_code))) AS http_statuses,
	argMax(%s, timestamp) AS target,
	argMaxIf(%s, timestamp, %s != '') AS url,
	%s AS hosts,
	%s AS trend,
	argMax(toString(service_version), timestamp) AS version`, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), exceptionType, errorShapeExpr(message),
		stack, attr("code.file.path", "code.filepath"), attr("code.function.name", "code.function"), attr("code.line.number", "code.lineno"), message, targetExpr,
		urlExpr, urlExpr, hostsExpr, trendExpr(window))
}

// urlExpr is the address a span was about, without its query string or
// fragment: url.full / http.url as hoisted, else the path a server was asked.
const urlExpr = `cutFragment(cutQueryString(multiIf(http_url != '', http_url,
	span_attrs['url.path'] != '', span_attrs['url.path'], span_attrs['http.target'])))`

// hostsExpr is up to three host names a group's rows carried.
const hostsExpr = `groupUniqArrayIf(3)(resource_attrs['host.name'], resource_attrs['host.name'] != '')`

// trendExpr counts a group's rows in model.TrendBuckets equal slices of the
// window. The slice is a whole number of seconds, so the last one can reach
// past the window's end; nothing is read there.
func trendExpr(window model.TimeRange) string {
	from := window.From.Unix()
	span := window.To.Unix() - from
	step := (span + model.TrendBuckets - 1) / model.TrendBuckets
	if step < 1 {
		step = 1
	}
	return fmt.Sprintf("countResample(%d, %d, %d)(toInt64(toUnixTimestamp(timestamp)))", from, from+step*model.TrendBuckets, step)
}

// exceptionEventIndex is the position of a span's first exception event.
const exceptionEventIndex = "arrayFirstIndex(name -> name = 'exception', event_name)"

// errorTypeExpr is the exception type, or for a span with no exception event
// the semantic-convention error.type attribute, which HTTP and RPC
// instrumentations set to the error class they caught (`TimeoutError`,
// `java.net.UnknownHostException`). A number there is the HTTP status, which
// http_statuses already says, and `_OTHER` says nothing.
func errorTypeExpr() string {
	return fmt.Sprintf("if(%[1]s > 0, event_attrs[greatest(%[1]s, 1)]['exception.type'], if(match(span_attrs['error.type'], '^[0-9]*$') OR span_attrs['error.type'] = '_OTHER', '', span_attrs['error.type']))", exceptionEventIndex)
}

// targetExpr is what a client span called: the peer's name or address, its
// port, and the path. Only what the span recorded, nothing filled in.
const targetExpr = `if(` + peerHostExpr + ` = '', '', concat(` + peerHostExpr + `,
	multiIf(span_attrs['server.port'] != '', concat(':', span_attrs['server.port']),
		span_attrs['network.peer.port'] != '', concat(':', span_attrs['network.peer.port']), ''),
	span_attrs['url.path']))`

// peerHostExpr is the called side's name, or its address when it has none.
const peerHostExpr = `multiIf(peer_service != '', peer_service, net_peer_name != '', net_peer_name,
	span_attrs['network.peer.address'] != '', span_attrs['network.peer.address'],
	db_system != '', db_system, messaging_system)`

func errorMessageExpr() string {
	return fmt.Sprintf("if(%[1]s > 0, event_attrs[greatest(%[1]s, 1)]['exception.message'], status_message)", exceptionEventIndex)
}

// errorShapeExpr is shapeExpr plus long hex ids, which a statement does not
// have and an error message does: `ref=c365384de5a1` in every message would make
// a row per request.
func errorShapeExpr(column string) string {
	return fmt.Sprintf(`replaceRegexpAll(%s, '\\b[0-9a-fA-F]{8,}\\b', '?')`, shapeExpr(column))
}
