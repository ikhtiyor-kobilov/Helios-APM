package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// MetricWriter inserts metric points into ClickHouse. It implements
// pipeline.Sink through pipeline.SinkFunc.
type MetricWriter struct {
	client *Client
}

func NewMetricWriter(c *Client) *MetricWriter { return &MetricWriter{client: c} }

// series_hash is absent on purpose: the table derives it, so nothing upstream
// can compute a second, different identity for the same series.
const insertMetrics = `INSERT INTO %s.metrics (
	timestamp, start_timestamp,
	metric_name, description, unit, kind, temporality, monotonic,
	service_name, service_instance_id, deployment_env, scope_name,
	attrs, resource_attrs,
	value, hist_count, hist_sum, bucket_counts, explicit_bounds
)`

func (w *MetricWriter) WriteMetrics(ctx context.Context, points []model.MetricPoint) error {
	if len(points) == 0 {
		return nil
	}

	batch, err := w.client.Conn.PrepareBatch(batchedInsert(ctx, metricToken(points)), fmt.Sprintf(insertMetrics, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare metric batch: %w", err)
	}

	fallback := time.Now().UTC()

	for i := range points {
		p := &points[i]

		ts := p.Timestamp
		if ts.IsZero() {
			ts = fallback
		}
		// A gauge has no start time. Storing the point's own timestamp rather
		// than the zero value keeps the column out of 1970, where Delta coding
		// would spend bits on a difference nothing will ever read.
		start := p.StartTimestamp
		if start.IsZero() {
			start = ts
		}

		monotonic := uint8(0)
		if p.Monotonic {
			monotonic = 1
		}

		if err := batch.Append(
			ts,
			start,

			p.Name,
			p.Description,
			p.Unit,
			p.Kind.String(),
			p.Temporality.String(),
			monotonic,

			p.ServiceName,
			p.ServiceInstanceID,
			p.DeploymentEnv,
			p.ScopeName,

			nonNilMap(p.Attributes),
			nonNilMap(p.ResourceAttributes),

			p.Value,
			p.Count,
			p.Sum,
			nonNilUint64s(p.BucketCounts),
			nonNilFloats(p.ExplicitBounds),
		); err != nil {
			return fmt.Errorf("append metric point %s from %s: %w", p.Name, p.ServiceName, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send metric batch of %d: %w", len(points), err)
	}
	return nil
}

// nonNilUint64s and nonNilFloats keep a nil slice out of the driver, which
// would otherwise send NULL into a non-nullable Array column.
func nonNilUint64s(v []uint64) []uint64 {
	if v == nil {
		return []uint64{}
	}
	return v
}

func nonNilFloats(v []float64) []float64 {
	if v == nil {
		return []float64{}
	}
	return v
}
