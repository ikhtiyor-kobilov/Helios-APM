package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// SpanWriter inserts spans into ClickHouse. It implements pipeline.Sink.
type SpanWriter struct {
	client *Client
}

func NewSpanWriter(c *Client) *SpanWriter { return &SpanWriter{client: c} }

// insertSpans lists columns explicitly rather than relying on table order, so
// adding a column in a later migration cannot silently shift every value one
// position to the left.
const insertSpans = `INSERT INTO %s.%s (
	timestamp, trace_id, span_id, parent_span_id, trace_flags,
	service_name, service_version, service_instance_id, deployment_env,
	scope_name, scope_version,
	span_name, span_kind, duration_ns, status_code, status_message,
	http_method, http_route, http_url, http_status_code,
	rpc_system, rpc_service, rpc_method,
	db_system, db_name, db_operation, db_statement,
	messaging_system, messaging_operation,
	peer_service, net_peer_name,
	span_attrs, resource_attrs,
	event_ts, event_name, event_attrs,
	link_trace_id, link_span_id
)`

// WriteSpans inserts a batch.
//
// Each table's insert succeeds or fails together. A partial insert would
// leave the pipeline unable to say what to retry, and the WAL retry path
// assumes batches are atomic.
//
// Spans the tail sampler did not keep go to spans_unsampled, a Null table
// whose views feed the same rollups (migration 017): stored nowhere, counted
// everywhere. They are written first. The two inserts are not one
// transaction, so a failure between them is retried whole and something is
// counted twice — at-least-once, like every WAL retry — and with this order
// that something is a rollup count, never a duplicate raw span.
func (w *SpanWriter) WriteSpans(ctx context.Context, spans []model.Span) error {
	kept := spans
	var dropped []model.Span
	for i := range spans {
		if spans[i].SampledOut {
			kept, dropped = splitSampled(spans)
			break
		}
	}
	if err := w.insert(ctx, "spans_unsampled", dropped); err != nil {
		return err
	}
	return w.insert(ctx, "spans", kept)
}

// splitSampled separates the kept spans from the sampled-out ones, in order.
func splitSampled(spans []model.Span) (kept, dropped []model.Span) {
	for _, span := range spans {
		if span.SampledOut {
			dropped = append(dropped, span)
		} else {
			kept = append(kept, span)
		}
	}
	return kept, dropped
}

func (w *SpanWriter) insert(ctx context.Context, table string, spans []model.Span) error {
	if len(spans) == 0 {
		return nil
	}

	batch, err := w.client.Conn.PrepareBatch(batchedInsert(ctx, spanToken(table, spans)), fmt.Sprintf(insertSpans, quoteIdent(w.client.Database), table))
	if err != nil {
		return fmt.Errorf("prepare span batch: %w", err)
	}

	for i := range spans {
		s := &spans[i]

		eventTS, eventNames, eventAttrs := flattenEvents(s.Events)
		linkTraceIDs, linkSpanIDs := flattenLinks(s.Links)

		err := batch.Append(
			s.Timestamp,
			s.TraceID.Bytes(),
			s.SpanID.Bytes(),
			s.ParentSpanID.Bytes(),
			s.TraceFlags,

			s.ServiceName,
			s.ServiceVersion,
			s.ServiceInstanceID,
			s.DeploymentEnv,

			s.ScopeName,
			s.ScopeVersion,

			s.Name,
			s.Kind.String(),
			s.DurationNS,
			s.StatusCode.String(),
			s.StatusMessage,

			s.HTTPMethod,
			s.HTTPRoute,
			s.HTTPURL,
			s.HTTPStatusCode,

			s.RPCSystem,
			s.RPCService,
			s.RPCMethod,

			s.DBSystem,
			s.DBName,
			s.DBOperation,
			s.DBStatement,

			s.MessagingSystem,
			s.MessagingOperation,

			s.PeerService,
			s.NetPeerName,

			nonNilMap(s.Attributes),
			nonNilMap(s.ResourceAttributes),

			eventTS,
			eventNames,
			eventAttrs,

			linkTraceIDs,
			linkSpanIDs,
		)
		if err != nil {
			return fmt.Errorf("append span %s/%s: %w", s.ServiceName, s.Name, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send %s batch of %d: %w", table, len(spans), err)
	}
	return nil
}

// EdgeWriter inserts service-graph edges produced by the collector.
type EdgeWriter struct {
	client *Client
}

func NewEdgeWriter(c *Client) *EdgeWriter { return &EdgeWriter{client: c} }

const insertEdges = `INSERT INTO %s.service_edges_raw (
	timestamp, client_service, server_service, client_operation, server_operation,
	connection_type, deployment_env, duration_ns, is_error, is_timeout, trace_id
)`

func (w *EdgeWriter) WriteEdges(ctx context.Context, edges []model.Edge) error {
	if len(edges) == 0 {
		return nil
	}

	batch, err := w.client.Conn.PrepareBatch(batchedInsert(ctx, edgeToken(edges)), fmt.Sprintf(insertEdges, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare edge batch: %w", err)
	}

	for _, e := range edges {
		isError := uint8(0)
		if e.IsError {
			isError = 1
		}
		isTimeout := uint8(0)
		if e.IsTimeout {
			isTimeout = 1
		}
		if err := batch.Append(
			e.Timestamp,
			e.ClientService, e.ServerService,
			e.ClientOperation, e.ServerOperation,
			e.ConnectionType, e.DeploymentEnv,
			e.DurationNS, isError, isTimeout,
			e.TraceID.Bytes(),
		); err != nil {
			return fmt.Errorf("append edge %s->%s: %w", e.ClientService, e.ServerService, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send edge batch of %d: %w", len(edges), err)
	}
	return nil
}

// flattenEvents turns span events into the parallel arrays the schema stores.
// Columnar events read in one pass with the rest of the span; a nested type
// would need a separate scan.
func flattenEvents(events []model.Event) ([]time.Time, []string, []map[string]string) {
	if len(events) == 0 {
		return []time.Time{}, []string{}, []map[string]string{}
	}

	ts := make([]time.Time, len(events))
	names := make([]string, len(events))
	attrs := make([]map[string]string, len(events))
	for i, e := range events {
		ts[i] = e.Timestamp
		names[i] = e.Name
		attrs[i] = nonNilMap(e.Attributes)
	}
	return ts, names, attrs
}

func flattenLinks(links []model.Link) ([][]byte, [][]byte) {
	if len(links) == 0 {
		return [][]byte{}, [][]byte{}
	}

	traceIDs := make([][]byte, len(links))
	spanIDs := make([][]byte, len(links))
	for i, l := range links {
		traceIDs[i] = l.TraceID.Bytes()
		spanIDs[i] = l.SpanID.Bytes()
	}
	return traceIDs, spanIDs
}

// nonNilMap keeps a nil map out of the driver, which would otherwise send NULL
// into a non-nullable Map column.
func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
