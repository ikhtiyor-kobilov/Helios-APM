package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

const (
	defaultRequestLimit = 50
	maxRequestLimit     = 500
	maxRequestProblems  = 20

	// requestBaselineWindow is the stretch of an operation's own history its
	// requests are graded against, for the same reason a transaction's is: a
	// week holds a whole working week's shape and ends where the window
	// begins, so the window never grades itself.
	requestBaselineWindow = 7 * 24 * time.Hour
)

// RequestSummary breaks a window's requests down by category, bucket by
// bucket, with the same totals over the window before and the problems behind
// the bad counts.
//
// It reads the spans, not a rollup. A rollup keeps counts under a fixed ladder
// of thresholds, which is enough for a scorecard and not enough to say how
// many requests answered 4xx, which ones hid an exception, or to hand over the
// requests themselves — and the side panel this answers links every number to
// the requests behind it, so the two have to come from the same read.
func (q *Queries) RequestSummary(ctx context.Context, f model.RequestFilter) (model.RequestSummary, error) {
	summary := model.RequestSummary{Range: f.Range, Series: []model.RequestBucket{}, Problems: []model.RequestProblem{}}
	if f.Step > 0 {
		summary.Step = f.Step.String()
	}

	// One scan per window: the buckets and the window's own totals come back
	// together (GROUPING SETS), because quantiles do not add up across
	// buckets and a second scan for them doubled the cost of every panel.
	totals, series, err := q.requestBuckets(ctx, f, f.Range, f.Step)
	if err != nil {
		return model.RequestSummary{}, err
	}
	summary.Totals = totals
	if f.Step > 0 {
		summary.Series = series
	}

	// The comparison window: the window before by default, so "40 slow
	// requests" can be read against "and there were 4".
	offset := f.CompareOffset
	if offset == 0 {
		offset = f.Range.Duration()
	}
	if offset > 0 && f.Range.Duration() > 0 {
		compare := model.TimeRange{From: f.Range.From.Add(-offset), To: f.Range.To.Add(-offset)}
		was, wasSeries, err := q.requestBuckets(ctx, f, compare, f.Step)
		if err != nil {
			return model.RequestSummary{}, err
		}
		summary.Compare = &compare
		if was.Calls > 0 {
			summary.Previous = &was
			if f.Step > 0 {
				summary.PreviousSeries = wasSeries
			}
		}
	}

	if summary.Totals.Errors+summary.Totals.HTTP4xx+summary.Totals.Suspicious > 0 {
		problems, err := q.requestProblems(ctx, f)
		if err != nil {
			return model.RequestSummary{}, err
		}
		summary.Problems = problems
	}
	return summary, nil
}

// Requests lists individual requests of one category, worst first: the
// slowest for the slow grades, the newest for everything else.
func (q *Queries) Requests(ctx context.Context, f model.RequestFilter) ([]model.RequestSample, error) {
	sql, args := buildRequestListQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query requests: %w", err)
	}
	defer rows.Close()

	out := make([]model.RequestSample, 0, requestLimit(f.Limit))
	for rows.Next() {
		var (
			sample model.RequestSample
			id     []byte
		)
		if err := rows.Scan(&id, &sample.Time, &sample.Service, &sample.Operation, &sample.DurationNs,
			&sample.HTTPMethod, &sample.HTTPStatus, &sample.Status, &sample.Message, &sample.Category, &sample.SlowNs,
			&sample.Collected); err != nil {
			return nil, fmt.Errorf("scan request: %w", err)
		}
		copy(sample.TraceID[:], id)
		// Stored before ingest redacted status messages: redacted on read too.
		sample.Message = causal.RedactText(sample.Message)
		if len(sample.Collected) == 0 {
			sample.Collected = nil
		}
		out = append(out, sample)
	}
	return out, rows.Err()
}

