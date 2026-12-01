package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// The queries behind incident engineering.
//
// No new table and no change to any existing one: everything here reads the
// sort keys phase 1, 4, 6 and 7 already built. That is the whole reason this
// layer could be added without touching ingest — the facts were already
// stored, and nothing had asked them these questions.
//
// Every query aggregates in ClickHouse and returns tens of rows. The one
// operation that would be tempting to do in Go — pulling a window of error
// spans out and grouping them here — is exactly the one that does not survive
// a real incident, when the window holds nine million of them.

const (
	// defaultIssueLimit is how many distinct issues a list returns. Thirty is
	// more than anybody reads during an incident and enough that the long tail
	// is visibly a tail.
	defaultIssueLimit = 30
	maxIssueLimit     = 200

	// defaultEventLimit bounds the event projection. An investigation reasons
	// over a sample: the counts come from aggregates, and a thousand events is
	// already more than the causal graph can usefully link.
	defaultEventLimit = 1000
	maxEventLimit     = 5000

	// failingTraceSample is how many failing traces the coverage query
	// inspects. Ten thousand is enough for a share to be stable to a
	// percentage point and small enough to stay a bounded read.
	failingTraceSample = 10000

	// issueTraceSamples is how many trace ids each issue carries. Nobody opens
	// more than a handful, and the real cardinality is reported separately.
	issueTraceSamples = 5

	// maxEventStatement bounds the statement each timeline event carries. An
	// ORM writes several kilobytes per query and a timeline holds hundreds
	// of events; the first kilobyte is what anybody recognises one by.
	maxEventStatement = 1000
)

// dependencyExpr resolves what an outbound span called: peer.service, then the
// database's name, then its engine, then the messaging system, then the peer's
// host. The order is part of an issue's fingerprint, so a test pins it.
const dependencyExpr = `if(span_kind IN ('client', 'producer'),
	if(peer_service != '', peer_service,
	if(db_name != '', db_name,
	if(db_system != '', db_system,
	if(messaging_system != '', messaging_system, net_peer_name)))), '')`

// componentExpr is what an investigation calls the thing a span depended on:
// dependencyExpr, except that a database is named as the map names it —
// peer.service, then its engine, never db.name (peerNameExpr). The engine
// joins events to the topology by this name, and an event on "orders" is a
// component the graph has never heard of when the map drew "postgresql".
// dependencyExpr itself stays as it is, because it is part of an issue's
// fingerprint and changing it would change every database issue's identity.
const componentExpr = `if(span_kind IN ('client', 'producer') AND peer_service = '' AND db_system != '',
	toString(db_system), ` + dependencyExpr + `)`

// endpointExpr is the route template where there is one and the span name
// otherwise. A filled-in path would make every request its own endpoint.
const endpointExpr = `if(http_route != '', http_route, span_name)`

// exceptionEvent is the attributes of the span's first exception event.
//
// OpenTelemetry SDKs record a thrown exception as a span event
// (span.recordException), not as span attributes: of 11,218 failed bugshop
// spans, 10,383 carried the event and none the attribute. So every read below
// takes the event first and the span attribute, which a hand-rolled span may
// set, second. The index is clamped as in errorClassColumns: both branches of
// an if() are evaluated, and event_attrs[0] raises.
const exceptionEvent = `event_attrs[greatest(` + exceptionEventIndex + `, 1)]`

// exceptionAttr is one exception.* attribute, from the event or the span.
func exceptionAttr(key string) string {
	return `if(` + exceptionEventIndex + ` > 0 AND ` + exceptionEvent + `['` + key + `'] != '', ` +
		exceptionEvent + `['` + key + `'], span_attrs['` + key + `'])`
}

// codeAttr is a code.* attribute under its current semantic-convention name,
// or under the deprecated one: agents in the field send either.
func codeAttr(current, deprecated string) string {
	return `if(span_attrs['` + current + `'] != '', span_attrs['` + current + `'], span_attrs['` + deprecated + `'])`
}

// messageExpr is the failure's own words: the exception message where the
// instrumentation reported one, and the framework's status message otherwise.
const messageExpr = `multiIf(` + exceptionEventIndex + ` > 0 AND ` + exceptionEvent + `['exception.message'] != '', ` +
	exceptionEvent + `['exception.message'], span_attrs['exception.message'] != '', span_attrs['exception.message'], status_message)`

// coarseMessageExpr collapses the variable parts of a message enough to keep
// the GROUP BY cardinality bounded.
//
// It is deliberately *coarser* than logs.Pattern rather than an attempt to
// reproduce it. Two messages this merges are always merged by logs.Pattern as
// well — every substitution here erases characters that one also erases — so
// grouping on it and then computing the real fingerprint in Go from one
// representative message per group gives exactly the same answer as
// fingerprinting every row would. Trying to mirror logs.Pattern in SQL would
// mean two implementations of the same ten ordered regexps, and the day they
// diverge is the day issues stop joining to their log lines.
const coarseMessageExpr = `replaceRegexpAll(
	replaceRegexpAll(
		replaceRegexpAll(substring(` + messageExpr + `, 1, 512),
			'[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}', '<uuid>'),
		'\\b[0-9a-fA-F]{16,}\\b', '<hex>'),
	'[0-9]+', '<num>')`

