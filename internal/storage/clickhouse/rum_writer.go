package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/rum"
)

// RUMWriter inserts RUM events (migration 021). It implements pipeline.Sink
// through pipeline.SinkFunc, like the other writers.
type RUMWriter struct {
	client *Client
}

func NewRUMWriter(c *Client) *RUMWriter { return &RUMWriter{client: c} }

const insertRUMEvents = `INSERT INTO %s.rum_events (
	timestamp, app, platform, deployment_env, app_version, session_id, view_id, event,
	page_route, page_url, metric, value, rating,
	error_type, message, stack, source, fingerprint,
	trace_id, span_id,
	browser, browser_version, os, os_version, device_type, device_model,
	attrs
)`

// WriteRUM inserts a batch, atomically, with a content token so a batch the
// WAL retries is stored once.
func (w *RUMWriter) WriteRUM(ctx context.Context, events []rum.Event) error {
	if len(events) == 0 {
		return nil
	}
	batch, err := w.client.Conn.PrepareBatch(batchedInsert(ctx, rumToken(events)),
		fmt.Sprintf(insertRUMEvents, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare rum batch: %w", err)
	}
	for i := range events {
		e := &events[i]
		if err := batch.Append(
			e.Timestamp.UTC(), e.App, string(e.Platform), e.Env, e.AppVersion, e.SessionID, e.ViewID, e.Name,
			e.PageRoute, e.PageURL, e.Metric, e.Value, e.Rating,
			e.ErrorType, e.Message, e.Stack, e.Source, e.Fingerprint,
			e.TraceID.Bytes(), e.SpanID.Bytes(),
			e.Browser, e.BrowserVersion, e.OS, e.OSVersion, e.DeviceType, e.DeviceModel,
			nonNilMap(e.Attributes),
		); err != nil {
			return fmt.Errorf("append rum event from %s: %w", e.App, err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send rum batch of %d: %w", len(events), err)
	}
	return nil
}

// rumToken: an event is its app, session, name, time and what it measured.
func rumToken(events []rum.Event) string {
	t := newToken("rum_events")
	for i := range events {
		e := &events[i]
		t.at(e.Timestamp)
		t.str(e.App)
		t.str(e.SessionID)
		t.str(e.ViewID)
		t.str(e.Name)
		t.str(e.Metric)
		if e.Value != nil {
			t.str(fmt.Sprint(*e.Value))
		}
		t.str(e.Message)
		t.h.Write(e.SpanID[:])
		t.attrs(e.Attributes)
	}
	return t.sum()
}
