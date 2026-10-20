package otlp

import (
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	metricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/helios-io/helios/internal/model"
)

// DecodeMetrics flattens OTLP resource metrics into domain points and reports
// how many data points it could not use.
//
// Unlike spans and logs, a metric arrives as a series with its points nested
// inside it, and the unusable unit is the point rather than the message: one
// summary metric in a batch must not cost the gauges beside it. The rejected
// count is returned rather than logged so the receiver can put it in the OTLP
// partial-success response, where the sender will actually see it.
func DecodeMetrics(resourceMetrics []*metricsv1.ResourceMetrics) (points []model.MetricPoint, rejected int) {
	for _, rm := range resourceMetrics {
		if rm == nil {
			continue
		}

		res := decodeResource(rm.GetResource().GetAttributes())

		for _, sm := range rm.ScopeMetrics {
			if sm == nil {
				continue
			}
			scopeName := ""
			if sm.Scope != nil {
				scopeName = sm.Scope.Name
			}

			for _, m := range sm.Metrics {
				if m == nil || m.Name == "" {
					continue
				}
				decoded, dropped := decodeMetric(m, res, scopeName)
				points = append(points, decoded...)
				rejected += dropped
			}
		}
	}

	return points, rejected
}

func decodeMetric(m *metricsv1.Metric, res resource, scopeName string) (points []model.MetricPoint, rejected int) {
	base := model.MetricPoint{
		Name:              m.Name,
		Description:       m.Description,
		Unit:              m.Unit,
		ServiceName:       res.serviceName,
		ServiceInstanceID: res.instanceID,
		DeploymentEnv:     res.environment,
		ScopeName:         scopeName,
		// Shared across every point of the series: resource attributes are
		// identical by construction, and copying the map per point would
		// multiply a host's twenty labels by its thousands of samples.
		ResourceAttributes: res.attributes,
	}

	switch data := m.Data.(type) {
	case *metricsv1.Metric_Gauge:
		base.Kind = model.PointGauge
		for _, dp := range data.Gauge.GetDataPoints() {
			point, ok := decodeNumberPoint(dp, base)
			if !ok {
				rejected++
				continue
			}
			points = append(points, point)
		}

	case *metricsv1.Metric_Sum:
		base.Kind = model.PointSum
		base.Monotonic = data.Sum.GetIsMonotonic()
		base.Temporality = decodeTemporality(data.Sum.GetAggregationTemporality())
		for _, dp := range data.Sum.GetDataPoints() {
			point, ok := decodeNumberPoint(dp, base)
			if !ok {
				rejected++
				continue
			}
			points = append(points, point)
		}

	case *metricsv1.Metric_Histogram:
		base.Kind = model.PointHistogram
		base.Temporality = decodeTemporality(data.Histogram.GetAggregationTemporality())
		for _, dp := range data.Histogram.GetDataPoints() {
			point, ok := decodeHistogramPoint(dp, base)
			if !ok {
				rejected++
				continue
			}
			points = append(points, point)
		}

	default:
		// Summary and exponential histogram. Storing them as a gauge of some
		// arbitrary field would produce charts that look right and are wrong,
		// so they are refused where the sender can see it.
		rejected += unsupportedPointCount(m)
	}

	return points, rejected
}

func decodeNumberPoint(dp *metricsv1.NumberDataPoint, base model.MetricPoint) (model.MetricPoint, bool) {
	if dp == nil || dp.TimeUnixNano == 0 {
		return model.MetricPoint{}, false
	}

	point := base
	point.Timestamp = unixNano(dp.TimeUnixNano)
	point.StartTimestamp = unixNano(dp.StartTimeUnixNano)
	point.Attributes = pointAttributes(dp.Attributes)

	switch value := dp.Value.(type) {
	case *metricsv1.NumberDataPoint_AsDouble:
		point.Value = value.AsDouble
	case *metricsv1.NumberDataPoint_AsInt:
		point.Value = float64(value.AsInt)
	default:
		return model.MetricPoint{}, false
	}

	return point, true
}

func decodeHistogramPoint(dp *metricsv1.HistogramDataPoint, base model.MetricPoint) (model.MetricPoint, bool) {
	if dp == nil || dp.TimeUnixNano == 0 {
		return model.MetricPoint{}, false
	}
	// OTLP guarantees one more bucket than boundary — the unbounded overflow.
	// A payload that breaks the invariant would silently shift every quantile
	// by one bucket, so it is dropped instead.
	if len(dp.BucketCounts) > 0 && len(dp.BucketCounts) != len(dp.ExplicitBounds)+1 {
		return model.MetricPoint{}, false
	}

	point := base
	point.Timestamp = unixNano(dp.TimeUnixNano)
	point.StartTimestamp = unixNano(dp.StartTimeUnixNano)
	point.Attributes = pointAttributes(dp.Attributes)
	point.Count = dp.Count
	point.Sum = dp.GetSum()
	point.BucketCounts = dp.BucketCounts
	point.ExplicitBounds = dp.ExplicitBounds

	return point, true
}

func pointAttributes(attrs []*commonv1.KeyValue) map[string]string {
	out := make(map[string]string, len(attrs))
	for _, kv := range attrs {
		if kv == nil {
			continue
		}
		out[kv.Key] = storedValue(kv.Key, kv.Value)
	}
	return out
}

func decodeTemporality(t metricsv1.AggregationTemporality) model.Temporality {
	switch t {
	case metricsv1.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA:
		return model.TemporalityDelta
	case metricsv1.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE:
		return model.TemporalityCumulative
	default:
		return model.TemporalityUnspecified
	}
}

// unsupportedPointCount reports how many points a refused metric carried, so
// the partial-success response tells the sender the real size of the loss.
func unsupportedPointCount(m *metricsv1.Metric) int {
	switch data := m.Data.(type) {
	case *metricsv1.Metric_Summary:
		return len(data.Summary.GetDataPoints())
	case *metricsv1.Metric_ExponentialHistogram:
		return len(data.ExponentialHistogram.GetDataPoints())
	default:
		return 0
	}
}