// timeoutExpr is the SQL twin of causal.Classify's timeout case, reduced to
// what an aggregate can check: a 504, or a message that says so.
const timeoutExpr = `(http_status_code = 504
	OR positionCaseInsensitive(` + messageExpr + `, 'timeout') > 0
	OR positionCaseInsensitive(` + messageExpr + `, 'timed out') > 0
	OR positionCaseInsensitive(` + messageExpr + `, 'deadline exceeded') > 0)`

func boundedIssueLimit(n int) int {
	switch {
	case n <= 0:
		return defaultIssueLimit
	case n > maxIssueLimit:
		return maxIssueLimit
	default:
		return n
	}
}

func boundedEventLimit(n int) int {
	switch {
	case n <= 0:
		return defaultEventLimit
	case n > maxEventLimit:
		return maxEventLimit
	default:
		return n
	}
}

// signalPredicates is the narrowing every signal query shares, so the three of
// them cannot be pointed at three different windows.
func signalPredicates(f model.SignalFilter) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Operation != "", "span_name = ?", f.Operation)
	if len(f.Services) > 0 {
		p.addScope("service_name", f.Services)
	}
	p.addScope("service_name", f.AllowedServices)
	return p
}

func buildIssuesQuery(db string, f model.IssueFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("status_code = 'error'")
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.Endpoint != "", endpointExpr+" = ?", f.Endpoint)
	p.addScope("service_name", f.AllowedServices)

	// The limit is a parametric argument rather than a bound one: it is an int
	// this package computed, never caller text.
	// The stack and the line are the most recent ones rather than any(): the
	// line a fix opens should be the one the code throws from now, and a
	// sample that changes between two reads of one window would move it.
	sql := fmt.Sprintf(`SELECT
	service_name,
	deployment_env,
	%s                                              AS exception,
	%s                                              AS dependency,
	http_route,
	intDiv(http_status_code, 100)                   AS status_class,
	%s                                              AS code_file,
	%s                                              AS code_function,
	span_attrs['code.namespace']                    AS code_namespace,
	%s                                              AS shape,
	any(%s)                                         AS sample_message,
	argMax(%s, timestamp)                           AS sample_stack,
	argMax(%s, timestamp)                           AS code_line,
	count()                                         AS occurrences,
	min(timestamp)                                  AS first_seen,
	max(timestamp)                                  AS last_seen,
	uniqExact(trace_id)                             AS trace_count,
	uniqExact(%s)                                   AS endpoint_count,
	groupArraySample(%d)(lower(hex(trace_id)))      AS sample_traces,
	groupUniqArray(%d)(%s)                          AS sample_endpoints
FROM %s.spans%s
GROUP BY service_name, deployment_env, exception, dependency, http_route,
         status_class, code_file, code_function, code_namespace, shape
ORDER BY occurrences DESC
LIMIT %d`,
		exceptionAttr("exception.type"), dependencyExpr,
		codeAttr("code.file.path", "code.filepath"), codeAttr("code.function.name", "code.function"),
		coarseMessageExpr, messageExpr,
		exceptionAttr("exception.stacktrace"), codeAttr("code.line.number", "code.lineno"),
		endpointExpr, issueTraceSamples, issueTraceSamples, endpointExpr,
		db, p.where(), boundedIssueLimit(f.Limit))

	return sql, p.args
}

