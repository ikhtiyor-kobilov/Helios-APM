package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/ingest"
)

// Ingest counters. One row per key, service and outcome, updated in place —
// the table answers "what has this key been doing" and nothing wider, so it
// stays the size of the number of keys times the number of services.

// IngestStore implements ingest.Sink and ingest.Reader.
type IngestStore struct {
	client *Client
}

func NewIngestStore(c *Client) *IngestStore { return &IngestStore{client: c} }

var (
	_ ingest.Sink   = (*IngestStore)(nil)
	_ ingest.Reader = (*IngestStore)(nil)
)

// RecordIngest folds a flush of counters into the table.
//
// The events arrive pre-aggregated, so this is one upsert each rather than a
// batch insert plus a rollup job: the write happens every ten seconds per
// collector, and a statement per active key is cheaper than the machinery to
// avoid it.
func (s *IngestStore) RecordIngest(ctx context.Context, events []ingest.Event) error {
	for _, ev := range events {
		if ev.Count <= 0 {
			continue
		}
		if _, err := s.client.Pool.Exec(ctx, `
INSERT INTO ingest_events (key_prefix, service_name, outcome, events, detail, first_at, last_at)
VALUES ($1, $2, $3, $4, $5, $6, $6)
ON CONFLICT (key_prefix, service_name, outcome) DO UPDATE SET
	events  = ingest_events.events + excluded.events,
	-- The newest reason wins: an operator fixing one problem wants to see the
	-- next one, not the first one they ever hit.
	detail  = CASE WHEN excluded.detail <> '' THEN excluded.detail ELSE ingest_events.detail END,
	last_at = greatest(ingest_events.last_at, excluded.last_at)`,
			ev.KeyPrefix, ev.Service, string(ev.Outcome), ev.Count, ev.Detail, ev.At); err != nil {
			return fmt.Errorf("record ingest outcome %s: %w", ev.Outcome, err)
		}
	}
	return nil
}

func (s *IngestStore) IngestSummary(ctx context.Context, f ingest.SummaryFilter) ([]ingest.Summary, error) {
	b := &binder{}
	if f.KeyPrefix != "" {
		b.add("key_prefix = ?", f.KeyPrefix)
	}
	if f.Service != "" {
		b.add("service_name = ?", f.Service)
	}
	if !f.Since.IsZero() {
		b.add("last_at >= ?", f.Since)
	}

	rows, err := s.client.Pool.Query(ctx, `
SELECT key_prefix, service_name, outcome, events, detail, first_at, last_at
FROM ingest_events`+b.where()+`
ORDER BY last_at DESC`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("ingest summary: %w", err)
	}
	defer rows.Close()

	out := make([]ingest.Summary, 0, 8)
	for rows.Next() {
		var (
			s       ingest.Summary
			outcome string
		)
		if err := rows.Scan(&s.KeyPrefix, &s.Service, &outcome, &s.Events, &s.Detail,
			&s.FirstAt, &s.LastAt); err != nil {
			return nil, fmt.Errorf("scan ingest summary: %w", err)
		}
		s.Outcome = ingest.Outcome(outcome)
		out = append(out, s)
	}
	return out, rows.Err()
}

// PruneIngestEvents drops counters nobody will look at again. Onboarding is a
// question asked in the minutes after a key is issued; a fortnight is generous.
func (s *IngestStore) PruneIngestEvents(ctx context.Context, before time.Time) error {
	_, err := s.client.Pool.Exec(ctx, "DELETE FROM ingest_events WHERE last_at < $1", before)
	if err != nil {
		return fmt.Errorf("prune ingest events: %w", err)
	}
	return nil
}
