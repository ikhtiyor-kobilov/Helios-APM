package postgres

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// TransactionRuleStore reads and writes transaction detection rules.
type TransactionRuleStore struct {
	client *Client
}

func NewTransactionRuleStore(c *Client) *TransactionRuleStore {
	return &TransactionRuleStore{client: c}
}

// maxTransactionRules bounds the list. Every rule is a predicate on every
// transaction read, and an instance with hundreds of them is describing its
// naming problem one transaction at a time.
const maxTransactionRules = 200

// TransactionRules returns every rule, oldest first.
func (s *TransactionRuleStore) TransactionRules(ctx context.Context) ([]model.TransactionRule, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT id, service_name, pattern, note, created_by, created_at
FROM transaction_rules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list transaction rules: %w", err)
	}
	defer rows.Close()

	rules := []model.TransactionRule{}
	for rows.Next() {
		var rule model.TransactionRule
		if err := rows.Scan(&rule.ID, &rule.Service, &rule.Pattern, &rule.Note,
			&rule.CreatedBy, &rule.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan transaction rule: %w", err)
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// CreateTransactionRule adds a rule, or returns the one that already says the
// same thing: excluding a transaction twice is what a double click does.
func (s *TransactionRuleStore) CreateTransactionRule(ctx context.Context, rule model.TransactionRule) (model.TransactionRule, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return model.TransactionRule{}, err
	}

	var count int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM transaction_rules").Scan(&count); err != nil {
		return model.TransactionRule{}, fmt.Errorf("count transaction rules: %w", err)
	}
	if count >= maxTransactionRules {
		return model.TransactionRule{}, fmt.Errorf("%w: at most %d transaction rules", model.ErrInvalid, maxTransactionRules)
	}

	var saved model.TransactionRule
	err := s.client.Pool.QueryRow(ctx, `
INSERT INTO transaction_rules (service_name, pattern, note, created_by)
VALUES ($1, $2, $3, $4)
ON CONFLICT (service_name, pattern) DO UPDATE SET note = transaction_rules.note
RETURNING id, service_name, pattern, note, created_by, created_at`,
		rule.Service, rule.Pattern, rule.Note, rule.CreatedBy).
		Scan(&saved.ID, &saved.Service, &saved.Pattern, &saved.Note, &saved.CreatedBy, &saved.CreatedAt)
	if err != nil {
		return model.TransactionRule{}, fmt.Errorf("create transaction rule: %w", err)
	}
	return saved, nil
}

// DeleteTransactionRule removes a rule; the transactions it excluded are
// listed again from the next read.
func (s *TransactionRuleStore) DeleteTransactionRule(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM transaction_rules WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete transaction rule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