// Issues groups failing spans into the problems behind them.
//
// The grouping happens twice on purpose: coarsely in SQL, to keep the GROUP BY
// bounded, and exactly in Go, where the real fingerprint is computed from one
// representative message per group and groups that collapse onto the same
// fingerprint are merged. The second pass is over tens of rows.
func (q *Queries) Issues(ctx context.Context, f model.IssueFilter) ([]model.Issue, error) {
	sql, args := buildIssuesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query issues: %w", err)
	}
	defer rows.Close()

	merged := map[string]*model.Issue{}
	order := make([]string, 0, defaultIssueLimit)

	for rows.Next() {
		var (
			service, environment, exception, dependency, route string
			statusClass                                        uint16
			codeFile, codeFunction, codeNamespace              string
			shape, sampleMessage, sampleStack, codeLine        string
			occurrences, traceCount, endpointCount             uint64
			firstSeen, lastSeen                                time.Time
			sampleTraces, sampleEndpoints                      []string
		)
		if err := rows.Scan(&service, &environment, &exception, &dependency, &route,
			&statusClass, &codeFile, &codeFunction, &codeNamespace,
			&shape, &sampleMessage, &sampleStack, &codeLine,
			&occurrences, &firstSeen, &lastSeen, &traceCount, &endpointCount,
			&sampleTraces, &sampleEndpoints); err != nil {
			return nil, fmt.Errorf("scan issue: %w", err)
		}

		exception = causal.ExceptionType(exception, sampleMessage, sampleStack)
		input := causal.FingerprintInput{
			Service:   service,
			Exception: exception,
			Message:   sampleMessage,
			Endpoint:  route,
			// The class is multiplied back out so the Go side sees the same
			// kind of number it would see on a span; Fingerprint reduces it to
			// the class again.
			HTTPStatus: statusClass * 100,
			Dependency: dependency,
			// No Stack: the SQL groups by everything else here, and one stack
			// is sampled per group. An identity that depended on which row
			// was sampled would move between two reads of the same window.
			// The stack still decides where the issue is (errorPlaceOf).
			File:     codeFile,
			Function: codeFunction,
			Class:    codeNamespace,
		}
		fingerprint := causal.Fingerprint(input)
		if fingerprint == "" {
			// Nothing identifying at all. Folding these together under one
			// empty fingerprint would produce a single "everything else" issue
			// that grows without bound, so they are skipped instead.
			continue
		}
		if f.Fingerprint != "" && f.Fingerprint != fingerprint {
			continue
		}

		existing, seen := merged[fingerprint]
		if !seen {
			// The place is read the way the errors page reads it, so an issue
			// and its error row name the same line: the application's own
			// innermost frame, then the span's code.* attributes, then a
			// library frame marked as one. Nothing at all leaves it empty: a
			// route is where the request went, not where the code failed.
			place := errorPlaceOf(sampleStack, codeFile, codeFunction, codeLine)
			// A message that is only the exception's name says nothing more:
			// Python's OpenTelemetry sets the status to "ConnectTimeout: " when
			// httpx raised with no message, and the row read the type twice.
			shown := sampleMessage
			if causal.TypeOnlyMessage(exception, sampleMessage) {
				shown = ""
			}
			issue := &model.Issue{
				Fingerprint: fingerprint,
				Service:     service,
				Environment: environment,
				Exception:   exception,
				Message:     causal.NormalizeMessage(shown),
				Location:    place.location,
				File:        place.file,
				Line:        place.line,
				InLibrary:   place.library,
				Endpoint:    route,
				Dependency:  dependency,
				HTTPStatus:  statusClass * 100,
				FirstSeen:   firstSeen.UTC(),
				LastSeen:    lastSeen.UTC(),
			}
			// The shape groups and hides what it replaced; one real message,
			// secrets out, says which host and port, and the sentence says
			// what the code in it means.
			if redacted := causal.RedactText(shown); redacted != issue.Message {
				issue.SampleMessage = redacted
			}
			issue.Plain = playbook.PlainFailure(exception, issue.Message, issue.SampleMessage, dependency)
			merged[fingerprint] = issue
			order = append(order, fingerprint)
			existing = issue
		}

		existing.OccurrenceCount += occurrences
		existing.TraceCount += traceCount
		existing.EndpointCount += endpointCount
		if firstSeen.Before(existing.FirstSeen) {
			existing.FirstSeen = firstSeen.UTC()
		}
		if lastSeen.After(existing.LastSeen) {
			existing.LastSeen = lastSeen.UTC()
		}
		existing.AffectedTraces = appendCapped(existing.AffectedTraces, sampleTraces, issueTraceSamples)
		existing.AffectedEndpoints = appendCapped(existing.AffectedEndpoints, sampleEndpoints, issueTraceSamples)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate issues: %w", err)
	}

	out := make([]model.Issue, 0, len(order))
	for _, fingerprint := range order {
		out = append(out, *merged[fingerprint])
	}
	// The merge can reorder what SQL sorted, so the count decides again.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].OccurrenceCount != out[j].OccurrenceCount {
			return out[i].OccurrenceCount > out[j].OccurrenceCount
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	q.addIssueLogs(ctx, out, f.Range)
	return out, nil
}

// appendCapped adds values that are not already present, up to a limit.
func appendCapped(existing, incoming []string, limit int) []string {
	seen := make(map[string]struct{}, len(existing))
	for _, v := range existing {
		seen[v] = struct{}{}
	}
	for _, v := range incoming {
		if len(existing) >= limit {
			break
		}
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		existing = append(existing, v)
	}
	return existing
}

func buildFailureEventsQuery(db string, f model.SignalFilter) (string, []any) {
	p := signalPredicates(f)
	// A failure, or a dependency call slow enough to be why its caller failed.
	// The second half is what puts the *cause* on the timeline: a database
	// that got slow without erroring emits no error span at all.
	if f.SlowThresholdNS > 0 {
		p.add("(status_code = 'error' OR (duration_ns >= ? AND "+dependencyExpr+" != ''))", f.SlowThresholdNS)
	} else {
		p.add("status_code = 'error'")
	}

	sql := fmt.Sprintf(`SELECT
	timestamp,
	lower(hex(trace_id))       AS trace_id,
	lower(hex(span_id))        AS span_id,
	lower(hex(parent_span_id)) AS parent_span_id,
	service_name,
	service_version,
	deployment_env,
	span_name,
	http_route,
	toString(span_kind)        AS kind,
	status_code = 'error'      AS is_error,
	%s                         AS message,
	%s                         AS exception,
	http_status_code,
	duration_ns,
	db_system,
	messaging_system,
	%s                         AS dependency,
	%s                         AS component,
	resource_attrs['host.name'] AS host,
	substringUTF8(trimBoth(%s), 1, %d) AS statement
FROM %s.spans%s
ORDER BY timestamp
LIMIT %d`, messageExpr, exceptionAttr("exception.type"), dependencyExpr, componentExpr, shapeExpr("db_statement"), maxEventStatement, db, p.where(), boundedEventLimit(f.Limit))

	return sql, p.args
}

