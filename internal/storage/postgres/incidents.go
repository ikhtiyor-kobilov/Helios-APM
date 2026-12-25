package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/model"
)

// The incident control plane: the incidents themselves, their timeline, and the
// annotations that put markers on the charts.
//
// One store, because an incident page reads the incident and its timeline in
// the same request, and because the annotations are the same kind of data —
// small, human-written, control-plane rows that no telemetry query touches.

const incidentColumns = `id, title, status, severity, service_name, deployment_env,
	coalesce(alert_rule_id, 0), fingerprint, summary, summary_phrase, coalesce(assignee_id, 0), assignee_name,
	rca_snapshot, impact, root_cause, lessons,
	started_at, acknowledged_at, mitigated_at, resolved_at, created_at, updated_at`

const incidentEventColumns = `id, incident_id, kind, actor, text, metadata, occurred_at`

const annotationColumns = `id, service_name, deployment_env, kind, text, tags,
	coalesce(author_id, 0), author_name, coalesce(incident_id, 0), occurred_at, ends_at, created_at`

// IncidentStore reads and writes incidents, their timelines and annotations.
type IncidentStore struct {
	client *Client
}

func NewIncidentStore(c *Client) *IncidentStore { return &IncidentStore{client: c} }

// The evaluator writes incidents through the tracker, so the store has to
// satisfy what the tracker needs. Asserted here rather than discovered at
// wiring time.
var _ incident.Store = (*IncidentStore)(nil)

// Incidents lists newest first, which is the order an operator reads them in.
func (s *IncidentStore) Incidents(ctx context.Context, f incident.Filter) ([]incident.Incident, error) {
	if f.Services != nil && len(f.Services) == 0 {
		return nil, nil
	}
	query := "SELECT " + incidentColumns + " FROM incidents WHERE TRUE"
	args := make([]any, 0, 4)

	if len(f.Statuses) > 0 {
		statuses := make([]string, 0, len(f.Statuses))
		for _, status := range f.Statuses {
			statuses = append(statuses, string(status))
		}
		args = append(args, statuses)
		query += fmt.Sprintf(" AND status = ANY($%d)", len(args))
	}
	if f.Service != "" {
		args = append(args, f.Service)
		query += fmt.Sprintf(" AND service_name = $%d", len(args))
	}
	if f.Services != nil {
		// A hand-declared incident often names no service. It stays visible to
		// everyone: an outage nobody attributed is not an outage nobody may
		// see, and hiding it would make the scoped console quieter than the
		// instance actually is.
		args = append(args, f.Services)
		query += fmt.Sprintf(" AND (service_name = '' OR service_name = ANY($%d))", len(args))
	}
	args = append(args, incidentLimit(f.Limit))
	query += fmt.Sprintf(" ORDER BY started_at DESC LIMIT $%d", len(args))

	rows, err := s.client.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	defer rows.Close()

	incidents := make([]incident.Incident, 0, 16)
	for rows.Next() {
		one, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		incidents = append(incidents, one)
	}
	return incidents, rows.Err()
}

func incidentLimit(limit int) int {
	if limit <= 0 || limit > 500 {
		return 200
	}
	return limit
}

func (s *IncidentStore) Incident(ctx context.Context, id int64) (incident.Incident, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+incidentColumns+" FROM incidents WHERE id = $1", id)
	return scanIncident(row)
}

// OpenIncidentByFingerprint finds the incident an alert is already inside.
//
// "Not resolved" rather than "open": an acknowledged incident is still the one
// this alert belongs to, and a second one would split its evidence.
func (s *IncidentStore) OpenIncidentByFingerprint(ctx context.Context, fingerprint string) (incident.Incident, error) {
	if fingerprint == "" {
		return incident.Incident{}, model.ErrNotFound
	}
	row := s.client.Pool.QueryRow(ctx, "SELECT "+incidentColumns+
		" FROM incidents WHERE fingerprint = $1 AND status <> 'resolved' ORDER BY started_at DESC LIMIT 1", fingerprint)
	return scanIncident(row)
}

