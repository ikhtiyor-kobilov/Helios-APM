package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// The SLO definitions. The table has existed since phase 0 and is finally
// written to: a promise is control-plane data, not telemetry, so it lives here
// and the counts that judge it live in ClickHouse.

const sloColumns = `id, name, service_name, deployment_env, operation, subject, sli_kind,
	latency_threshold_ms, objective, window_days, is_enabled, origin, created_at, updated_at`

// SLOStore reads and writes slo_definitions.
type SLOStore struct {
	client *Client
}

func NewSLOStore(c *Client) *SLOStore { return &SLOStore{client: c} }

// SLOs lists every objective, the enabled ones first and then by name, which is
// the order the console shows them in.
func (s *SLOStore) SLOs(ctx context.Context) ([]slo.Objective, error) {
	rows, err := s.client.Pool.Query(ctx,
		"SELECT "+sloColumns+" FROM slo_definitions ORDER BY is_enabled DESC, service_name, name")
	if err != nil {
		return nil, fmt.Errorf("list slos: %w", err)
	}
	defer rows.Close()

	objectives := make([]slo.Objective, 0, 16)
	for rows.Next() {
		objective, err := scanSLO(rows)
		if err != nil {
			return nil, err
		}
		objectives = append(objectives, objective)
	}
	return objectives, rows.Err()
}

// EnabledSLOs is what the evaluator reads: a disabled objective still has a
// budget worth looking at in the console, but nothing may fire on it.
func (s *SLOStore) EnabledSLOs(ctx context.Context) ([]slo.Objective, error) {
	all, err := s.SLOs(ctx)
	if err != nil {
		return nil, err
	}
	enabled := make([]slo.Objective, 0, len(all))
	for _, objective := range all {
		if objective.Enabled {
			enabled = append(enabled, objective)
		}
	}
	return enabled, nil
}

// SLO reads one, answering model.ErrNotFound rather than a driver error.
func (s *SLOStore) SLO(ctx context.Context, id int64) (slo.Objective, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+sloColumns+" FROM slo_definitions WHERE id = $1", id)
	return scanSLO(row)
}

// SaveSLO inserts or updates. The unique key is (service, environment, name),
// so renaming an objective is an update and re-adding a deleted one is an
// insert, which is what somebody typing into the form expects.
func (s *SLOStore) SaveSLO(ctx context.Context, objective slo.Objective) (slo.Objective, error) {
	if err := objective.Validate(); err != nil {
		return slo.Objective{}, err
	}

	var row pgx.Row
	if objective.ID > 0 {
		row = s.client.Pool.QueryRow(ctx, `
UPDATE slo_definitions SET
	name = $2, service_name = $3, deployment_env = $4, operation = $5, subject = $6, sli_kind = $7,
	latency_threshold_ms = $8, objective = $9, window_days = $10, is_enabled = $11,
	updated_at = now()
WHERE id = $1
RETURNING `+sloColumns,
			objective.ID, objective.Name, objective.Service, objective.Environment, objective.Operation,
			string(objective.Subject.OrDefault()), string(objective.Kind), objective.LatencyThresholdMs, objective.Target,
			objective.WindowDays, objective.Enabled)
	} else {
		row = s.client.Pool.QueryRow(ctx, `
INSERT INTO slo_definitions (name, service_name, deployment_env, operation, subject, sli_kind,
	latency_threshold_ms, objective, window_days, is_enabled, origin)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING `+sloColumns,
			objective.Name, objective.Service, objective.Environment, objective.Operation,
			string(objective.Subject.OrDefault()), string(objective.Kind), objective.LatencyThresholdMs, objective.Target,
			objective.WindowDays, objective.Enabled, originOrManual(string(objective.Origin)))
	}
	return scanSLO(row)
}

// DeleteSLO removes one. The alert_rules foreign key is ON DELETE CASCADE, so a
// burn rule watching this objective goes with it — a rule pointing at an
// objective that no longer exists could only ever error on every tick.
func (s *SLOStore) DeleteSLO(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM slo_definitions WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete slo %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func scanSLO(row scanner) (slo.Objective, error) {
	var (
		objective             slo.Objective
		subject, kind, origin string
		createdAt, updatedAt  time.Time
	)
	err := row.Scan(&objective.ID, &objective.Name, &objective.Service, &objective.Environment,
		&objective.Operation, &subject, &kind, &objective.LatencyThresholdMs, &objective.Target,
		&objective.WindowDays, &objective.Enabled, &origin, &createdAt, &updatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return slo.Objective{}, model.ErrNotFound
	case err != nil:
		return slo.Objective{}, fmt.Errorf("scan slo: %w", err)
	}
	objective.Subject = slo.Subject(subject).OrDefault()
	objective.Kind = slo.Kind(kind)
	objective.Origin = slo.Origin(origin)
	return objective, nil
}
