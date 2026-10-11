package postgres

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// Static transaction thresholds live beside the detection rules: both are how
// an operator tells HELIOS what a transaction is, rather than what it did.

// TransactionThresholds returns every transaction's thresholds.
func (s *TransactionRuleStore) TransactionThresholds(ctx context.Context) ([]model.TransactionThresholds, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT service_name, name, slow_ms, very_slow_ms, stalled_ms, updated_by, updated_at
FROM transaction_thresholds ORDER BY service_name, name`)
	if err != nil {
		return nil, fmt.Errorf("list transaction thresholds: %w", err)
	}
	defer rows.Close()

	out := []model.TransactionThresholds{}
	for rows.Next() {
		var t model.TransactionThresholds
		if err := rows.Scan(&t.Service, &t.Name, &t.SlowMs, &t.VerySlowMs, &t.StalledMs, &t.UpdatedBy, &t.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan transaction thresholds: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTransactionThresholds creates or replaces one transaction's thresholds.
func (s *TransactionRuleStore) SetTransactionThresholds(ctx context.Context, t model.TransactionThresholds) (model.TransactionThresholds, error) {
	t.Normalize()
	if err := t.Validate(); err != nil {
		return model.TransactionThresholds{}, err
	}
	var saved model.TransactionThresholds
	err := s.client.Pool.QueryRow(ctx, `
INSERT INTO transaction_thresholds (service_name, name, slow_ms, very_slow_ms, stalled_ms, updated_by)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (service_name, name) DO UPDATE SET
	slow_ms = excluded.slow_ms, very_slow_ms = excluded.very_slow_ms, stalled_ms = excluded.stalled_ms,
	updated_by = excluded.updated_by, updated_at = now()
RETURNING service_name, name, slow_ms, very_slow_ms, stalled_ms, updated_by, updated_at`,
		t.Service, t.Name, t.SlowMs, t.VerySlowMs, t.StalledMs, t.UpdatedBy).
		Scan(&saved.Service, &saved.Name, &saved.SlowMs, &saved.VerySlowMs, &saved.StalledMs, &saved.UpdatedBy, &saved.UpdatedAt)
	if err != nil {
		return model.TransactionThresholds{}, fmt.Errorf("set transaction thresholds: %w", err)
	}
	return saved, nil
}

// DeleteTransactionThresholds puts one transaction back on its baseline.
func (s *TransactionRuleStore) DeleteTransactionThresholds(ctx context.Context, service, name string) error {
	tag, err := s.client.Pool.Exec(ctx,
		"DELETE FROM transaction_thresholds WHERE service_name = $1 AND name = $2", service, name)
	if err != nil {
		return fmt.Errorf("delete transaction thresholds: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
