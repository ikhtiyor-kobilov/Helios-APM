package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// LogWriter inserts log records into ClickHouse. It implements pipeline.Sink
// through pipeline.SinkFunc.
type LogWriter struct {
	client *Client
}

func NewLogWriter(c *Client) *LogWriter { return &LogWriter{client: c} }

// pattern_hash is absent on purpose: the table derives it from pattern_template
// so the two cannot disagree.
const insertLogs = `INSERT INTO %s.logs (
	timestamp, observed_timestamp,
	trace_id, span_id, trace_flags,
	severity_number, severity_text,
	service_name, service_version, service_instance_id, deployment_env,
	scope_name, scope_version,
	body, pattern_template,
	log_attrs, resource_attrs
)`

// WriteLogs inserts a batch. The whole batch succeeds or fails together, for
// the same reason spans do: the WAL retry path assumes batches are atomic.
func (w *LogWriter) WriteLogs(ctx context.Context, records []model.LogRecord) error {
	if len(records) == 0 {
		return nil
	}

	batch, err := w.client.Conn.PrepareBatch(batchedInsert(ctx, logToken(records)), fmt.Sprintf(insertLogs, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare log batch: %w", err)
	}

	// One fallback for the whole batch rather than one per row: a record with
	// neither timestamp lands next to the records it arrived with, instead of
	// scattering across whatever microsecond each Append happened to run in.
	fallback := time.Now().UTC()

	for i := range records {
		l := &records[i]

		observed := l.ObservedTimestamp
		if observed.IsZero() {
			observed = fallback
		}

		if err := batch.Append(
			l.EffectiveTimestamp(fallback),
			observed,

			l.TraceID.Bytes(),
			l.SpanID.Bytes(),
			l.TraceFlags,

			uint8(l.SeverityNumber),
			l.SeverityText,

			l.ServiceName,
			l.ServiceVersion,
			l.ServiceInstanceID,
			l.DeploymentEnv,

			l.ScopeName,
			l.ScopeVersion,

			l.Body,
			l.PatternTemplate,

			nonNilMap(l.Attributes),
			nonNilMap(l.ResourceAttributes),
		); err != nil {
			return fmt.Errorf("append log record from %s: %w", l.ServiceName, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send log batch of %d: %w", len(records), err)
	}
	return nil
}
