package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
)

// policyDefinition is the JSONB half of a policy: everything but the columns.
type policyDefinition struct {
	Severities   []alerting.Severity `json:"severities,omitempty"`
	Services     []string            `json:"services,omitempty"`
	Environments []string            `json:"environments,omitempty"`
	Kinds        []alerting.Kind     `json:"kinds,omitempty"`
	ChannelIDs   []int64             `json:"channel_ids,omitempty"`
}

const policyColumns = `id, name, is_enabled, definition`

var _ alerting.Policies = (*AlertStore)(nil)

func (s *AlertStore) Policies(ctx context.Context) ([]alerting.Policy, error) {
	return s.policies(ctx, "SELECT "+policyColumns+" FROM alert_policies ORDER BY name")
}

func (s *AlertStore) EnabledPolicies(ctx context.Context) ([]alerting.Policy, error) {
	return s.policies(ctx, "SELECT "+policyColumns+" FROM alert_policies WHERE is_enabled ORDER BY name")
}

func (s *AlertStore) policies(ctx context.Context, sql string) ([]alerting.Policy, error) {
	rows, err := s.client.Pool.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("list alert policies: %w", err)
	}
	defer rows.Close()

	policies := make([]alerting.Policy, 0, 8)
	for rows.Next() {
		policy, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		policies = append(policies, policy)
	}
	return policies, rows.Err()
}

func (s *AlertStore) SavePolicy(ctx context.Context, policy alerting.Policy) (alerting.Policy, error) {
	definition, err := json.Marshal(policyDefinition{
		Severities: policy.Severities, Services: policy.Services, Environments: policy.Environments,
		Kinds: policy.Kinds, ChannelIDs: policy.ChannelIDs,
	})
	if err != nil {
		return alerting.Policy{}, fmt.Errorf("encode alert policy: %w", err)
	}

	var row pgx.Row
	if policy.ID > 0 {
		row = s.client.Pool.QueryRow(ctx, `
UPDATE alert_policies SET name = $2, is_enabled = $3, definition = $4
WHERE id = $1 RETURNING `+policyColumns, policy.ID, policy.Name, policy.Enabled, definition)
	} else {
		row = s.client.Pool.QueryRow(ctx, `
INSERT INTO alert_policies (name, is_enabled, definition)
VALUES ($1, $2, $3) RETURNING `+policyColumns, policy.Name, policy.Enabled, definition)
	}
	saved, err := scanPolicy(row)
	if err != nil && isUniqueViolation(err) {
		return alerting.Policy{}, model.ErrConflict
	}
	return saved, err
}

func (s *AlertStore) DeletePolicy(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM alert_policies WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete alert policy %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func scanPolicy(row scanner) (alerting.Policy, error) {
	var (
		policy     alerting.Policy
		definition []byte
	)
	err := row.Scan(&policy.ID, &policy.Name, &policy.Enabled, &definition)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return alerting.Policy{}, model.ErrNotFound
	case err != nil:
		return alerting.Policy{}, fmt.Errorf("scan alert policy: %w", err)
	}
	var d policyDefinition
	if err := json.Unmarshal(definition, &d); err != nil {
		return alerting.Policy{}, fmt.Errorf("decode alert policy %d: %w", policy.ID, err)
	}
	policy.Severities, policy.Services, policy.Environments = d.Severities, d.Services, d.Environments
	policy.Kinds, policy.ChannelIDs = d.Kinds, d.ChannelIDs
	return policy, nil
}
