package postgres

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// ErrorRuleStore reads and writes error detection rules.
type ErrorRuleStore struct {
	client *Client
}

func NewErrorRuleStore(c *Client) *ErrorRuleStore {
	return &ErrorRuleStore{client: c}
}

// maxErrorRules bounds the list. Every rule is checked against every failed
// span the collector receives, and an instance with hundreds of them is
// describing an SDK that sets its statuses wrongly, one case at a time.
const maxErrorRules = 200

// ErrorRules returns every rule, oldest first. Order matters: the first rule
// that matches a span is the one recorded on it.
func (s *ErrorRuleStore) ErrorRules(ctx context.Context) ([]model.ErrorRule, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT id, service_name, kind, match, message, note, created_by, created_at
FROM error_rules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list error rules: %w", err)
	}
	defer rows.Close()

	rules := []model.ErrorRule{}
	for rows.Next() {
		var rule model.ErrorRule
		if err := rows.Scan(&rule.ID, &rule.Service, &rule.Kind, &rule.Match, &rule.Message, &rule.Note,
			&rule.CreatedBy, &rule.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan error rule: %w", err)
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// CreateErrorRule adds a rule, or returns the one that already says the same
// thing.
func (s *ErrorRuleStore) CreateErrorRule(ctx context.Context, rule model.ErrorRule) (model.ErrorRule, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return model.ErrorRule{}, err
	}

	var count int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM error_rules").Scan(&count); err != nil {
		return model.ErrorRule{}, fmt.Errorf("count error rules: %w", err)
	}
	if count >= maxErrorRules {
		return model.ErrorRule{}, fmt.Errorf("%w: at most %d error rules", model.ErrInvalid, maxErrorRules)
	}

	var saved model.ErrorRule
	err := s.client.Pool.QueryRow(ctx, `
INSERT INTO error_rules (service_name, kind, match, message, note, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (service_name, kind, match, message) DO UPDATE SET note = error_rules.note
RETURNING id, service_name, kind, match, message, note, created_by, created_at`,
		rule.Service, rule.Kind, rule.Match, rule.Message, rule.Note, rule.CreatedBy).
		Scan(&saved.ID, &saved.Service, &saved.Kind, &saved.Match, &saved.Message, &saved.Note, &saved.CreatedBy, &saved.CreatedAt)
	if err != nil {
		return model.ErrorRule{}, fmt.Errorf("create error rule: %w", err)
	}
	return saved, nil
}

// DeleteErrorRule removes a rule. Spans already stored keep the status they
// were stored with; the next ones the collector receives are errors again.
func (s *ErrorRuleStore) DeleteErrorRule(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM error_rules WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete error rule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