// requestBuckets reads one window: its totals, and its buckets when a step
// is given, from one scan.
func (q *Queries) requestBuckets(ctx context.Context, f model.RequestFilter, window model.TimeRange, step time.Duration) (model.RequestBreakdown, []model.RequestBucket, error) {
	sql, args := buildRequestBucketsQuery(q.db(), f, window, step)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.RequestBreakdown{}, nil, fmt.Errorf("query request breakdown: %w", err)
	}
	defer rows.Close()

	var (
		totals model.RequestBreakdown
		out    []model.RequestBucket
	)
	for rows.Next() {
		var (
			b         model.RequestBucket
			quantiles []float64
			total     uint8
		)
		if err := rows.Scan(&total, &b.Time, &b.Calls, &b.Normal, &b.Slow, &b.VerySlow, &b.Stalled, &b.Errors,
			&b.HTTP4xx, &b.HTTP5xx, &b.Suspicious, &b.DurationSumNs, &quantiles); err != nil {
			return model.RequestBreakdown{}, nil, fmt.Errorf("scan request breakdown: %w", err)
		}
		if len(quantiles) == 3 {
			b.P50Ns, b.P95Ns, b.P99Ns = uint64(quantiles[0]), uint64(quantiles[1]), uint64(quantiles[2])
		}
		if total == 1 {
			totals = b.RequestBreakdown
			continue
		}
		if b.Calls > 0 {
			out = append(out, b)
		}
	}
	return totals, out, rows.Err()
}

func (q *Queries) requestProblems(ctx context.Context, f model.RequestFilter) ([]model.RequestProblem, error) {
	sql, args := buildRequestProblemsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query request problems: %w", err)
	}
	defer rows.Close()

	out := []model.RequestProblem{}
	for rows.Next() {
		var (
			p  model.RequestProblem
			id []byte
		)
		if err := rows.Scan(&p.Category, &p.Service, &p.Operation, &p.HTTPStatus, &p.Message, &p.Count, &p.LastSeen, &id); err != nil {
			return nil, fmt.Errorf("scan request problem: %w", err)
		}
		copy(p.SampleTrace[:], id)
		p.Message = causal.RedactText(p.Message)
		p.Plain = playbook.PlainFailure("", p.Message, "", "")
		out = append(out, p)
	}
	return out, rows.Err()
}

func requestLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultRequestLimit
	case limit > maxRequestLimit:
		return maxRequestLimit
	default:
		return limit
	}
}

