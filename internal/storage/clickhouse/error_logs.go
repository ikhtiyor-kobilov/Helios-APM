package clickhouse

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// What the request wrote to its log, when its spans said nothing.
//
// A span that failed with no exception and no status message says only that it
// failed. The request has often said more in its own log: "upstream returned
// 502", "payment declined". A line with the same trace and span id is that
// request's own account of it, not a guess, and it is the message the row shows.
//
// When there is no such line the row says why, because each reason has its own
// fix: the service sends no logs, its logs carry no trace id, or the request
// wrote no error.

const (
	// maxErrorLogLines bounds the lines one lookup reads. Each sample is one
	// request, and a request that logged more errors than this is a loop.
	maxErrorLogLines = 2000
	// maxErrorLogRunes is how much of a line is kept. The first sentence of an
	// error is the part that names it; a dumped payload is not.
	maxErrorLogRunes = 500
	// errorLogLag is how long after the window a line still counts: a request
	// logs its failure as it ends, which can be after the span's start.
	errorLogLag = time.Minute
	// issueLogTraces is how many of an issue's sample traces are searched.
	issueLogTraces = 5
)

// errorLogRef is one sampled failure to find a line for. Trace and span are
// raw bytes, the way a FixedString binds; span is empty when not known.
type errorLogRef struct {
	trace, span, service string
}

// errorLogLine is one ERROR line of a sampled trace.
type errorLogLine struct {
	trace, span, service string
	at                   time.Time
	body                 string
}

// needsLog says a row has no message of its own to show.
func needsLog(exception, message string) bool {
	return strings.TrimSpace(exception) == "" && strings.TrimSpace(message) == ""
}

// addErrorLogs fills LogMessage, or Logs, on the rows that recorded no message.
// spans[i] is row i's sampled span id. A read that fails leaves the rows as
// they were: the line improves a row that is already right.
func (q *Queries) addErrorLogs(ctx context.Context, classes []model.ErrorClass, spans []string, window model.TimeRange) {
	var refs []errorLogRef
	var rows []int
	for i := range classes {
		if !needsLog(classes[i].Type, classes[i].Message) {
			continue
		}
		refs = append(refs, errorLogRef{trace: string(classes[i].SampleTrace[:]), span: spans[i], service: classes[i].Service})
		rows = append(rows, i)
	}
	if len(refs) == 0 {
		return
	}
	found, coverage, err := q.errorLogs(ctx, refs, window)
	if err != nil {
		return
	}
	for n, i := range rows {
		class := &classes[i]
		if message := found[n]; message != "" {
			class.LogMessage = message
			// The line is evidence like a message is, and a rule that names
			// what it says is more use than "an error status".
			if advice := playbook.AdviceFor("", message); advice != playbook.AdviceUnknown {
				class.Advice = advice
			}
			if class.Plain == nil {
				class.Plain = logLinePlain(message)
			}
			continue
		}
		class.Logs = coverage[class.Service]
	}
}

// logLinePlain says a log line's network code in words, like an exception's:
// `connect ECONNREFUSED 10.0.3.9:4000` in the log of a request that answered
// 503 is a refused connection to that address. Only what the line names: it
// may be about another call of the request than the one the span made.
func logLinePlain(line string) *model.Phrase {
	return playbook.PlainFailure("", line, "", "")
}

// addSpanFailureLogs is addErrorLogs for one trace's failed spans, so that the
// span panel shows the line, or the reason there is none, that the errors page
// shows for the same span. silent indexes the spans with no message of their
// own. A read that fails leaves them as they were.
func (q *Queries) addSpanFailureLogs(ctx context.Context, trace model.TraceID, spans []model.TraceSpan, silent []int, window model.TimeRange) {
	if len(silent) == 0 {
		return
	}
	refs := make([]errorLogRef, 0, len(silent))
	for _, i := range silent {
		refs = append(refs, errorLogRef{trace: string(trace[:]), span: string(spans[i].SpanID[:]), service: spans[i].Service})
	}
	found, coverage, err := q.errorLogs(ctx, refs, window)
	if err != nil {
		return
	}
	for n, i := range silent {
		failure := spans[i].Failure
		if message := found[n]; message != "" {
			failure.LogMessage = message
			if failure.Plain == nil {
				failure.Plain = logLinePlain(message)
			}
			continue
		}
		failure.Logs = coverage[spans[i].Service]
	}
}

// addIssueLogs is addErrorLogs for issues, which keep sample traces and no span.
// An issue is searched through its first few traces, and the first line found
// speaks for it.
func (q *Queries) addIssueLogs(ctx context.Context, issues []model.Issue, window model.TimeRange) {
	var refs []errorLogRef
	owner := map[int]int{}
	for i := range issues {
		if !needsLog(issues[i].Exception, issues[i].Message) {
			continue
		}
		for n, trace := range issues[i].AffectedTraces {
			if n == issueLogTraces {
				break
			}
			id, err := hex.DecodeString(trace)
			if err != nil || len(id) != 16 {
				continue
			}
			owner[len(refs)] = i
			refs = append(refs, errorLogRef{trace: string(id), service: issues[i].Service})
		}
	}
	if len(refs) == 0 {
		return
	}
	found, coverage, err := q.errorLogs(ctx, refs, window)
	if err != nil {
		return
	}
	for n := range refs {
		issue := &issues[owner[n]]
		if issue.LogMessage == "" && found[n] != "" {
			issue.LogMessage = found[n]
			if issue.Plain == nil {
				issue.Plain = logLinePlain(found[n])
			}
		}
	}
	for i := range issues {
		if needsLog(issues[i].Exception, issues[i].Message) && issues[i].LogMessage == "" {
			issues[i].Logs = coverage[issues[i].Service]
		}
	}
}

