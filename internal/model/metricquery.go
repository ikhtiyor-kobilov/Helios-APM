package model

import "time"

// MetricSeriesFilter selects entries of the series catalogue, which is what
// the metric picker lists.
type MetricSeriesFilter struct {
	// Search matches a substring of the metric name.
	Search  string
	Service string
	// Name lists only the series of one metric, which is how the picker offers
	// the attribute values to break a chart down by.
	Name  string
	Limit int

	AllowedServices []string
}

// MetricSeriesInfo describes one series of one metric.
type MetricSeriesInfo struct {
	Name        string            `json:"name"`
	Service     string            `json:"service"`
	Environment string            `json:"environment"`
	Unit        string            `json:"unit"`
	Kind        string            `json:"kind"`
	Description string            `json:"description"`
	Attributes  map[string]string `json:"attributes"`
	LastSeen    time.Time         `json:"last_seen"`
}

// MetricAggregation is how the points inside one bucket are reduced to one
// number.
//
// Rate is not one of them. A rate is a property of a cumulative series and not
// a choice a chart makes: asking for the sum of a counter that only ever grows
// would chart the counter's age. MetricQuery derives it from the series kind
// instead.
type MetricAggregation string

const (
	AggAvg MetricAggregation = "avg"
	AggSum MetricAggregation = "sum"
	AggMin MetricAggregation = "min"
	AggMax MetricAggregation = "max"
	// AggQuantile reads a histogram. The level is in MetricQuery.Quantile.
	AggQuantile MetricAggregation = "quantile"
)

// ValidMetricAggregation reports whether s names an aggregation, so the API can
// refuse an unknown one rather than silently charting an average.
func ValidMetricAggregation(s string) bool {
	switch MetricAggregation(s) {
	case AggAvg, AggSum, AggMin, AggMax, AggQuantile:
		return true
	}
	return false
}

// MetricQuery is one chart.
type MetricQuery struct {
	Range       TimeRange
	Name        string
	Service     string
	Environment string
	// Instance narrows the chart to one process (service.instance.id), which
	// is how a node's own heap is read rather than its tier's.
	Instance string
	// Attributes are exact matches, which is how a chart is narrowed to one
	// host, one disk or one queue.
	Attributes map[string]string
	// GroupBy names attribute keys to break the chart into one line each. An
	// empty GroupBy is one line for the whole metric.
	GroupBy []string

	Aggregation MetricAggregation
	// Quantile is the level AggQuantile reads, in 0..1.
	Quantile float64
	Step     time.Duration
	// MaxSeries bounds how many lines a chart may draw. A metric with a
	// runaway attribute would otherwise return thousands of series and take
	// the browser down with it.
	MaxSeries int

	AllowedServices []string
}

// MetricSample is one point of one line.
type MetricSample struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

// MetricLine is one series of a chart.
type MetricLine struct {
	// Labels are the GroupBy values that identify this line. Empty when the
	// query did not group.
	Labels map[string]string `json:"labels"`
	Points []MetricSample    `json:"points"`
}

// MetricResult is a whole chart.
type MetricResult struct {
	Name        string       `json:"name"`
	Unit        string       `json:"unit"`
	Kind        string       `json:"kind"`
	Aggregation string       `json:"aggregation"`
	Range       TimeRange    `json:"range"`
	StepSeconds int          `json:"step_seconds"`
	Lines       []MetricLine `json:"lines"`
	// Truncated says the chart is showing MaxSeries lines out of more. The
	// console must say so: a silently cut chart reads as "this is all there
	// is", which is the wrong conclusion to draw during an incident.
	Truncated bool `json:"truncated"`
}