// buildGradedRequests is the inner read every request query shares: each
// entry span in the window, with its grade worked out against its own
// operation's baseline.
//
// The baseline is the operation's median over the week before the window,
// from the service_ops rollups (whole hours from the hour tier); an operation with no history is graded
// against its median in the window itself, which can still say "a fifth of
// these were slow". Slow, very slow and stalled are three, five and ten times
// that, as for transactions — unless an operator set static thresholds for
// the transaction, which then win.
//
// The two medians are joined rather than looked up per row: there are as many
// operations as there are endpoints, a few hundred at most, and a hash join
// against that is cheaper than anything that reads the rollup per span.
func buildGradedRequests(db string, f model.RequestFilter, window model.TimeRange) (string, []any) {
	medians := func(from, to time.Time) (string, []any) {
		p := &predicates{}
		p.add("ts >= ? AND ts < ?", from, to)
		p.add("span_kind IN ('server', 'consumer')")
		p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
		p.addIn("service_name", f.Services)
		p.addIf(f.Operation != "", "span_name = ?", f.Operation)
		p.addScope("service_name", f.AllowedServices)
		// A week of minutes is the widest read in the request path; the hour
		// tier answers it with a sixtieth of the rows (tiers.go).
		src, srcArgs := tieredSource(db, "service_ops", model.TimeRange{From: from, To: to}, 0)
		return fmt.Sprintf(`SELECT service_name, span_name,
		toUInt64(arrayElement(quantilesTDigestMerge(0.5)(duration_quantiles), 1)) AS median
	FROM %s%s
	GROUP BY service_name, span_name`, src, p.where()), append(srcArgs, p.args...)
	}
	baseSQL, baseArgs := medians(window.From.Add(-requestBaselineWindow), window.From)
	nowSQL, nowArgs := medians(window.From.Truncate(time.Minute), window.To)

	p := &predicates{}
	p.add("s.timestamp >= ? AND s.timestamp < ?", window.From, window.To)
	p.add("s.span_kind IN ('server', 'consumer')")
	p.add("s.span_attrs['next.bubble'] != 'true'")
	p.addIf(f.Entry, "empty(s.parent_span_id)")
	p.addIf(f.Environment != "", "s.deployment_env = ?", f.Environment)
	p.addIn("s.service_name", f.Services)
	p.addIf(f.Operation != "", "s.span_name = ?", f.Operation)
	p.addScope("s.service_name", f.AllowedServices)
	for _, key := range sortedKeys(f.Attributes) {
		p.addSpanAttribute("s.", key, f.Attributes[key])
	}

	// The data collectors' values ride along with each request. The keys come
	// from settings, so they are bound; with none the column is an empty map
	// of the same type, not has([], k), whose array ClickHouse cannot type.
	collected := "CAST(map(), 'Map(String, String)')"
	var collectArgs []any
	if len(f.Collect) > 0 {
		collected = "mapFilter((k, v) -> has(?, k), s.span_attrs)"
		collectArgs = []any{f.Collect}
	}

	// Static thresholds are keyed by the normalized transaction name, the
	// one an operator set them on, so the span's name is normalized the same
	// way before it is looked up.
	staticSlow, staticVerySlow, staticStalled := "toUInt64(0)", "toUInt64(0)", "toUInt64(0)"
	var staticArgs []any
	if len(f.Thresholds) > 0 {
		key := "concat(toString(s.service_name), '|', " + fmt.Sprintf(transactionNameExpr, "toString(s.span_name)") + ")"
		keys := make([]string, len(f.Thresholds))
		lookup := func(pick func(model.TransactionThresholds) uint64) string {
			values := make([]string, len(f.Thresholds))
			for i, t := range f.Thresholds {
				values[i] = fmt.Sprintf("%d", pick(t))
			}
			return fmt.Sprintf("transform(%s, [%s], [%s], toUInt64(0))", key, strings.Join(keys, ", "), strings.Join(values, ", "))
		}
		for i := range keys {
			keys[i] = "?"
		}
		staticSlow = lookup(model.TransactionThresholds.SlowNs)
		staticVerySlow = lookup(model.TransactionThresholds.VerySlowNs)
		staticStalled = lookup(model.TransactionThresholds.StalledNs)
		for range 3 {
			for _, t := range f.Thresholds {
				staticArgs = append(staticArgs, t.Service+"|"+t.Name)
			}
		}
	}

	// `cleared` is a span an error rule took out of the errors. The collector
	// rewrote its status; the HTTP code it cannot, so a 5xx is a failure
	// unless it carries that mark. An exception the rules call expected is not
	// "suspicious" either: that is what expected means.
	sql := fmt.Sprintf(`SELECT
		ts, service, operation, duration, method, http, status, message, trace_id, failed, threw, collected,
		multiIf(failed, 'error',
			stalled_at > 0 AND duration > stalled_at, 'stalled',
			very_slow_at > 0 AND duration > very_slow_at, 'very_slow',
			slow_at > 0 AND duration > slow_at, 'slow',
			'normal') AS grade,
		slow_at
	FROM (
		SELECT
			s.timestamp AS ts,
			toString(s.service_name) AS service,
			toString(s.span_name) AS operation,
			s.duration_ns AS duration,
			toString(s.http_method) AS method,
			s.http_status_code AS http,
			toString(s.status_code) AS status,
			if(empty(s.status_message),
				arrayElement(s.event_attrs, indexOf(s.event_name, 'exception'))['exception.message'],
				s.status_message) AS message,
			s.trace_id AS trace_id,
			mapContains(s.span_attrs, '%[1]s') AS cleared,
			(s.status_code = 'error' OR (s.http_status_code >= 500 AND NOT cleared)) AS failed,
			(has(s.event_name, 'exception') AND NOT cleared) AS threw,
			if(b.median > 0, b.median, c.median) AS baseline,
			%[2]s AS static_slow,
			%[3]s AS static_very_slow,
			%[4]s AS static_stalled,
			if(static_slow > 0, static_slow, baseline * %[5]d) AS slow_at,
			if(static_very_slow > 0, static_very_slow, baseline * %[6]d) AS very_slow_at,
			if(static_stalled > 0, static_stalled, baseline * %[7]d) AS stalled_at,
			%[12]s AS collected
		FROM %[8]s.spans AS s
		LEFT JOIN (%[9]s) AS b ON b.service_name = s.service_name AND b.span_name = s.span_name
		LEFT JOIN (%[10]s) AS c ON c.service_name = s.service_name AND c.span_name = s.span_name%[11]s
	)`,
		model.ErrorRuleAttribute,
		staticSlow, staticVerySlow, staticStalled,
		model.SlowMultiple, model.VerySlowMultiple, model.StalledMultiple,
		db, baseSQL, nowSQL, p.where(), collected)

	// Placeholders are bound in the order they appear in the text: the
	// static lookups come first, then the two joined subqueries, then the
	// span predicates.
	args := append([]any{}, staticArgs...)
	args = append(args, collectArgs...)
	args = append(args, baseArgs...)
	args = append(args, nowArgs...)
	args = append(args, p.args...)
	return sql, args
}

