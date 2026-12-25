package clickhouse

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

const (
	defaultMetricSeriesLimit = 200
	maxMetricSeriesLimit     = 1000

	// defaultMaxSeries bounds how many lines one chart may draw. A metric with
	// a runaway attribute would otherwise return thousands of them and take the
	// browser down with it.
	defaultMaxSeries = 20
	maxMaxSeries     = 100

	// maxMetricRows is the last line of defence on a chart query: even a
	// grouping that explodes cannot pull more than this through the API.
	maxMetricRows = 200000
)

// attributeKey is what may be used as a grouping key or an exact-match filter.
//
// Keys are interpolated into the SQL rather than bound, because a map subscript
// is part of the expression and not a value. That makes this pattern the only
// thing standing between an attribute name and the query, so it is deliberately
// narrower than OTLP allows: every real semantic-convention key fits it, and
// anything that does not is refused rather than escaped.
var attributeKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.\-/]{0,127}$`)

// MetricNames lists the metrics that reported inside the window, for the picker.
func (q *Queries) MetricNames(ctx context.Context, f model.MetricSeriesFilter) ([]string, error) {
	p := &predicates{}
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Search != "", "positionCaseInsensitive(metric_name, ?) > 0", f.Search)
	p.addScope("service_name", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT metric_name
FROM %s.metric_series FINAL%s
GROUP BY metric_name
ORDER BY metric_name
LIMIT ?`, q.db(), p.where())

	rows, err := q.client.Conn.Query(ctx, sql, append(p.args, boundedSeriesLimit(f.Limit))...)
	if err != nil {
		return nil, fmt.Errorf("query metric names: %w", err)
	}
	defer rows.Close()

	names := make([]string, 0, 64)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan metric name: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// MetricSeries lists the series of a metric, which is how the picker offers the
// attribute values a chart can be broken down by.
//
// FINAL is affordable here and nowhere else in SIRIUS: the catalogue holds one
// row per series rather than one per point, so collapsing its duplicates at
// read time costs a merge over thousands of rows and not over billions.
func (q *Queries) MetricSeries(ctx context.Context, f model.MetricSeriesFilter) ([]model.MetricSeriesInfo, error) {
	p := &predicates{}
	p.addIf(f.Name != "", "metric_name = ?", f.Name)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Search != "", "positionCaseInsensitive(metric_name, ?) > 0", f.Search)
	p.addScope("service_name", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	metric_name, service_name, deployment_env, unit, toString(kind), description, attrs, last_seen
FROM %s.metric_series FINAL%s
ORDER BY metric_name, last_seen DESC
LIMIT ?`, q.db(), p.where())

	rows, err := q.client.Conn.Query(ctx, sql, append(p.args, boundedSeriesLimit(f.Limit))...)
	if err != nil {
		return nil, fmt.Errorf("query metric series: %w", err)
	}
	defer rows.Close()

	series := make([]model.MetricSeriesInfo, 0, 64)
	for rows.Next() {
		var info model.MetricSeriesInfo
		if err := rows.Scan(&info.Name, &info.Service, &info.Environment, &info.Unit,
			&info.Kind, &info.Description, &info.Attributes, &info.LastSeen); err != nil {
			return nil, fmt.Errorf("scan metric series: %w", err)
		}
		series = append(series, info)
	}
	return distinctSeries(series), rows.Err()
}

// distinctSeries keeps the newest of the rows a reader cannot tell apart. A series
// is stored per set of resource attributes too, so one that restarted with a new
// instance id comes back twice with the same name and labels, and those are all
// this list shows. They arrive newest first within a metric.
func distinctSeries(series []model.MetricSeriesInfo) []model.MetricSeriesInfo {
	seen := make(map[string]struct{}, len(series))
	kept := series[:0]
	for _, info := range series {
		names := make([]string, 0, len(info.Attributes))
		for name := range info.Attributes {
			names = append(names, name)
		}
		sort.Strings(names)
		var key strings.Builder
		key.WriteString(info.Name + "\x00" + info.Service + "\x00" + info.Environment)
		for _, name := range names {
			key.WriteString("\x00" + name + "\x01" + info.Attributes[name])
		}
		if _, dup := seen[key.String()]; dup {
			continue
		}
		seen[key.String()] = struct{}{}
		kept = append(kept, info)
	}
	return kept
}

// metricShape is what the data query needs to know before it is written: a
// histogram is read through its buckets, and a monotonic cumulative counter is
// read as a rate.
type metricShape struct {
	kind        string
	unit        string
	temporality string
	monotonic   bool
}

func (q *Queries) metricShape(ctx context.Context, mq model.MetricQuery) (metricShape, error) {
	p := &predicates{}
	p.add("metric_name = ?", mq.Name)
	p.add("timestamp >= ? AND timestamp < ?", mq.Range.From, mq.Range.To)
	p.addIf(mq.Service != "", "service_name = ?", mq.Service)
	p.addScope("service_name", mq.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	toString(any(kind)), any(unit), toString(any(temporality)), max(monotonic)
FROM %s.metrics%s`, q.db(), p.where())

	var (
		shape     metricShape
		monotonic uint8
	)
	err := q.client.Conn.QueryRow(ctx, sql, p.args...).
		Scan(&shape.kind, &shape.unit, &shape.temporality, &monotonic)
	if err != nil {
		return metricShape{}, fmt.Errorf("query metric shape for %s: %w", mq.Name, err)
	}
	shape.monotonic = monotonic == 1
	return shape, nil
}

