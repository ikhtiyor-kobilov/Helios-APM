package otlp

import (
	"testing"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	metricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/helios-io/helios/internal/model"
)

func resourceMetrics(metrics ...*metricsv1.Metric) []*metricsv1.ResourceMetrics {
	return []*metricsv1.ResourceMetrics{{
		Resource: &resourcev1.Resource{Attributes: []*commonv1.KeyValue{
			{Key: "service.name", Value: stringValue("checkout")},
			{Key: "service.instance.id", Value: stringValue("checkout-7")},
		}},
		ScopeMetrics: []*metricsv1.ScopeMetrics{{
			Scope:   &commonv1.InstrumentationScope{Name: "runtime"},
			Metrics: metrics,
		}},
	}}
}

func TestDecodeMetricsGaugeAndSum(t *testing.T) {
	points, rejected := DecodeMetrics(resourceMetrics(
		&metricsv1.Metric{
			Name: "process.memory.usage",
			Unit: "By",
			Data: &metricsv1.Metric_Gauge{Gauge: &metricsv1.Gauge{
				DataPoints: []*metricsv1.NumberDataPoint{{
					TimeUnixNano: 1_700_000_000_000_000_000,
					Value:        &metricsv1.NumberDataPoint_AsInt{AsInt: 4096},
					Attributes: []*commonv1.KeyValue{
						{Key: "host.name", Value: stringValue("node-a")},
					},
				}},
			}},
		},
		&metricsv1.Metric{
			Name: "http.server.requests",
			Data: &metricsv1.Metric_Sum{Sum: &metricsv1.Sum{
				IsMonotonic:            true,
				AggregationTemporality: metricsv1.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE,
				DataPoints: []*metricsv1.NumberDataPoint{{
					TimeUnixNano:      1_700_000_000_000_000_000,
					StartTimeUnixNano: 1_699_000_000_000_000_000,
					Value:             &metricsv1.NumberDataPoint_AsDouble{AsDouble: 12.5},
				}},
			}},
		},
	))

	if rejected != 0 {
		t.Fatalf("rejected = %d, want 0", rejected)
	}
	if len(points) != 2 {
		t.Fatalf("decoded %d points, want 2", len(points))
	}

	gauge := points[0]
	if gauge.Kind != model.PointGauge || gauge.Value != 4096 || gauge.Unit != "By" {
		t.Errorf("gauge = %+v", gauge)
	}
	if gauge.ServiceName != "checkout" || gauge.ServiceInstanceID != "checkout-7" || gauge.ScopeName != "runtime" {
		t.Errorf("resource not applied: %+v", gauge)
	}
	if gauge.Attributes["host.name"] != "node-a" {
		t.Errorf("point attributes = %v", gauge.Attributes)
	}

	sum := points[1]
	if sum.Kind != model.PointSum || !sum.Monotonic || sum.Temporality != model.TemporalityCumulative {
		t.Errorf("sum = %+v", sum)
	}
	// A cumulative counter without its start time cannot be rated across a
	// restart, so the field has to survive decoding.
	if sum.StartTimestamp.IsZero() {
		t.Error("start timestamp was dropped")
	}
}

func TestDecodeMetricsHistogram(t *testing.T) {
	points, rejected := DecodeMetrics(resourceMetrics(&metricsv1.Metric{
		Name: "http.server.duration",
		Unit: "ms",
		Data: &metricsv1.Metric_Histogram{Histogram: &metricsv1.Histogram{
			AggregationTemporality: metricsv1.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			DataPoints: []*metricsv1.HistogramDataPoint{{
				TimeUnixNano:   1_700_000_000_000_000_000,
				Count:          10,
				Sum:            func() *float64 { v := 30.0; return &v }(),
				ExplicitBounds: []float64{1, 2, 5},
				BucketCounts:   []uint64{3, 3, 3, 1},
			}},
		}},
	}))

	if rejected != 0 || len(points) != 1 {
		t.Fatalf("points=%d rejected=%d", len(points), rejected)
	}
	p := points[0]
	if !p.IsHistogram() || p.Count != 10 || p.Sum != 30 {
		t.Errorf("histogram = %+v", p)
	}
	if p.Temporality != model.TemporalityDelta {
		t.Errorf("temporality = %s", p.Temporality)
	}
	if p.Mean() != 3 {
		t.Errorf("Mean() = %v", p.Mean())
	}
}

func TestDecodeMetricsRejectsWhatItCannotStore(t *testing.T) {
	_, rejected := DecodeMetrics(resourceMetrics(&metricsv1.Metric{
		Name: "http.server.duration",
		Data: &metricsv1.Metric_Summary{Summary: &metricsv1.Summary{
			DataPoints: []*metricsv1.SummaryDataPoint{{TimeUnixNano: 1}, {TimeUnixNano: 2}},
		}},
	}))
	// Two points refused, and the sender is told two — not one metric.
	if rejected != 2 {
		t.Errorf("rejected = %d, want 2", rejected)
	}

	// Buckets that do not match their boundaries would shift every quantile.
	_, rejected = DecodeMetrics(resourceMetrics(&metricsv1.Metric{
		Name: "broken",
		Data: &metricsv1.Metric_Histogram{Histogram: &metricsv1.Histogram{
			DataPoints: []*metricsv1.HistogramDataPoint{{
				TimeUnixNano:   1,
				ExplicitBounds: []float64{1, 2},
				BucketCounts:   []uint64{1, 1, 1, 1},
			}},
		}},
	}))
	if rejected != 1 {
		t.Errorf("malformed histogram: rejected = %d, want 1", rejected)
	}

	// A point with no timestamp cannot be placed on any chart.
	_, rejected = DecodeMetrics(resourceMetrics(&metricsv1.Metric{
		Name: "no.time",
		Data: &metricsv1.Metric_Gauge{Gauge: &metricsv1.Gauge{
			DataPoints: []*metricsv1.NumberDataPoint{{
				Value: &metricsv1.NumberDataPoint_AsInt{AsInt: 1},
			}},
		}},
	}))
	if rejected != 1 {
		t.Errorf("timestampless point: rejected = %d, want 1", rejected)
	}
}

func TestDecodeMetricsSkipsNils(t *testing.T) {
	points, rejected := DecodeMetrics([]*metricsv1.ResourceMetrics{
		nil,
		{ScopeMetrics: []*metricsv1.ScopeMetrics{nil}},
		{ScopeMetrics: []*metricsv1.ScopeMetrics{{Metrics: []*metricsv1.Metric{nil, {Name: ""}}}}},
	})
	if len(points) != 0 || rejected != 0 {
		t.Fatalf("nil input produced points=%d rejected=%d", len(points), rejected)
	}
}