// FailureEvents projects the failing and slow spans of a window into the
// common event vocabulary.
//
// It is a sample, bounded by the limit: the causal graph links events pairwise
// and the counts that matter come from aggregates, so reading every error span
// of a bad afternoon would buy nothing and cost everything.
func (q *Queries) FailureEvents(ctx context.Context, f model.SignalFilter) ([]model.SignalEvent, error) {
	sql, args := buildFailureEventsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query failure events: %w", err)
	}
	defer rows.Close()

	out := make([]model.SignalEvent, 0, 128)
	for rows.Next() {
		var (
			ts                                    time.Time
			traceID, spanID, parentSpanID         string
			service, version, environment         string
			operation, route, kind                string
			isError                               bool
			message, exception                    string
			httpStatus                            uint16
			duration                              uint64
			dbSystem, messagingSystem, dependency string
			component                             string
			host, statement                       string
		)
		if err := rows.Scan(&ts, &traceID, &spanID, &parentSpanID,
			&service, &version, &environment, &operation, &route, &kind,
			&isError, &message, &exception, &httpStatus, &duration,
			&dbSystem, &messagingSystem, &dependency, &component, &host, &statement); err != nil {
			return nil, fmt.Errorf("scan failure event: %w", err)
		}

		facts := causal.SpanFacts{
			Service:         service,
			Environment:     environment,
			Operation:       operation,
			Route:           route,
			Kind:            spanKindOf(kind),
			IsError:         isError,
			StatusMessage:   message,
			Exception:       exception,
			Dependency:      component,
			DBSystem:        dbSystem,
			MessagingSystem: messagingSystem,
			HTTPStatus:      httpStatus,
			DurationNS:      duration,
			SlowThresholdNS: f.SlowThresholdNS,
		}
		// The statement travels in its collapsed shape, the same one the
		// backends page lists, so the two can be joined by eye and no literal
		// a customer typed ever reaches the timeline.
		var attrs map[string]string
		if statement != "" {
			attrs = map[string]string{"db.statement": statement}
		}
		event := causal.EventOf(ts, facts, traceID, spanID, parentSpanID, message, attrs)
		event.ServiceVersion = version
		event.Host = host
		if isError {
			event.Fingerprint = causal.Fingerprint(causal.FingerprintInput{
				Service:    service,
				Exception:  exception,
				Message:    message,
				Endpoint:   facts.Route,
				Dependency: dependency,
				HTTPStatus: httpStatus,
			})
		}
		// The identifier has to be derived after the fingerprint, or two
		// distinct issues at the same instant on the same endpoint collide.
		out = append(out, event.DeriveID())
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate failure events: %w", err)
	}
	return out, nil
}

// spanKindOf maps the stored enum name back to the model's kind.
func spanKindOf(name string) model.Kind {
	for k := model.KindUnspecified; k <= model.KindConsumer; k++ {
		if k.String() == name {
			return k
		}
	}
	return model.KindUnspecified
}

func buildTraceCoverageQuery(db string, f model.SignalFilter) (string, []any) {
	failing := signalPredicates(f)
	failing.add("status_code = 'error'")

	// The second pass is over the same window but *not* the same narrowing:
	// once a trace is known to have failed, every service it touched is
	// relevant, including the ones outside the caller's service filter. The
	// visibility scope is the exception — it still applies, because it is
	// about permission rather than about relevance.
	touched := &predicates{}
	touched.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	touched.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	touched.addScope("service_name", f.AllowedServices)
	touched.add("trace_id IN (SELECT trace_id FROM failing)")

	sql := fmt.Sprintf(`WITH failing AS (
	SELECT DISTINCT trace_id FROM %s.spans%s LIMIT %d
)
SELECT component, uniqExact(trace_id) AS traces
FROM (
	SELECT trace_id, service_name AS component FROM %s.spans%s
	UNION ALL
	SELECT trace_id, %s AS component FROM %s.spans%s
)
WHERE component != ''
GROUP BY component
ORDER BY traces DESC`,
		db, failing.where(), failingTraceSample,
		db, touched.where(),
		dependencyExpr, db, touched.where())

	args := append([]any{}, failing.args...)
	args = append(args, touched.args...)
	args = append(args, touched.args...)
	return sql, args
}

func buildFailingTraceCountQuery(db string, f model.SignalFilter) (string, []any) {
	p := signalPredicates(f)
	p.add("status_code = 'error'")
	return fmt.Sprintf("SELECT uniqExact(trace_id) FROM %s.spans%s", db, p.where()), p.args
}

// FailingTraceCoverage counts how many of the failing traces touched each
// component.
//
// It is the trace-evidence term's only honest input. Inferring it from which
// services happen to appear in a sample of events would reward whichever
// service emits the most spans, which is the gateway, every time.
func (q *Queries) FailingTraceCoverage(ctx context.Context, f model.SignalFilter) (model.TraceCoverage, error) {
	countSQL, countArgs := buildFailingTraceCountQuery(q.db(), f)
	var total uint64
	if err := q.client.Conn.QueryRow(ctx, countSQL, countArgs...).Scan(&total); err != nil {
		return model.TraceCoverage{}, fmt.Errorf("count failing traces: %w", err)
	}

	coverage := model.TraceCoverage{
		FailingTraces: total,
		Counts:        map[string]uint64{},
		Shares:        map[string]float64{},
	}
	if total == 0 {
		return coverage, nil
	}
	// The share's denominator is what the coverage query actually inspected,
	// not the window's total: sampling ten thousand traces out of a million
	// and then dividing by the million would report every component at 1%.
	denominator := total
	if denominator > failingTraceSample {
		denominator = failingTraceSample
	}

	sql, args := buildTraceCoverageQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.TraceCoverage{}, fmt.Errorf("query trace coverage: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			component string
			traces    uint64
		)
		if err := rows.Scan(&component, &traces); err != nil {
			return model.TraceCoverage{}, fmt.Errorf("scan trace coverage: %w", err)
		}
		coverage.Counts[component] = traces
		share := float64(traces) / float64(denominator)
		if share > 1 {
			share = 1
		}
		coverage.Shares[component] = share
	}
	if err := rows.Err(); err != nil {
		return model.TraceCoverage{}, fmt.Errorf("iterate trace coverage: %w", err)
	}
	return coverage, nil
}

