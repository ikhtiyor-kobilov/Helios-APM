package model

import (
	"testing"
	"time"
)

// A percentile of a bucket with too few calls is its slowest call: the series
// a detector reads leaves it out, while the error rate of the same bucket is
// a count and stays.
func TestREDSeriesLeavesOutPercentilesOfTooFewCalls(t *testing.T) {
	at := time.Date(2026, 11, 26, 4, 43, 0, 0, time.UTC)
	series := REDSeries{Service: "webshop", StepSeconds: 60, Points: []REDPoint{
		{Timestamp: at, RED: RED{Calls: 8, Errors: 1, ErrorRate: 0.125, Latency: Quantiles{P50: 5e6, P95: 61e6, P99: 61e6}}},
		{Timestamp: at.Add(time.Minute), RED: RED{Calls: 150, Latency: Quantiles{P50: 5e6, P95: 9e6, P99: 12e6}}},
	}}

	if got := len(series.Metric(MetricLatencyP99).Points); got != 1 {
		t.Errorf("p99 points = %d, want 1: the 8-call bucket's p99 is its slowest call", got)
	}
	if got := len(series.Metric(MetricLatencyP50).Points); got != 2 {
		t.Errorf("p50 points = %d, want 2: 8 calls have a median", got)
	}
	if got := len(series.Metric(MetricErrorRate).Points); got != 2 {
		t.Errorf("error-rate points = %d, want 2: one failure in eight is a fact", got)
	}
}