// Metric answers one chart.
//
// A monotonic cumulative sum is returned as a per-second rate whatever
// aggregation was asked for. That is not the query ignoring its caller: the
// stored value of such a series is the counter's running total, so charting its
// average would chart how long the process has been up.
func (q *Queries) Metric(ctx context.Context, mq model.MetricQuery) (model.MetricResult, error) {
	for _, key := range mq.GroupBy {
		if !attributeKey.MatchString(key) {
			return model.MetricResult{}, fmt.Errorf("clickhouse: %q is not a usable attribute key", key)
		}
	}
	for key := range mq.Attributes {
		if !attributeKey.MatchString(key) {
			return model.MetricResult{}, fmt.Errorf("clickhouse: %q is not a usable attribute key", key)
		}
	}

	shape, err := q.metricShape(ctx, mq)
	if err != nil {
		return model.MetricResult{}, err
	}
	if shape.kind == "" {
		// Nothing reported under this name in the window. An empty chart is the
		// honest answer; an error would make a quiet metric look like a fault.
		return model.MetricResult{
			Name: mq.Name, Range: mq.Range,
			StepSeconds: int(boundedStep(mq.Step).Seconds()),
			Lines:       []model.MetricLine{},
		}, nil
	}

	step := boundedStep(mq.Step)
	isRate := shape.kind == "sum" && shape.monotonic && shape.temporality == "cumulative"
	isHistogram := shape.kind == "histogram"

	sql, args := buildMetricQuery(q.db(), mq, step, isRate, isHistogram)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.MetricResult{}, fmt.Errorf("query metric %s: %w", mq.Name, err)
	}
	defer rows.Close()

	result := model.MetricResult{
		Name:        mq.Name,
		Unit:        shape.unit,
		Kind:        shape.kind,
		Aggregation: string(mq.Aggregation),
		Range:       mq.Range,
		StepSeconds: int(step.Seconds()),
		Lines:       []model.MetricLine{},
	}
	if isRate {
		result.Aggregation = "rate"
	}

	maxSeries := boundedMaxSeries(mq.MaxSeries)
	var (
		current *model.MetricLine
		lastKey string
		first   = true
	)

	for rows.Next() {
		point, labels, err := scanMetricRow(rows, mq, isHistogram)
		if err != nil {
			return model.MetricResult{}, err
		}

		key := labelKey(mq.GroupBy, labels)
		if first || key != lastKey {
			if len(result.Lines) == maxSeries {
				// Rows are ordered by label, so everything from here on belongs
				// to a series that will not be drawn.
				result.Truncated = true
				break
			}
			result.Lines = append(result.Lines, model.MetricLine{
				Labels: labels,
				Points: make([]model.MetricSample, 0, 64),
			})
			current = &result.Lines[len(result.Lines)-1]
			lastKey = key
			first = false
		}
		current.Points = append(current.Points, point)
	}
	if err := rows.Err(); err != nil {
		return model.MetricResult{}, err
	}

	if isRate {
		for i := range result.Lines {
			result.Lines[i].Points = rateOf(result.Lines[i].Points)
		}
	}
	return result, nil
}