func buildSignalCountsQuery(db string, f model.SignalFilter) (string, []any) {
	p := signalPredicates(f)
	sql := fmt.Sprintf(`SELECT
	uniqCombined(trace_id)                                 AS traces,
	countIf(span_kind IN ('server', 'consumer'))           AS requests,
	countIf(status_code = 'error')                         AS errors,
	countIf(status_code = 'error' AND %s)                  AS timeouts,
	uniqExact(service_name)                                AS services,
	uniqExact(%s)                                          AS endpoints,
	countIf(span_kind = 'server' AND http_status_code > 0)    AS http_requests,
	countIf(span_kind = 'server' AND http_status_code >= 500) AS http_5xx
FROM %s.spans%s`, timeoutExpr, endpointExpr, db, p.where())
	return sql, p.args
}

// buildRetryCountsQuery counts the attempts of the outbound calls that failed
// at least once. See SignalCounts.ClientCalls for why only those.
func buildRetryCountsQuery(db string, f model.SignalFilter) (string, []any) {
	p := signalPredicates(f)
	p.add("span_kind IN ('client', 'producer')")
	p.add("db_system = ''")
	sql := fmt.Sprintf(`SELECT sum(attempts), count()
FROM (
	SELECT count() AS attempts, countIf(status_code = 'error') AS failed
	FROM %s.spans%s
	GROUP BY trace_id, service_name, %s
	HAVING failed > 0
)`, db, p.where(), endpointExpr)
	return sql, p.args
}

// SignalCounts are the aggregates a blast radius reports.
//
// uniqCombined rather than uniqExact for traces and requests: an exact
// distinct count over a hundred million trace ids costs more memory than the
// difference is worth, and nobody triages on the last three digits of "81,932
// traces". The service and endpoint counts stay exact, because those are small
// and are read as facts.
func (q *Queries) SignalCounts(ctx context.Context, f model.SignalFilter) (model.SignalCounts, error) {
	sql, args := buildSignalCountsQuery(q.db(), f)

	var counts model.SignalCounts
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(
		&counts.Traces, &counts.Requests, &counts.Errors,
		&counts.Timeouts, &counts.Services, &counts.Endpoints,
		&counts.HTTPRequests, &counts.HTTP5xx); err != nil {
		return model.SignalCounts{}, fmt.Errorf("query signal counts: %w", err)
	}
	retrySQL, retryArgs := buildRetryCountsQuery(q.db(), f)
	if err := q.client.Conn.QueryRow(ctx, retrySQL, retryArgs...).Scan(
		&counts.ClientCalls, &counts.DistinctClientCalls); err != nil {
		return model.SignalCounts{}, fmt.Errorf("query retry counts: %w", err)
	}
	return counts, nil
}

// resourceFamilies are the substrings that make a metric name interesting to
// saturation analysis.
//
// Matching on the name is a heuristic and is documented as one: OTLP's
// semantic conventions name `system.cpu.utilization` and a hand-rolled
// exporter names `app_cpu_pct`, and there is no registry that maps either onto
// "this is CPU". A metric that does not match is simply not considered, which
// costs a term in a score rather than producing a wrong one.
var resourceFamilies = []string{"cpu", "memory", "disk", "filesystem", "pool", "lag", "queue", "connection", "hit", "backends"}

func buildResourceQuery(db string, f model.SignalFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	if len(f.Services) > 0 {
		p.addScope("service_name", f.Services)
	}
	p.addScope("service_name", f.AllowedServices)

	needles := make([]string, len(resourceFamilies))
	for i, family := range resourceFamilies {
		needles[i] = "'" + family + "'"
	}
	p.add("multiSearchAnyCaseInsensitive(metric_name, [" + strings.Join(needles, ", ") + "])")

	// Both ends of the window. Saturation is read from the peak; a hit ratio,
	// whose bad direction is down, is read from the trough. Taking one and
	// deriving the other is not possible, and taking only the peak would
	// report a cache that failed for two minutes as healthy.
	//
	// The state attribute stays in the key because hostmetrics splits CPU and
	// memory into states that partition a total, idle and free among them, and
	// the peak across all of them is the idle series on every quiet host. The
	// container stays because docker_stats' utilisation, core count and
	// throttling counters are a share only when paired within one container.
	// A read-only mount is left out: a squashfs or an ISO is 100% used by
	// construction, and every host with snaps installed read as a full disk.
	//
	// A connection pool splits its count into used and idle too, under
	// db.client.connection.state in the settled conventions and state before
	// them; either is read as the state. Its pool name stays in the key too
	// (db.client.connection.pool.name, pool.name before): two pools folded
	// together divided the small one's count by the large one's maximum.
	//
	// The quartiles are for CPU, which bursts: see resourceRow.
	p.add("attrs['mode'] != 'ro'")
	sql := fmt.Sprintf(`SELECT service_name, resource_attrs['container.id'] AS container, metric_name, unit,
       if(attrs['state'] != '', attrs['state'], attrs['db.client.connection.state']) AS state,
       if(attrs['db.client.connection.pool.name'] != '', attrs['db.client.connection.pool.name'], attrs['pool.name']) AS pool,
       max(value) AS peak, min(value) AS trough, quantiles(0.25, 0.75)(value) AS quartiles
FROM %s.metrics%s
GROUP BY service_name, container, metric_name, unit, state, pool`, db, p.where())
	return sql, p.args
}

