package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/telemetry"
)

// StorageStats reads ClickHouse's account of itself for the system health
// page: disks, the parts and merges of HELIOS's database, its table sizes, and
// the collector's last self-report.
//
// Every read is against a system table except the last, which is the metrics
// table and is absent when the metric pillar is off; that one failing leaves
// the pipeline section empty instead of failing the page, because "the
// collector does not report" and "ClickHouse is down" are different answers.
func (q *Queries) StorageStats(ctx context.Context) (model.StorageStats, error) {
	out := model.StorageStats{Disks: []model.DiskStats{}, Tables: []model.TableStats{}, Pipeline: []model.PipelineStream{}}

	rows, err := q.client.Conn.Query(ctx, `SELECT name, path, free_space, total_space FROM system.disks ORDER BY name`)
	if err != nil {
		return out, fmt.Errorf("query disks: %w", err)
	}
	for rows.Next() {
		var d model.DiskStats
		if err := rows.Scan(&d.Name, &d.Path, &d.FreeBytes, &d.TotalBytes); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan disks: %w", err)
		}
		out.Disks = append(out.Disks, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = q.client.Conn.Query(ctx, `SELECT table, sum(rows), sum(bytes_on_disk), count()
FROM system.parts
WHERE active AND database = ?
GROUP BY table
ORDER BY sum(bytes_on_disk) DESC`, q.client.Database)
	if err != nil {
		return out, fmt.Errorf("query parts: %w", err)
	}
	for rows.Next() {
		var t model.TableStats
		if err := rows.Scan(&t.Name, &t.Rows, &t.Bytes, &t.Parts); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan parts: %w", err)
		}
		out.ActiveParts += t.Parts
		out.Tables = append(out.Tables, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	if err := q.client.Conn.QueryRow(ctx,
		`SELECT (SELECT count() FROM system.merges WHERE database = ?), (SELECT count() FROM system.mutations WHERE database = ? AND NOT is_done)`,
		q.client.Database, q.client.Database,
	).Scan(&out.Merges, &out.Mutations); err != nil {
		return out, fmt.Errorf("query merges: %w", err)
	}

	// Only a non-empty answer replaces the empty list: nil would encode as
	// null, and "no collector reported" is an empty list, not a missing one.
	if pipeline, err := q.pipelineStreams(ctx); err == nil && len(pipeline) > 0 {
		out.Pipeline = pipeline
	}
	return out, nil
}

// pipelineStreams is each collector instance's last report per stream. The
// last hour bounds the scan; a collector silent for longer is not reporting,
// which the page says by the stream's absence and the age of the others.
func (q *Queries) pipelineStreams(ctx context.Context) ([]model.PipelineStream, error) {
	rows, err := q.client.Conn.Query(ctx, fmt.Sprintf(`SELECT service_instance_id, attrs['stream'] AS stream, metric_name,
	argMax(value, timestamp), max(timestamp)
FROM %s.metrics
WHERE service_name = ? AND metric_name LIKE 'helios.pipeline.%%' AND timestamp > now() - INTERVAL 1 HOUR
GROUP BY service_instance_id, stream, metric_name
ORDER BY service_instance_id, stream, metric_name`, q.db()), telemetry.SelfServiceName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.PipelineStream
	index := map[[2]string]int{}
	for rows.Next() {
		var (
			instance, stream, name string
			value                  float64
			at                     time.Time
		)
		if err := rows.Scan(&instance, &stream, &name, &value, &at); err != nil {
			return nil, err
		}
		key := [2]string{instance, stream}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, model.PipelineStream{Instance: instance, Stream: stream, Values: map[string]float64{}})
		}
		out[i].Values[name] = value
		if at.After(out[i].At) {
			out[i].At = at
		}
	}
	return out, rows.Err()
}