func buildMetricQuery(db string, mq model.MetricQuery, step time.Duration, isRate, isHistogram bool) (string, []any) {
	stepSeconds := int64(step.Seconds())

	p := &predicates{}
	p.add("metric_name = ?", mq.Name)
	p.add("timestamp >= ? AND timestamp < ?", mq.Range.From, mq.Range.To)
	p.addIf(mq.Service != "", "service_name = ?", mq.Service)
	p.addIf(mq.Environment != "", "deployment_env = ?", mq.Environment)
	p.addIf(mq.Instance != "", "service_instance_id = ?", mq.Instance)
	for _, key := range sortedKeys(mq.Attributes) {
		p.add(fmt.Sprintf("attrs['%s'] = ?", key), mq.Attributes[key])
	}
	p.addScope("service_name", mq.AllowedServices)

	var (
		selects  []string
		groups   = []string{"bucket"}
		orderBys []string
	)
	for i, key := range mq.GroupBy {
		alias := fmt.Sprintf("g%d", i)
		selects = append(selects, fmt.Sprintf("attrs['%s'] AS %s", key, alias))
		groups = append(groups, alias)
		orderBys = append(orderBys, alias)
	}
	// Series first, bucket second. Every row of one line is then contiguous,
	// which is what lets the reader stop at the series cap without having read
	// the whole result.
	orderBys = append(orderBys, "bucket")

	switch {
	case isHistogram:
		// The buckets are merged and the quantile is computed in Go, by the
		// same code the model uses, so a chart and a single point cannot
		// disagree about what p99 means.
		selects = append(selects,
			"sumForEach(bucket_counts) AS counts",
			"any(explicit_bounds)      AS bounds",
			"sum(hist_count)           AS observations",
			// Without the sum an average is Sum/Count with Sum left at zero:
			// every histogram charted as 0 under the default aggregation.
			"sum(hist_sum)             AS total")
	case isRate:
		// The counter's high-water mark in the bucket. Differencing happens
		// afterwards, where a reset can be recognised.
		selects = append(selects, "max(value) AS value")
	default:
		selects = append(selects, fmt.Sprintf("%s(value) AS value", aggregateFunc(mq.Aggregation)))
	}

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS bucket,
	%s
FROM %s.metrics%s
GROUP BY %s
ORDER BY %s
LIMIT ?`,
		strings.Join(selects, ",\n\t"),
		db, p.where(),
		strings.Join(groups, ", "),
		strings.Join(orderBys, ", "))

	args := append([]any{stepSeconds, stepSeconds}, p.args...)
	return sql, append(args, maxMetricRows)
}

// aggregateFunc maps an aggregation to its ClickHouse function. The caller has
// already validated the name, so an unknown one falls back to the average
// rather than producing invalid SQL.
func aggregateFunc(agg model.MetricAggregation) string {
	switch agg {
	case model.AggSum:
		return "sum"
	case model.AggMin:
		return "min"
	case model.AggMax:
		return "max"
	default:
		return "avg"
	}
}

func scanMetricRow(rows scannerNext, mq model.MetricQuery, isHistogram bool) (model.MetricSample, map[string]string, error) {
	var (
		sample       model.MetricSample
		labels       = make([]string, len(mq.GroupBy))
		counts       []uint64
		bounds       []float64
		observations uint64
		total        float64
		value        float64
	)

	dest := make([]any, 0, len(mq.GroupBy)+5)
	dest = append(dest, &sample.Timestamp)
	for i := range labels {
		dest = append(dest, &labels[i])
	}
	if isHistogram {
		dest = append(dest, &counts, &bounds, &observations, &total)
	} else {
		dest = append(dest, &value)
	}

	if err := rows.Scan(dest...); err != nil {
		return model.MetricSample{}, nil, fmt.Errorf("scan metric point: %w", err)
	}

	if isHistogram {
		point := model.MetricPoint{
			Kind: model.PointHistogram, Count: observations, Sum: total,
			BucketCounts: counts, ExplicitBounds: bounds,
		}
		if mq.Aggregation == model.AggQuantile {
			sample.Value = point.Quantile(mq.Quantile)
		} else {
			sample.Value = point.Mean()
		}
	} else {
		sample.Value = value
	}

	grouped := make(map[string]string, len(mq.GroupBy))
	for i, key := range mq.GroupBy {
		grouped[key] = labels[i]
	}
	return sample, grouped, nil
}

// scannerNext is the row interface the metric reader needs. It is separate from
// scanner so a test can supply rows without a ClickHouse connection.
type scannerNext interface {
	Scan(dest ...any) error
}

// rateOf turns a cumulative counter's high-water marks into per-second rates.
//
// The first bucket has no predecessor and is dropped rather than reported as
// its own total, which would draw the counter's whole lifetime as a spike at
// the left edge of every chart. A negative difference is a process restart, and
// it is dropped for the same reason: the counter went back to zero, it did not
// run backwards.
//
// The difference is divided by the time between the two buckets, not by the
// step: a bucket with no report leaves a gap, and the counter's growth across
// it belongs to all of it. Dividing by one step drew a quarter-hour pause in
// a Node process's exports as its event loop idling fifteen seconds a second.
func rateOf(points []model.MetricSample) []model.MetricSample {
	if len(points) < 2 {
		return []model.MetricSample{}
	}

	rates := make([]model.MetricSample, 0, len(points)-1)
	for i := 1; i < len(points); i++ {
		delta := points[i].Value - points[i-1].Value
		seconds := points[i].Timestamp.Sub(points[i-1].Timestamp).Seconds()
		if delta < 0 || seconds <= 0 {
			continue
		}
		rates = append(rates, model.MetricSample{
			Timestamp: points[i].Timestamp,
			Value:     delta / seconds,
		})
	}
	return rates
}

// labelKey identifies a series by its grouping values. The separator is a byte
// no attribute value can contain unescaped, so two different label sets cannot
// collapse into one line.
func labelKey(groupBy []string, labels map[string]string) string {
	if len(groupBy) == 0 {
		return ""
	}
	parts := make([]string, len(groupBy))
	for i, key := range groupBy {
		parts[i] = labels[key]
	}
	return strings.Join(parts, "\x00")
}

func boundedSeriesLimit(n int) int {
	switch {
	case n <= 0:
		return defaultMetricSeriesLimit
	case n > maxMetricSeriesLimit:
		return maxMetricSeriesLimit
	default:
		return n
	}
}

func boundedMaxSeries(n int) int {
	switch {
	case n <= 0:
		return defaultMaxSeries
	case n > maxMaxSeries:
		return maxMaxSeries
	default:
		return n
	}
}