// Resources reports the worst utilisation each service reached in the window.
func (q *Queries) Resources(ctx context.Context, f model.SignalFilter) (map[string]model.ResourceSnapshot, error) {
	sql, args := buildResourceQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query resources: %w", err)
	}
	defer rows.Close()

	var read []resourceRow
	for rows.Next() {
		var r resourceRow
		var quartiles []float64
		if err := rows.Scan(&r.service, &r.container, &r.metric, &r.unit, &r.state, &r.pool, &r.peak, &r.trough, &quartiles); err != nil {
			return nil, fmt.Errorf("scan resource: %w", err)
		}
		r.setQuartiles(quartiles)
		read = append(read, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resources: %w", err)
	}
	return snapshotsFrom(read), nil
}

// buildHostQuery reads the Collector's hostmetrics for the window, one row
// set per host.
//
// It is not narrowed to the incident's services. A host carries every
// container on it, and hostmetrics report under a service of their own
// ("infra" in the documented setup), so the services an incident touched say
// nothing about which host rows belong to it. It is narrowed to what the
// caller may see, like every other read.
//
// The host name stands where the service does in the resource query, so the
// rows fold through the same code: idle's complement, the "used" state, no
// read-only mounts.
func buildHostQuery(db string, f model.SignalFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)
	p.add("startsWith(metric_name, 'system.')")
	p.add("attrs['mode'] != 'ro'")

	sql := fmt.Sprintf(`SELECT if(resource_attrs['host.name'] != '', resource_attrs['host.name'], service_name) AS host,
       '' AS container, metric_name, unit, attrs['state'] AS state, '' AS pool,
       max(value) AS peak, min(value) AS trough, quantiles(0.25, 0.75)(value) AS quartiles
FROM %s.metrics%s
GROUP BY host, metric_name, unit, state`, db, p.where())
	return sql, p.args
}

// Hosts reports the worst utilisation each host reached in the window.
func (q *Queries) Hosts(ctx context.Context, f model.SignalFilter) (map[string]model.ResourceSnapshot, error) {
	sql, args := buildHostQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query hosts: %w", err)
	}
	defer rows.Close()

	var read []resourceRow
	for rows.Next() {
		var r resourceRow
		var quartiles []float64
		if err := rows.Scan(&r.service, &r.container, &r.metric, &r.unit, &r.state, &r.pool, &r.peak, &r.trough, &quartiles); err != nil {
			return nil, fmt.Errorf("scan host: %w", err)
		}
		r.setQuartiles(quartiles)
		read = append(read, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate hosts: %w", err)
	}
	return snapshotsFrom(read), nil
}

// resourceRow is one metric's extremes for one service in the window, per
// container and per state where the exporter sends them.
//
// CPU is also read from its quartiles, because CPU bursts. A container that
// idles and spikes to its limit for one 15-second scrape every few minutes has
// the limit as its peak in every window, and a host's per-core idle series has
// its busiest core's busiest scrape as its trough. Neither is the service
// being short of CPU. upper is the level the samples held for a quarter of the
// window from above, lower from below: saturated means at the limit for at
// least that long, the same quarter the throttled share is judged against.
type resourceRow struct {
	service, container, metric, unit, state string
	// pool is the client connection pool's name, empty for anything else.
	pool         string
	peak, trough float64
	upper, lower float64
}

// setQuartiles takes quantiles(0.25, 0.75) as the query returns them. Without
// them the extremes stand in: a burst read as saturation is a worse ranking,
// an idle host read as 100% busy is a wrong one.
func (r *resourceRow) setQuartiles(q []float64) {
	if len(q) == 2 {
		r.lower, r.upper = q[0], q[1]
		return
	}
	r.lower, r.upper = r.trough, r.peak
}

// containerCPU is what docker_stats reports about one container's CPU, which
// only becomes a judgement once the parts are put together.
type containerCPU struct {
	// percent is container.cpu.utilization's upper quartile: a percentage of
	// one core, so 250 is two and a half cores.
	percent float64
	// limit is the quota in cores, reported only when one is set; cores is
	// what the container can see, which is the host's count without a limit.
	limit, cores float64
	// throttled and periods are the window's increase of the two cumulative
	// CFS counters.
	throttled, periods float64
}

// share is the container's CPU as a fraction of what it may use, and false
// when nothing says how many cores that is.
func (c containerCPU) share() (float64, bool) {
	cores := c.limit
	if cores <= 0 {
		cores = c.cores
	}
	if cores <= 0 || c.percent <= 0 {
		return 0, false
	}
	return clampShare(c.percent / 100 / cores), true
}