// requestBreakdownColumns counts one set of graded requests.
const requestBreakdownColumns = `count() AS calls,
	countIf(grade = 'normal') AS normal,
	countIf(grade = 'slow') AS slow,
	countIf(grade = 'very_slow') AS very_slow,
	countIf(grade = 'stalled') AS stalled,
	countIf(grade = 'error') AS errors,
	countIf(http >= 400 AND http < 500) AS http_4xx,
	countIf(http >= 500) AS http_5xx,
	countIf(NOT failed AND threw) AS suspicious,
	sum(duration) AS duration_sum,
	quantiles(0.5, 0.95, 0.99)(duration) AS q`

// buildRequestBucketsQuery reads the window's totals as one row marked
// is_total = 1 and, with a step, its buckets beside them — one scan either
// way.
func buildRequestBucketsQuery(db string, f model.RequestFilter, window model.TimeRange, step time.Duration) (string, []any) {
	inner, args := buildGradedRequests(db, f, window)

	if step <= 0 {
		return fmt.Sprintf(`SELECT toUInt8(1) AS is_total, toDateTime(0) AS bucket,
	%s
FROM (%s)`, requestBreakdownColumns, inner), args
	}

	return fmt.Sprintf(`SELECT toUInt8(grouping(bucket)) AS is_total,
	toStartOfInterval(ts, INTERVAL %d SECOND) AS bucket,
	%s
FROM (%s)
GROUP BY GROUPING SETS ((bucket), ())
ORDER BY is_total, bucket`, int64(step/time.Second), requestBreakdownColumns, inner), args
}

func buildRequestProblemsQuery(db string, f model.RequestFilter) (string, []any) {
	inner, args := buildGradedRequests(db, f, f.Range)
	return fmt.Sprintf(`SELECT
	multiIf(http >= 500, '5xx', failed, 'error', http >= 400, '4xx', 'suspicious') AS category,
	service, operation, http,
	substring(message, 1, 240) AS short_message,
	count() AS hits,
	max(ts) AS last_seen,
	any(trace_id) AS sample
FROM (%s)
WHERE failed OR (http >= 400 AND http < 500) OR threw
GROUP BY category, service, operation, http, short_message
ORDER BY hits DESC
LIMIT %d`, inner, maxRequestProblems), args
}

// requestCategoryPredicate is the WHERE that keeps one category.
func requestCategoryPredicate(category string) string {
	switch category {
	case model.RequestHTTP4xx:
		return "http >= 400 AND http < 500"
	case model.RequestHTTP5xx:
		return "http >= 500"
	case model.RequestSuspicious:
		return "NOT failed AND threw"
	case model.RequestNormal, model.RequestSlow, model.RequestVerySlow, model.RequestStalled, model.RequestError:
		return "grade = '" + category + "'"
	default:
		return "1 = 1"
	}
}

func buildRequestListQuery(db string, f model.RequestFilter) (string, []any) {
	inner, args := buildGradedRequests(db, f, f.Range)

	// The slow grades are about how long, so the longest come first; every
	// other category is about what happened, so the newest do.
	order := "ts DESC"
	switch f.Category {
	case model.RequestSlow, model.RequestVerySlow, model.RequestStalled:
		order = "duration DESC"
	}
	return fmt.Sprintf(`SELECT trace_id, ts, service, operation, duration, method, http, status,
	substring(message, 1, 240), grade, slow_at, collected
FROM (%s)
WHERE %s
ORDER BY %s
LIMIT %d`, inner, requestCategoryPredicate(f.Category), order, requestLimit(f.Limit)), args
}
