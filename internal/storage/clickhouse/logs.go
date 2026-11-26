package clickhouse

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	defaultLogLimit = 200
	maxLogLimit     = 2000

	// maxLogPatterns bounds the pattern list. A window whose lines take more
	// shapes than this has a templating problem of its own, and the list is
	// read top-down anyway.
	maxLogPatterns = 200
)

// Logs returns log lines newest first.
//
// Newest first is the order the stream is read in, and it is also what makes
// paging safe: the cursor is a timestamp, so a line inserted while somebody is
// paging appears at the top on the next poll instead of shifting every page
// under them the way an offset would.
func (q *Queries) Logs(ctx context.Context, f model.LogFilter) ([]model.LogLine, error) {
	sql, args := buildLogsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query logs: %w", err)
	}
	defer rows.Close()

	lines := make([]model.LogLine, 0, boundedLogLimit(f.Limit))
	for rows.Next() {
		var (
			line     model.LogLine
			traceID  []byte
			spanID   []byte
			severity uint8
			hash     uint64
		)
		if err := rows.Scan(
			&line.Timestamp, &line.Observed,
			&traceID, &spanID,
			&severity, &line.SeverityText,
			&line.Service, &line.Environment, &line.Scope,
			&line.Body, &hash, &line.Attributes,
		); err != nil {
			return nil, fmt.Errorf("scan log line: %w", err)
		}

		line.Severity = severity
		line.Level = model.Severity(severity).Level()
		line.TraceID = hexOrEmpty(traceID)
		line.SpanID = hexOrEmpty(spanID)
		line.PatternHash = strconv.FormatUint(hash, 10)
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

func buildLogsQuery(db string, f model.LogFilter) (string, []any) {
	p := logPredicates(f)

	// Paging cursors. Only one is ever set: Before walks backwards through
	// history, Since is what live tail asks between polls.
	p.addIf(!f.Before.IsZero(), "timestamp < ?", f.Before)
	p.addIf(!f.Since.IsZero(), "timestamp > ?", f.Since)

	sql := fmt.Sprintf(`SELECT
	timestamp, observed_timestamp,
	trace_id, span_id,
	severity_number, severity_text,
	service_name, deployment_env, scope_name,
	body, pattern_hash, log_attrs
FROM %s.logs%s
ORDER BY timestamp DESC
LIMIT ?`, db, p.where())

	return sql, append(p.args, boundedLogLimit(f.Limit))
}

// logPredicates is the filter every log query shares, so the stream, the
// histogram and a pattern drill-down cannot disagree about what they are
// looking at.
func logPredicates(f model.LogFilter) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.MinSeverity != model.SeverityUnspecified, "severity_number >= ?", uint8(f.MinSeverity))
	// positionCaseInsensitive rather than ILIKE: the tokenbf_v1 index skips
	// granules for either, and this one does not need the pattern escaped.
	p.addIf(f.Search != "", "positionCaseInsensitive(body, ?) > 0", f.Search)
	p.addIf(!f.TraceID.IsZero(), "trace_id = ?", fixedString(f.TraceID.Bytes()))
	p.addIf(!f.SpanID.IsZero(), "span_id = ?", fixedString(f.SpanID.Bytes()))
	p.addIf(f.PatternHash != 0, "pattern_hash = ?", f.PatternHash)
	// Sorted so one filter always produces one query string: an unordered map
	// would give the same request a different SQL text each time, which defeats
	// ClickHouse's query cache and makes a test assert on luck.
	// Either map: a line's resource (host.name, service.instance.id,
	// k8s.pod.name) is kept apart from its own attributes, and a filter on it
	// read log_attrs only and matched nothing, as the trace filter did.
	for _, key := range sortedKeys(f.Attributes) {
		v := f.Attributes[key]
		p.add("(log_attrs[?] = ? OR resource_attrs[?] = ?)", key, v, key, v)
	}
	for _, key := range sortedKeys(f.ExcludeAttributes) {
		v := f.ExcludeAttributes[key]
		p.add("(log_attrs[?] != ? AND resource_attrs[?] != ?)", key, v, key, v)
	}
	// The same function the single search uses, once per word: each is pruned
	// by the body's token index before the scan.
	for _, term := range f.Terms {
		p.add("positionCaseInsensitive(body, ?) > 0", term)
	}
	for _, term := range f.Excludes {
		p.add("positionCaseInsensitive(body, ?) = 0", term)
	}
	p.addScope("service_name", f.AllowedServices)
	return p
}

