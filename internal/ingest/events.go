// Package ingest guards the telemetry path and records what it decided.
//
// It exists because "no data" is the most common state of a new installation
// and the least informative. A collector that accepts anonymous spans cannot
// tell the difference between a service that never sent anything, one whose
// credential is wrong, and one whose payload it could not read — so neither can
// the person waiting for their first trace. This package makes the collector
// answer that question: it enforces the ingest key, and it counts the outcome
// of every request against the key that presented it.
package ingest

import (
	"context"
	"time"
)

// Outcome is what happened to one ingest request.
type Outcome string

const (
	// OutcomeAccepted means spans were decoded and handed to the pipeline.
	OutcomeAccepted Outcome = "accepted"
	// OutcomeAuthRejected means the credential was missing, unknown, expired,
	// or did not carry the ingest scope.
	OutcomeAuthRejected Outcome = "auth_rejected"
	// OutcomePayloadRejected means the request authenticated and the body was
	// unusable: wrong content type, truncated protobuf, oversized batch.
	OutcomePayloadRejected Outcome = "payload_rejected"
	// OutcomeQuotaRejected means the key is real, the payload was never read,
	// and the key is over the limit somebody set for it. It is its own outcome
	// rather than a flavour of auth_rejected because the answer is different:
	// nothing is wrong with the credential, and the exporter should slow down
	// rather than be reconfigured.
	OutcomeQuotaRejected Outcome = "quota_rejected"
)

// Event is one observation, already aggregated by the recorder.
//
// Count is a number rather than a row per request because the ingest path
// handles more requests per second than the control plane handles in a day.
type Event struct {
	KeyPrefix string
	Service   string
	Outcome   Outcome
	Count     int64
	Detail    string
	At        time.Time
}

// Summary is what the store returns: the running totals for one key.
type Summary struct {
	KeyPrefix string    `json:"key_prefix"`
	Service   string    `json:"service"`
	Outcome   Outcome   `json:"outcome"`
	Events    int64     `json:"events"`
	Detail    string    `json:"detail,omitempty"`
	FirstAt   time.Time `json:"first_at"`
	LastAt    time.Time `json:"last_at"`
}

// Sink stores aggregated events. The Postgres store implements it.
type Sink interface {
	RecordIngest(ctx context.Context, events []Event) error
}

// Reader is the query side, used by the quick setup status endpoint.
//
// The filter is deliberately narrow: a key prefix, or a service name, and a
// time floor. Anything wider is a dashboard, and ingest counters are not one —
// they exist to answer a single question during onboarding.
type Reader interface {
	IngestSummary(ctx context.Context, f SummaryFilter) ([]Summary, error)
}

// SummaryFilter selects counter rows.
type SummaryFilter struct {
	KeyPrefix string
	Service   string
	Since     time.Time
}