// snapshotsFrom folds the rows into one snapshot per service.
//
// Most resources arrive as a fraction of their limit. Three exporters do not.
// A PostgreSQL reports connected backends and the connection limit as two
// counts, and their ratio at the peak is its connection utilisation — the
// number "the database ran out of connections" is about. An instrumented
// client pool does the same from the application's side. A Docker container
// reports its CPU as a percentage of one core beside a core count, and its
// throttling as two counters. Each pair is divided here, and a count with no
// limit beside it is left alone rather than divided by a guess.
//
// Containers are paired one at a time and only then folded into their
// service: two replicas with different limits would otherwise divide one's
// utilisation by the other's cores.
func snapshotsFrom(rows []resourceRow) map[string]model.ResourceSnapshot {
	out := map[string]model.ResourceSnapshot{}
	backends := map[string]float64{}
	limits := map[string]float64{}
	type poolKey struct{ service, pool string }
	poolUsed := map[poolKey]float64{}
	poolMax := map[poolKey]float64{}
	type containerKey struct{ service, container string }
	containers := map[containerKey]*containerCPU{}
	container := func(r resourceRow) *containerCPU {
		key := containerKey{r.service, r.container}
		if containers[key] == nil {
			containers[key] = &containerCPU{}
		}
		return containers[key]
	}

	for _, r := range rows {
		snapshot := out[r.service]
		snapshot.Service = r.service
		applyResourceMetric(&snapshot, r)
		out[r.service] = snapshot

		switch strings.ToLower(r.metric) {
		case "postgresql.backends":
			backends[r.service] = maxFloat(backends[r.service], r.peak)
		case "postgresql.connection.max":
			limits[r.service] = maxFloat(limits[r.service], r.peak)
		// An instrumented client pool, under the settled names and the ones
		// before them. Only the used series is load; idle is headroom.
		case "db.client.connection.count", "db.client.connections.usage":
			if r.state == "used" {
				key := poolKey{r.service, r.pool}
				poolUsed[key] = maxFloat(poolUsed[key], r.peak)
			}
		case "db.client.connection.max", "db.client.connections.max":
			key := poolKey{r.service, r.pool}
			poolMax[key] = maxFloat(poolMax[key], r.peak)
		case "db.client.connection.pending_requests", "db.client.connections.pending_requests":
			snapshot := out[r.service]
			snapshot.WaitingConnections = maxFloat(snapshot.WaitingConnections, r.peak)
			out[r.service] = snapshot
		case "container.cpu.utilization":
			c := container(r)
			c.percent = maxFloat(c.percent, r.upper)
		case "container.cpu.limit":
			c := container(r)
			c.limit = maxFloat(c.limit, r.peak)
		case "container.cpu.logical.count":
			c := container(r)
			c.cores = maxFloat(c.cores, r.peak)
		// Cumulative, so the window's share is the ratio of the increases. A
		// restart inside the window resets both counters together, which
		// overstates both increases in roughly the same proportion.
		case "container.cpu.throttling_data.throttled_periods":
			container(r).throttled += increase(r)
		case "container.cpu.throttling_data.periods":
			container(r).periods += increase(r)
		}
	}
	pair := func(used, limits map[string]float64) {
		for service, limit := range limits {
			if n := used[service]; n > 0 && limit > 0 {
				snapshot := out[service]
				snapshot.PoolUtilisation = maxFloat(snapshot.PoolUtilisation, clampShare(n/limit))
				out[service] = snapshot
			}
		}
	}
	pair(backends, limits)
	// Each pool against its own maximum; the service is as full as its
	// fullest pool.
	for key, limit := range poolMax {
		if n := poolUsed[key]; n > 0 && limit > 0 {
			snapshot := out[key.service]
			snapshot.PoolUtilisation = maxFloat(snapshot.PoolUtilisation, clampShare(n/limit))
			out[key.service] = snapshot
		}
	}
	for key, c := range containers {
		snapshot := out[key.service]
		if cpu, ok := c.share(); ok {
			snapshot.CPU = maxFloat(snapshot.CPU, cpu)
		}
		if c.periods >= minThrottlePeriods {
			snapshot.CPUThrottled = maxFloat(snapshot.CPUThrottled, clampShare(c.throttled/c.periods))
		}
		out[key.service] = snapshot
	}
	return out
}

// minThrottlePeriods is how many scheduling periods a container must have run
// in before its throttled share is judged: thirty seconds of runnable time at
// Docker's 100ms period. The kernel counts a period only when the container
// had something to run, so an idle one reports a handful, and 4 throttled of
// 22 — an API waking for one garbage collection, seen on a real host — is a
// share of nothing.
const minThrottlePeriods = 300

// increase is how much a cumulative counter grew across the window.
func increase(r resourceRow) float64 {
	if r.peak > r.trough {
		return r.peak - r.trough
	}
	return 0
}

