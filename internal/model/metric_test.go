package model

import (
	"math"
	"testing"
)

func TestMetricKindString(t *testing.T) {
	cases := map[PointKind]string{
		PointKindUnspecified: "unspecified",
		PointGauge:           "gauge",
		PointSum:             "sum",
		PointHistogram:       "histogram",
		PointKind(99):        "unspecified",
	}
	for kind, want := range cases {
		if got := kind.String(); got != want {
			t.Errorf("PointKind(%d).String() = %q, want %q", kind, got, want)
		}
	}
	if TemporalityCumulative.String() != "cumulative" || Temporality(99).String() != "unspecified" {
		t.Error("temporality names are wrong")
	}
}

func TestMetricPointMean(t *testing.T) {
	empty := MetricPoint{Kind: PointHistogram}
	if empty.Mean() != 0 {
		t.Error("an empty histogram must not divide by zero")
	}

	p := MetricPoint{Kind: PointHistogram, Count: 4, Sum: 10}
	if p.Mean() != 2.5 {
		t.Errorf("Mean() = %v, want 2.5", p.Mean())
	}
}

func TestMetricPointQuantile(t *testing.T) {
	// Bounds 1, 2, 5; ten observations, evenly spread over the first three
	// buckets plus one in the unbounded overflow.
	p := MetricPoint{
		Kind:           PointHistogram,
		Count:          10,
		Sum:            30,
		ExplicitBounds: []float64{1, 2, 5},
		BucketCounts:   []uint64{3, 3, 3, 1},
	}

	// The median falls inside the second bucket (1..2), two of its three
	// observations in: 1 + 1*(5-3)/3.
	if got := p.Quantile(0.5); math.Abs(got-1.6667) > 0.001 {
		t.Errorf("Quantile(0.5) = %v, want ~1.667", got)
	}

	// p99 lands in the unbounded bucket, where the highest boundary is the most
	// that can honestly be reported.
	if got := p.Quantile(0.99); got != 5 {
		t.Errorf("Quantile(0.99) = %v, want 5 (the last boundary)", got)
	}

	if got := p.Quantile(0.2); got > 1 {
		t.Errorf("Quantile(0.2) = %v, want a value inside the first bucket", got)
	}

	empty := MetricPoint{Kind: PointHistogram}
	if empty.Quantile(0.5) != 0 {
		t.Error("an empty histogram must report zero rather than panicking")
	}
}