// LogVolume is the histogram drawn above the stream.
//
// It runs against the same predicates as the stream rather than against a
// rollup: a histogram that counted something other than what the list shows
// would be worse than no histogram, and the window it covers is already bounded
// by the raw table's retention.
func (q *Queries) LogVolume(ctx context.Context, f model.LogFilter, step time.Duration) (model.LogVolume, error) {
	step = boundedStep(step)
	stepSeconds := int64(step.Seconds())

	p := logPredicates(f)

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS bucket,
	count()                                               AS total,
	countIf(severity_number >= ?)                         AS errors,
	countIf(severity_number >= ? AND severity_number < ?) AS warnings
FROM %s.logs%s
GROUP BY bucket
ORDER BY bucket`, q.db(), p.where())

	args := append([]any{stepSeconds, stepSeconds,
		uint8(model.SeverityError), uint8(model.SeverityWarn), uint8(model.SeverityError)}, p.args...)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.LogVolume{}, fmt.Errorf("query log volume: %w", err)
	}
	defer rows.Close()

	volume := model.LogVolume{
		Range:       f.Range,
		StepSeconds: int(step.Seconds()),
		Points:      make([]model.LogVolumePoint, 0, 64),
	}
	for rows.Next() {
		var point model.LogVolumePoint
		if err := rows.Scan(&point.Timestamp, &point.Total, &point.Errors, &point.Warnings); err != nil {
			return model.LogVolume{}, fmt.Errorf("scan log volume point: %w", err)
		}
		volume.Points = append(volume.Points, point)
	}
	return volume, rows.Err()
}

// LogPatterns returns the shapes the window's lines take, busiest first.
//
// It reads the rollup and never the raw table. That is the whole point of
// computing the template at ingest: this question costs a few thousand rows
// instead of every body in the window.
func (q *Queries) LogPatterns(ctx context.Context, f model.LogPatternFilter) ([]model.LogPattern, error) {
	sql, args := buildLogPatternsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query log patterns: %w", err)
	}
	defer rows.Close()

	patterns := make([]model.LogPattern, 0, 16)
	for rows.Next() {
		var (
			pattern  model.LogPattern
			hash     uint64
			severity uint8
		)
		if err := rows.Scan(&hash, &pattern.Template, &pattern.Sample,
			&pattern.Service, &pattern.Environment,
			&pattern.Count, &pattern.Errors, &severity, &pattern.FirstSeen, &pattern.LastSeen); err != nil {
			return nil, fmt.Errorf("scan log pattern: %w", err)
		}
		pattern.Hash = strconv.FormatUint(hash, 10)
		pattern.Level = model.Severity(severity).Level()
		patterns = append(patterns, pattern)
	}
	return patterns, rows.Err()
}

func buildLogPatternsQuery(db string, f model.LogPatternFilter) (string, []any) {
	// A new pattern is one whose first minute in the wider read is inside the
	// range: the lookback is read so its absence can be proven, then the
	// HAVING throws away everything it contained.
	from := f.Range.From.Add(-f.Lookback)
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", from, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	having := &predicates{}
	having.addIf(f.Lookback > 0, "first_seen >= ?", f.Range.From)
	having.addIf(f.MinSeverity != model.SeverityUnspecified, "severity >= ?", uint8(f.MinSeverity))

	sql := fmt.Sprintf(`SELECT
	pattern_hash,
	any(template)      AS template,
	any(sample_body)   AS sample,
	service_name,
	deployment_env,
	sum(lines)         AS lines,
	sum(errors)        AS errors,
	max(max_severity)  AS severity,
	min(ts)            AS first_seen,
	max(ts)            AS last_seen
FROM %s.log_patterns_1m%s
GROUP BY pattern_hash, service_name, deployment_env%s
ORDER BY lines DESC
LIMIT ?`, db, p.where(), having.join("HAVING"))

	limit := f.Limit
	if limit <= 0 || limit > maxLogPatterns {
		limit = maxLogPatterns
	}
	return sql, append(append(p.args, having.args...), limit)
}

// LogPatternSpikes is the lines that existed before the range, written within it
// at many times their rate before. FirstSeen is their first minute in the range.
func (q *Queries) LogPatternSpikes(ctx context.Context, f model.LogPatternSpikeFilter) ([]model.LogPatternSpike, error) {
	sql, args := buildLogSpikesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query log spikes: %w", err)
	}
	defer rows.Close()

	spikes := make([]model.LogPatternSpike, 0, 8)
	for rows.Next() {
		var (
			spike    model.LogPatternSpike
			hash     uint64
			severity uint8
		)
		if err := rows.Scan(&hash, &spike.Template, &spike.Sample, &spike.Service, &spike.Environment,
			&spike.Count, &spike.Errors, &severity, &spike.FirstSeen, &spike.LastSeen, &spike.Before, &spike.Ratio); err != nil {
			return nil, fmt.Errorf("scan log spike: %w", err)
		}
		spike.Hash = strconv.FormatUint(hash, 10)
		spike.Level = model.Severity(severity).Level()
		spikes = append(spikes, spike)
	}
	return spikes, rows.Err()
}

func buildLogSpikesQuery(db string, f model.LogPatternSpikeFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From.Add(-f.Lookback), f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	limit := f.Limit
	if limit <= 0 || limit > maxLogPatterns {
		limit = maxLogPatterns
	}
	// Rates, not counts: the lookback is far longer than an incident's window. The
	// usual rate is over the time the line has existed rather than the whole
	// lookback, or everything a service started writing this morning would look
	// like a spike against the empty hours before it.
	windowMinutes := math.Max(f.Range.To.Sub(f.Range.From).Minutes(), 1)

	from := f.Range.From
	sql := fmt.Sprintf(`SELECT
	pattern_hash,
	any(template)                 AS template,
	any(sample_body)              AS sample,
	service_name,
	deployment_env,
	sumIf(lines, ts >= ?)         AS now_lines,
	sumIf(errors, ts >= ?)        AS now_errors,
	maxIf(max_severity, ts >= ?)  AS now_severity,
	minIf(ts, ts >= ?)            AS first_in_window,
	max(ts)                       AS last_seen,
	sumIf(lines, ts < ?)          AS before_lines,
	(now_lines / ?) / (before_lines / greatest(dateDiff('minute', min(ts), ?), 1)) AS ratio
FROM %s.log_patterns_1m%s
GROUP BY pattern_hash, service_name, deployment_env
HAVING before_lines > 0 AND now_lines >= ? AND now_severity >= ? AND ratio >= ?
ORDER BY now_lines DESC
LIMIT ?`, db, p.where())

	args := []any{from, from, from, from, from, windowMinutes, from}
	args = append(args, p.args...)
	args = append(args, uint64(f.MinLines), uint8(f.MinSeverity), f.MinRatio, limit)
	return sql, args
}

func boundedLogLimit(n int) int {
	switch {
	case n <= 0:
		return defaultLogLimit
	case n > maxLogLimit:
		return maxLogLimit
	default:
		return n
	}
}

// hexOrEmpty renders an identifier, and renders an all-zero one as the empty
// string: a log line with no trace is the common case, and "0000..." in the
// console would read as a trace that exists.
func hexOrEmpty(b []byte) string {
	for _, c := range b {
		if c != 0 {
			return fmt.Sprintf("%x", b)
		}
	}
	return ""
}

// sortedKeys returns a map's keys in a stable order.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