// applyResourceMetric folds one metric into a snapshot, normalising whatever
// unit the exporter chose onto a fraction of a limit.
//
// An instance emitting percentages and one emitting ratios have to produce the
// same saturation judgement, and read time is the only place that can be
// guaranteed — an exporter cannot be asked to change.
//
// Only a metric that is a fraction is read as one. jvm.memory.used is bytes and
// process.cpu.time is seconds: both match the name families, and folding 5e8
// bytes onto 0..1 made every JVM "out of memory" and every long-lived process
// "CPU saturated", which the ranking then believed.
func applyResourceMetric(snapshot *model.ResourceSnapshot, r resourceRow) {
	name := strings.ToLower(r.metric)
	unit := r.unit
	switch {
	// Each increase is the kernel refusing the container memory at its limit,
	// whatever the percentage read at the scrapes either side of it.
	case name == "container.memory.fails":
		if r.peak > r.trough {
			snapshot.Memory = 1
		}
		return
	// docker_stats' CPU series are paired in snapshotsFrom or are settings:
	// cpu.shares is a scheduling weight of 1024 with unit "1". Its blockio
	// series are operation counts, and "queued" is not a lag.
	case strings.HasPrefix(name, "container.cpu."), strings.HasPrefix(name, "container.blockio."):
		return
	}

	// A series split by state is one part of a total. Only "used" is the
	// pressure, and a CPU's busy share is what idle leaves, taken from idle's
	// lower quartile: user, system, iowait and steal each alone understate it.
	switch r.state {
	case "", "used":
	case "idle":
		if strings.Contains(name, "cpu") && isFraction(name, unit) {
			snapshot.CPU = maxFloat(snapshot.CPU, 1-utilisationShare(name, unit, r.lower))
		}
		return
	default:
		return
	}

	peak, trough := r.peak, r.trough
	fraction := isFraction(name, unit)
	switch {
	// The hit ratio is checked first and taken from the trough: it is the one
	// measurement here that is bad when it is low, and "cache.hit_ratio"
	// contains none of the saturation needles below by accident only.
	case hasMetricWord(name, "hit", "hits"):
		if !fraction {
			return
		}
		ratio := utilisationShare(name, unit, trough)
		if snapshot.CacheHitRatio == 0 || ratio < snapshot.CacheHitRatio {
			snapshot.CacheHitRatio = ratio
		}
	case hasMetricWord(name, "lag", "queue"):
		// Lag is a duration or a message count, not a fraction, and which one it
		// is decides what the number means: 60 messages are not a minute.
		if seconds, ok := lagSeconds(name, unit, peak); ok {
			snapshot.QueueLagSeconds = maxFloat(snapshot.QueueLagSeconds, seconds)
		} else {
			snapshot.QueueLagMessages = maxFloat(snapshot.QueueLagMessages, peak)
		}
	case hasMetricWord(name, "wait", "waiting"):
		snapshot.WaitingConnections = maxFloat(snapshot.WaitingConnections, peak)
	case !fraction:
		return
	case strings.Contains(name, "pool"), strings.Contains(name, "connection"):
		snapshot.PoolUtilisation = maxFloat(snapshot.PoolUtilisation, utilisationShare(name, unit, peak))
	case strings.Contains(name, "cpu"):
		snapshot.CPU = maxFloat(snapshot.CPU, utilisationShare(name, unit, peak))
	case strings.Contains(name, "memory"):
		snapshot.Memory = maxFloat(snapshot.Memory, utilisationShare(name, unit, peak))
	case strings.Contains(name, "disk"), strings.Contains(name, "filesystem"):
		snapshot.Disk = maxFloat(snapshot.Disk, utilisationShare(name, unit, peak))
	}
}

// hasMetricWord reports whether a metric name holds one of these as a whole
// word. A substring is not enough: `feature_flag.count` holds "lag" and
// `white_list` holds "hit", and neither has anything to do with either.
func hasMetricWord(name string, words ...string) bool {
	for _, part := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == '/'
	}) {
		for _, word := range words {
			if part == word {
				return true
			}
		}
	}
	return false
}

// lagSeconds reads a lag as seconds when its unit or name says it is a duration.
// Anything else is a count: that is what a broker's own lag metric reports.
func lagSeconds(name, unit string, v float64) (float64, bool) {
	switch strings.ToLower(unit) {
	case "s", "sec", "second", "seconds":
		return v, true
	case "ms", "millisecond", "milliseconds":
		return v / 1000, true
	}
	if hasMetricWord(name, "seconds") {
		return v, true
	}
	if hasMetricWord(name, "ms", "milliseconds") {
		return v / 1000, true
	}
	return 0, false
}

// utilisationShare normalises one utilisation onto 0..1. A metric whose unit or name
// says percent is a percentage at every value — container.memory.percent
// arrives with unit "1", and 0.9% of the host's memory read as a ratio was
// "90% used". Only a metric that says neither is left to asFraction's guess.
func utilisationShare(name, unit string, v float64) float64 {
	if isPercent(name, unit) {
		return clampShare(v / 100)
	}
	return asFraction(v)
}

// isPercent reports whether a metric declares itself a percentage.
func isPercent(name, unit string) bool {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "%", "percent":
		return true
	}
	return strings.Contains(name, "percent") || strings.HasSuffix(name, "_pct") || strings.HasSuffix(name, ".pct")
}

// absoluteMarkers are name fragments of a quantity rather than a share, for
// the exporters that send no unit at all — Prometheus-style names carry theirs
// in the name.
var absoluteMarkers = []string{"bytes", "byte", "seconds", "_total", ".time", "_time", ".count", "_count", ".used", ".limit", ".committed"}

// isFraction reports whether a metric measures a share of a limit. The unit
// decides when there is one: OTLP's "1" and "%" are shares, and "By", "s" or
// "{connection}" are quantities. With no unit the name has to say.
func isFraction(name, unit string) bool {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "1", "%", "percent", "ratio":
		return true
	case "":
		for _, marker := range absoluteMarkers {
			if strings.Contains(name, marker) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// asFraction normalises a utilisation onto 0..1.
//
// Anything above 1.5 is assumed to be a percentage: a genuine ratio above 1.5
// would mean a resource 150% used, which is a broken exporter either way, and
// reading 94 as 9400% is the more damaging of the two mistakes.
func asFraction(v float64) float64 {
	if v > 1.5 {
		v /= 100
	}
	return clampShare(v)
}

// clampShare bounds a share to 0..1: a broken exporter is still bounded rather
// than propagated.
func clampShare(v float64) float64 {
	if v > 1 {
		return 1
	}
	if v < 0 {
		return 0
	}
	return v
}

func maxFloat(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}
