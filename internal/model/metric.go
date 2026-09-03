package model

import "time"

// PointKind is the shape of a metric point. The numeric values match the
// ClickHouse Enum8 in the metrics migration, so a change here is a schema
// change.
//
// Not MetricKind: that name is already taken by the series a RED rollup can
// derive, which is a different question — one is "what did OTLP send", the
// other is "what can the console chart".
//
// OTLP has more types than these three. Summary is a legacy Prometheus bridge
// whose pre-computed quantiles cannot be re-aggregated, and exponential
// histograms need their own bucket layout; neither is decoded, and the receiver
// counts them as rejected rather than storing something it cannot query.
type PointKind uint8

const (
	PointKindUnspecified PointKind = 0
	PointGauge           PointKind = 1
	PointSum             PointKind = 2
	PointHistogram       PointKind = 3
)

var pointKindNames = [...]string{"unspecified", "gauge", "sum", "histogram"}

func (k PointKind) String() string {
	if int(k) >= len(pointKindNames) {
		return "unspecified"
	}
	return pointKindNames[k]
}

// Temporality says whether a sum or histogram point restates a running total
// (cumulative) or reports what happened since the previous point (delta).
//
// It is stored rather than normalised away: a cumulative counter must be
// differenced before it can be rated, and a query that guesses wrong reports a
// process restart as a spike of the counter's whole lifetime value.
type Temporality uint8

const (
	TemporalityUnspecified Temporality = 0
	TemporalityDelta       Temporality = 1
	TemporalityCumulative  Temporality = 2
)

var temporalityNames = [...]string{"unspecified", "delta", "cumulative"}

func (t Temporality) String() string {
	if int(t) >= len(temporalityNames) {
		return "unspecified"
	}
	return temporalityNames[t]
}

// MetricPoint is one data point of one series, flattened from OTLP.
//
// One row type covers all three kinds: gauges and sums fill Value, histograms
// fill Count/Sum/BucketCounts/ExplicitBounds. Three tables would mean three
// query paths and three retention policies for what is always asked as one
// question — "show me this metric over this window".
type MetricPoint struct {
	Timestamp time.Time
	// StartTimestamp is when the cumulative series began. A change in it means
	// the process restarted and the counter went back to zero, which is the one
	// signal that keeps a rate from reading a restart as a giant negative jump.
	StartTimestamp time.Time

	Name        string
	Description string
	Unit        string
	Kind        PointKind
	Temporality Temporality
	Monotonic   bool

	ServiceName       string
	ServiceInstanceID string
	DeploymentEnv     string
	ScopeName         string

	Attributes         map[string]string
	ResourceAttributes map[string]string

	// Gauge and sum.
	Value float64

	// Histogram.
	Count          uint64
	Sum            float64
	BucketCounts   []uint64
	ExplicitBounds []float64
}

// IsHistogram reports whether the bucket fields carry the value.
func (p *MetricPoint) IsHistogram() bool { return p.Kind == PointHistogram }

// Mean returns a histogram's average observation, and zero for an empty one.
// It is the cheapest useful reading of a histogram and the one a chart falls
// back to when no quantile is asked for.
func (p *MetricPoint) Mean() float64 {
	if p.Count == 0 {
		return 0
	}
	return p.Sum / float64(p.Count)
}

// Quantile estimates a quantile from the bucket counts.
//
// Buckets are linearly interpolated inside the containing bucket, which is what
// every histogram backend does and is exact only for a uniform distribution.
// The last bucket is unbounded, so a quantile that falls in it can only be
// reported as its lower bound: claiming a number above the highest boundary
// would be invention.
func (p *MetricPoint) Quantile(q float64) float64 {
	if p.Count == 0 || len(p.BucketCounts) == 0 || q <= 0 {
		return 0
	}
	if q > 1 {
		q = 1
	}

	target := q * float64(p.Count)
	cumulative := float64(0)
	for i, count := range p.BucketCounts {
		prev := cumulative
		cumulative += float64(count)
		if cumulative < target || count == 0 {
			continue
		}

		lower, upper := p.bucketBounds(i)
		if upper == lower {
			return upper
		}
		return lower + (upper-lower)*(target-prev)/float64(count)
	}

	// Every bucket was empty of the target: report the highest boundary there
	// is rather than nothing.
	return p.bucketUpper(len(p.BucketCounts) - 1)
}

// bucketBounds returns the range bucket i covers. Bucket 0 has no lower bound
// in OTLP; it is treated as starting at zero because the metrics that reach
// here — durations, sizes, counts — are non-negative.
func (p *MetricPoint) bucketBounds(i int) (lower, upper float64) {
	if i > 0 && i-1 < len(p.ExplicitBounds) {
		lower = p.ExplicitBounds[i-1]
	}
	return lower, p.bucketUpper(i)
}

func (p *MetricPoint) bucketUpper(i int) float64 {
	if i < len(p.ExplicitBounds) {
		return p.ExplicitBounds[i]
	}
	// The overflow bucket: no upper bound exists, so the last boundary is the
	// most that can be claimed.
	if len(p.ExplicitBounds) > 0 {
		return p.ExplicitBounds[len(p.ExplicitBounds)-1]
	}
	return 0
}