// errorLogs finds each ref's line, and for every service that has a ref
// without one, what its logs are like.
func (q *Queries) errorLogs(ctx context.Context, refs []errorLogRef, window model.TimeRange) ([]string, map[string]model.FailureLogs, error) {
	sql, args := buildErrorLogsQuery(q.db(), refs, window)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query error logs: %w", err)
	}
	defer rows.Close()

	var lines []errorLogLine
	for rows.Next() {
		var (
			line        errorLogLine
			trace, span []byte
		)
		if err := rows.Scan(&trace, &span, &line.service, &line.at, &line.body); err != nil {
			return nil, nil, fmt.Errorf("scan error log: %w", err)
		}
		line.trace, line.span = string(trace), string(span)
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	found := make([]string, len(refs))
	var silent []string
	for n, ref := range refs {
		found[n] = pickErrorLog(lines, ref)
		if found[n] == "" {
			silent = append(silent, ref.service)
		}
	}
	if len(silent) == 0 {
		return found, nil, nil
	}
	coverage, err := q.logCoverage(ctx, silent, window)
	if err != nil {
		return found, nil, nil
	}
	return found, coverage, nil
}

func buildErrorLogsQuery(db string, refs []errorLogRef, window model.TimeRange) (string, []any) {
	traces := make([]string, 0, len(refs))
	services := make([]string, 0, len(refs))
	for _, ref := range refs {
		traces = append(traces, ref.trace)
		services = append(services, ref.service)
	}
	sql := fmt.Sprintf(`SELECT trace_id, span_id, service_name, timestamp, body
FROM %s.logs
WHERE timestamp >= ? AND timestamp < ?
  AND trace_id IN ?
  AND service_name IN ?
  AND severity_number >= ?
ORDER BY timestamp
LIMIT %d`, db, maxErrorLogLines)
	return sql, []any{window.From, window.To.Add(errorLogLag), unique(traces), unique(services), uint8(model.SeverityError)}
}

// pickErrorLog is the line that speaks for one failure: one the span itself
// wrote, else one its service wrote in the same trace. The earliest, because
// the first error a request logs is the failure and the later ones are what
// it did about it.
func pickErrorLog(lines []errorLogLine, ref errorLogRef) string {
	var own, trace *errorLogLine
	for i := range lines {
		line := &lines[i]
		if line.trace != ref.trace || line.service != ref.service || strings.TrimSpace(line.body) == "" {
			continue
		}
		if ref.span != "" && line.span == ref.span && (own == nil || line.at.Before(own.at)) {
			own = line
		}
		if trace == nil || line.at.Before(trace.at) {
			trace = line
		}
	}
	switch {
	case own != nil:
		return errorLogText(own.body)
	case trace != nil:
		return errorLogText(trace.body)
	}
	return ""
}

// errorLogText is a line as the row shows it: one line, secrets out, bounded.
func errorLogText(body string) string {
	text := strings.Join(strings.Fields(causal.RedactText(body)), " ")
	if utf8.RuneCountInString(text) <= maxErrorLogRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxErrorLogRunes]) + "…"
}

// LogCoverage says, per service, whether it sent logs in the window and
// whether any of them carried a trace id: why a request has no log line,
// in the one of three ways that each has its own fix.
func (q *Queries) LogCoverage(ctx context.Context, services []string, window model.TimeRange) (map[string]model.FailureLogs, error) {
	return q.logCoverage(ctx, services, window)
}

// logCoverage says, per service, whether it sent logs in the window and
// whether any of them carried a trace id.
func (q *Queries) logCoverage(ctx context.Context, services []string, window model.TimeRange) (map[string]model.FailureLogs, error) {
	sql, args := buildLogCoverageQuery(q.db(), services, window)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query log coverage: %w", err)
	}
	defer rows.Close()

	logged, traced := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var (
			service string
			withID  uint8
		)
		if err := rows.Scan(&service, &withID); err != nil {
			return nil, fmt.Errorf("scan log coverage: %w", err)
		}
		logged[service] = true
		if withID == 1 {
			traced[service] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]model.FailureLogs, len(services))
	for _, service := range services {
		out[service] = coverageOf(logged[service], traced[service])
	}
	return out, nil
}

func coverageOf(logged, traced bool) model.FailureLogs {
	switch {
	case !logged:
		return model.FailureLogsNone
	case !traced:
		return model.FailureLogsUntraced
	}
	return model.FailureLogsNoError
}

// buildLogCoverageQuery asks two yes-or-no questions per service: did it log
// at all, and did any line carry a trace id. Each is a LIMIT 1 over the
// service's part of the sort key, so the answer stops at the first line found
// rather than counting a day of logs on every refresh of the page.
func buildLogCoverageQuery(db string, services []string, window model.TimeRange) (string, []any) {
	var (
		parts []string
		args  []any
	)
	for _, service := range unique(services) {
		for withID := range 2 {
			// A line with no trace context has an all-zero id; toFixedString
			// pads the empty string to exactly that, so both sides are one type.
			traced := ""
			if withID == 1 {
				traced = " AND trace_id != toFixedString('', 16)"
			}
			parts = append(parts, fmt.Sprintf(`SELECT * FROM (SELECT service_name, toUInt8(%d) AS traced FROM %s.logs
	WHERE service_name = ? AND timestamp >= ? AND timestamp < ?%s LIMIT 1)`, withID, db, traced))
			args = append(args, service, window.From, window.To.Add(errorLogLag))
		}
	}
	return strings.Join(parts, "\nUNION ALL\n"), args
}

// unique is values without repeats, sorted so one input is one query text.
func unique(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