// OrphanedIncidents is every unresolved incident whose alert was deleted with
// its rule: the rule reference went to NULL and the alert_state row went with
// the cascade. A hand-declared incident has no fingerprint and is never one.
func (s *IncidentStore) OrphanedIncidents(ctx context.Context) ([]incident.Incident, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+incidentColumns+` FROM incidents i
WHERE status <> 'resolved' AND fingerprint <> '' AND (
	(alert_rule_id IS NULL AND NOT EXISTS (SELECT 1 FROM alert_state s WHERE s.fingerprint = i.fingerprint))
	-- Retired in every environment: a rule may name none, so the incident's own is not proof.
	OR (NOT EXISTS (SELECT 1 FROM alert_state s WHERE s.fingerprint = i.fingerprint AND s.phase = 'firing')
		AND (SELECT bool_and(r.retired_at IS NOT NULL) FROM service_registry r WHERE r.service_name = i.service_name)))`)
	if err != nil {
		return nil, fmt.Errorf("list orphaned incidents: %w", err)
	}
	defer rows.Close()
	var out []incident.Incident
	for rows.Next() {
		one, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

// CreateIncident stores a new one and its first timeline row in one
// transaction: an incident with no "detected" event is one whose postmortem
// starts in the middle.
func (s *IncidentStore) CreateIncident(ctx context.Context, one incident.Incident, first incident.Event) (incident.Incident, error) {
	if err := one.Validate(); err != nil {
		return incident.Incident{}, err
	}
	snapshot := snapshotOrEmpty(one.RCASnapshot)

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return incident.Incident{}, fmt.Errorf("begin create incident: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
INSERT INTO incidents (title, status, severity, service_name, deployment_env, alert_rule_id,
	fingerprint, summary, assignee_id, assignee_name, rca_snapshot, impact, root_cause, lessons,
	started_at, acknowledged_at, mitigated_at, resolved_at, summary_phrase)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
RETURNING `+incidentColumns,
		strings.TrimSpace(one.Title), string(one.Status), string(one.Severity), one.Service, one.Environment,
		nullableID(one.AlertRuleID), one.Fingerprint, one.Summary, nullableID(one.AssigneeID), one.AssigneeName,
		snapshot, one.Impact, one.RootCause, one.Lessons,
		one.StartedAt, one.AcknowledgedAt, one.MitigatedAt, one.ResolvedAt, phraseOrNull(one.SummaryPhrase))

	created, err := scanIncident(row)
	if err != nil {
		// The partial unique index turns the race into an error rather than a
		// second open incident. The caller retries by fingerprint.
		if isUniqueViolation(err) {
			return incident.Incident{}, model.ErrConflict
		}
		return incident.Incident{}, err
	}

	if first.Kind != "" {
		if _, err := insertEvent(ctx, tx, created.ID, first); err != nil {
			return incident.Incident{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return incident.Incident{}, fmt.Errorf("commit create incident: %w", err)
	}
	return created, nil
}

// UpdateIncident writes the whole row back.
//
// Whole-row rather than a patch statement per field: the caller has already
// read the incident, applied the transition and validated it, and a second
// place that decides which columns move is a second place to get the lifecycle
// wrong.
func (s *IncidentStore) UpdateIncident(ctx context.Context, one incident.Incident) (incident.Incident, error) {
	if err := one.Validate(); err != nil {
		return incident.Incident{}, err
	}
	row := s.client.Pool.QueryRow(ctx, `
UPDATE incidents SET
	title = $2, status = $3, severity = $4, service_name = $5, deployment_env = $6,
	summary = $7, assignee_id = $8, assignee_name = $9,
	-- The phrase says the summary it was stored with. A summary that changes
	-- leaves it behind rather than letting it say a sentence nobody wrote.
	summary_phrase = CASE WHEN summary = $7 THEN summary_phrase END,
	impact = $10, root_cause = $11, lessons = $12,
	acknowledged_at = $13, mitigated_at = $14, resolved_at = $15, updated_at = now()
WHERE id = $1
RETURNING `+incidentColumns,
		one.ID, strings.TrimSpace(one.Title), string(one.Status), string(one.Severity),
		one.Service, one.Environment, one.Summary, nullableID(one.AssigneeID), one.AssigneeName,
		one.Impact, one.RootCause, one.Lessons,
		one.AcknowledgedAt, one.MitigatedAt, one.ResolvedAt)

	updated, err := scanIncident(row)
	if isUniqueViolation(err) {
		// Reopening an incident while another one is open for the same alert.
		return incident.Incident{}, model.ErrConflict
	}
	return updated, err
}

// AppendEvent adds one timeline row.
func (s *IncidentStore) AppendEvent(ctx context.Context, incidentID int64, event incident.Event) (incident.Event, error) {
	saved, err := insertEvent(ctx, s.client.Pool, incidentID, event)
	if err != nil {
		return incident.Event{}, err
	}
	return saved, nil
}

// Timeline returns the chronology, oldest first, which is the order it is read
// and the order the postmortem prints.
func (s *IncidentStore) Timeline(ctx context.Context, incidentID int64) ([]incident.Event, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+incidentEventColumns+
		" FROM incident_events WHERE incident_id = $1 ORDER BY occurred_at, id", incidentID)
	if err != nil {
		return nil, fmt.Errorf("list incident events: %w", err)
	}
	defer rows.Close()

	events := make([]incident.Event, 0, 16)
	for rows.Next() {
		event, err := scanIncidentEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// execer is what insertEvent needs: a pool and a transaction both satisfy it,
// so the first event of an incident is written inside the same transaction.
type execer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertEvent(ctx context.Context, db execer, incidentID int64, event incident.Event) (incident.Event, error) {
	metadata := snapshotOrEmpty(event.Metadata)
	occurred := event.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}
	row := db.QueryRow(ctx, `
INSERT INTO incident_events (incident_id, kind, actor, text, metadata, occurred_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING `+incidentEventColumns,
		incidentID, string(event.Kind), event.Actor, event.Text, metadata, occurred)
	return scanIncidentEvent(row)
}

// --- annotations -------------------------------------------------------------

// Annotations returns the markers overlapping a window.
func (s *IncidentStore) Annotations(ctx context.Context, f model.AnnotationFilter) ([]model.Annotation, error) {
	if f.Services != nil && len(f.Services) == 0 {
		return nil, nil
	}
	// coalesce(ends_at, occurred_at) is the marker's own end: a window that
	// started before the chart's left edge and is still running is exactly the
	// context the chart is missing.
	query := "SELECT " + annotationColumns + ` FROM annotations
WHERE occurred_at <= $1 AND coalesce(ends_at, occurred_at) >= $2`
	args := []any{f.Range.To, f.Range.From}

	if f.Service != "" {
		args = append(args, f.Service)
		query += fmt.Sprintf(" AND (service_name = '' OR service_name = $%d)", len(args))
	}
	if f.Services != nil {
		args = append(args, f.Services)
		query += fmt.Sprintf(" AND (service_name = '' OR service_name = ANY($%d))", len(args))
	}
	if f.Environment != "" {
		args = append(args, f.Environment)
		query += fmt.Sprintf(" AND (deployment_env = '' OR deployment_env = $%d)", len(args))
	}
	if f.IncidentID > 0 {
		args = append(args, f.IncidentID)
		query += fmt.Sprintf(" AND incident_id = $%d", len(args))
	}
	args = append(args, incidentLimit(f.Limit))
	query += fmt.Sprintf(" ORDER BY occurred_at DESC LIMIT $%d", len(args))

	rows, err := s.client.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list annotations: %w", err)
	}
	defer rows.Close()

	annotations := make([]model.Annotation, 0, 16)
	for rows.Next() {
		one, err := scanAnnotation(rows)
		if err != nil {
			return nil, err
		}
		annotations = append(annotations, one)
	}
	return annotations, rows.Err()
}

func (s *IncidentStore) CreateAnnotation(ctx context.Context, a model.Annotation) (model.Annotation, error) {
	if err := a.Validate(); err != nil {
		return model.Annotation{}, err
	}
	tags := a.Tags
	if tags == nil {
		tags = []string{}
	}
	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO annotations (service_name, deployment_env, kind, text, tags,
	author_id, author_name, incident_id, occurred_at, ends_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING `+annotationColumns,
		a.Service, a.Environment, a.Kind, strings.TrimSpace(a.Text), tags,
		nullableID(a.AuthorID), a.AuthorName, nullableID(a.IncidentID), a.OccurredAt, a.EndsAt)
	return scanAnnotation(row)
}

func (s *IncidentStore) DeleteAnnotation(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM annotations WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete annotation %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// --- scanning ----------------------------------------------------------------

func scanIncident(row scanner) (incident.Incident, error) {
	var (
		one      incident.Incident
		status   string
		severity string
		snapshot []byte
		phrase   []byte
	)
	err := row.Scan(&one.ID, &one.Title, &status, &severity, &one.Service, &one.Environment,
		&one.AlertRuleID, &one.Fingerprint, &one.Summary, &phrase, &one.AssigneeID, &one.AssigneeName,
		&snapshot, &one.Impact, &one.RootCause, &one.Lessons,
		&one.StartedAt, &one.AcknowledgedAt, &one.MitigatedAt, &one.ResolvedAt,
		&one.CreatedAt, &one.UpdatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return incident.Incident{}, model.ErrNotFound
	case err != nil:
		return incident.Incident{}, fmt.Errorf("scan incident: %w", err)
	}
	one.Status = incident.Status(status)
	one.Severity = incident.Severity(severity)
	// An empty JSONB object is no snapshot at all; carrying "{}" would make
	// the postmortem render an evidence section with nothing in it.
	if len(snapshot) > 0 && string(snapshot) != "{}" {
		one.RCASnapshot = json.RawMessage(snapshot)
	}
	// A phrase that does not decode is no phrase: the console then shows the
	// English summary, which is still true.
	if len(phrase) > 0 {
		var said model.Phrase
		if json.Unmarshal(phrase, &said) == nil && said.Key != "" {
			one.SummaryPhrase = &said
		}
	}
	return one, nil
}

// phraseOrNull is a phrase as a JSONB argument, NULL when there is none.
func phraseOrNull(phrase *model.Phrase) any {
	if phrase == nil || phrase.Key == "" {
		return nil
	}
	encoded, err := json.Marshal(phrase)
	if err != nil {
		return nil
	}
	return encoded
}

func scanIncidentEvent(row scanner) (incident.Event, error) {
	var (
		event    incident.Event
		kind     string
		metadata []byte
	)
	err := row.Scan(&event.ID, &event.IncidentID, &kind, &event.Actor, &event.Text,
		&metadata, &event.OccurredAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return incident.Event{}, model.ErrNotFound
	case err != nil:
		return incident.Event{}, fmt.Errorf("scan incident event: %w", err)
	}
	event.Kind = incident.EventKind(kind)
	if len(metadata) > 0 && string(metadata) != "{}" {
		event.Metadata = json.RawMessage(metadata)
	}
	return event, nil
}

func scanAnnotation(row scanner) (model.Annotation, error) {
	var a model.Annotation
	err := row.Scan(&a.ID, &a.Service, &a.Environment, &a.Kind, &a.Text, &a.Tags,
		&a.AuthorID, &a.AuthorName, &a.IncidentID, &a.OccurredAt, &a.EndsAt, &a.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.Annotation{}, model.ErrNotFound
	case err != nil:
		return model.Annotation{}, fmt.Errorf("scan annotation: %w", err)
	}
	return a, nil
}

func snapshotOrEmpty(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}
