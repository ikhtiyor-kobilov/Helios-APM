package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/synthetic"
)

// SyntheticStore keeps the synthetic check definitions and each one's last run.
type SyntheticStore struct {
	client *Client
}

func NewSyntheticStore(c *Client) *SyntheticStore { return &SyntheticStore{client: c} }

var _ synthetic.Store = (*SyntheticStore)(nil)

// SyntheticLockKey is the runner's leader lock, distinct from the evaluator's
// and the investigator's so the three loops can land on different replicas.
const SyntheticLockKey int64 = 0x48454C494F5303

// ReportLockKey is the weekly report's lock: one replica sends it.
const ReportLockKey int64 = 0x48454C494F5304

// ReportLock is the lock the weekly report runner should hold. It hangs off
// this store only because the store already holds a client.
func (s *SyntheticStore) ReportLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, ReportLockKey)
}

// RunnerLock is the lock this store's runner should hold.
func (s *SyntheticStore) RunnerLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, SyntheticLockKey)
}

// maxSyntheticChecks bounds the list. Two hundred checks at the thirty-second
// floor is already a request every 150ms from one process.
const maxSyntheticChecks = 200

const syntheticColumns = `id, name, url, method, expect_status, expect_body, interval_seconds,
	timeout_ms, service, environment, enabled,
	last_run_at, last_duration_ms, last_status, last_ok, last_error,
	created_at, updated_at`

func scanSynthetic(row pgx.Row) (synthetic.Check, error) {
	var (
		c        synthetic.Check
		lastAt   *time.Time
		lastMs   *int64
		lastCode *int
		lastOK   *bool
		lastErr  *string
	)
	if err := row.Scan(&c.ID, &c.Name, &c.URL, &c.Method, &c.ExpectStatus, &c.ExpectBody,
		&c.IntervalSeconds, &c.TimeoutMs, &c.Service, &c.Environment, &c.Enabled,
		&lastAt, &lastMs, &lastCode, &lastOK, &lastErr, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return synthetic.Check{}, err
	}
	if lastAt != nil {
		r := synthetic.Result{At: *lastAt}
		if lastMs != nil {
			r.DurationMs = *lastMs
		}
		if lastCode != nil {
			r.Status = *lastCode
		}
		if lastOK != nil {
			r.OK = *lastOK
		}
		if lastErr != nil {
			r.Error = *lastErr
		}
		c.Last = &r
	}
	return c, nil
}

// Checks lists every check, by name.
func (s *SyntheticStore) Checks(ctx context.Context) ([]synthetic.Check, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+syntheticColumns+" FROM synthetic_checks ORDER BY lower(name)")
	if err != nil {
		return nil, fmt.Errorf("list synthetic checks: %w", err)
	}
	defer rows.Close()
	checks := []synthetic.Check{}
	for rows.Next() {
		c, err := scanSynthetic(rows)
		if err != nil {
			return nil, fmt.Errorf("scan synthetic check: %w", err)
		}
		checks = append(checks, c)
	}
	return checks, rows.Err()
}

// Check reads one.
func (s *SyntheticStore) Check(ctx context.Context, id int64) (synthetic.Check, error) {
	c, err := scanSynthetic(s.client.Pool.QueryRow(ctx,
		"SELECT "+syntheticColumns+" FROM synthetic_checks WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return synthetic.Check{}, model.ErrNotFound
	}
	return c, err
}

// CreateCheck stores a new check.
func (s *SyntheticStore) CreateCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error) {
	c.Normalise()
	if err := c.Validate(); err != nil {
		return synthetic.Check{}, err
	}
	var count int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM synthetic_checks").Scan(&count); err != nil {
		return synthetic.Check{}, fmt.Errorf("count synthetic checks: %w", err)
	}
	if count >= maxSyntheticChecks {
		return synthetic.Check{}, fmt.Errorf("%w: at most %d synthetic checks", model.ErrInvalid, maxSyntheticChecks)
	}

	saved, err := scanSynthetic(s.client.Pool.QueryRow(ctx, `
INSERT INTO synthetic_checks (name, url, method, expect_status, expect_body, interval_seconds,
	timeout_ms, service, environment, enabled)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING `+syntheticColumns,
		c.Name, c.URL, c.Method, c.ExpectStatus, c.ExpectBody, c.IntervalSeconds,
		c.TimeoutMs, c.Service, c.Environment, c.Enabled))
	if err != nil && isUniqueViolation(err) {
		return synthetic.Check{}, model.ErrConflict
	}
	return saved, err
}

// UpdateCheck replaces a check's definition. The last run is kept: changing
// the timeout does not make the endpoint's history disappear.
func (s *SyntheticStore) UpdateCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error) {
	c.Normalise()
	if err := c.Validate(); err != nil {
		return synthetic.Check{}, err
	}
	saved, err := scanSynthetic(s.client.Pool.QueryRow(ctx, `
UPDATE synthetic_checks SET name = $2, url = $3, method = $4, expect_status = $5, expect_body = $6,
	interval_seconds = $7, timeout_ms = $8, service = $9, environment = $10, enabled = $11,
	updated_at = now()
WHERE id = $1
RETURNING `+syntheticColumns,
		c.ID, c.Name, c.URL, c.Method, c.ExpectStatus, c.ExpectBody, c.IntervalSeconds,
		c.TimeoutMs, c.Service, c.Environment, c.Enabled))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return synthetic.Check{}, model.ErrNotFound
	case err != nil && isUniqueViolation(err):
		return synthetic.Check{}, model.ErrConflict
	}
	return saved, err
}

// DeleteCheck removes a check. Its spans stay: they are history, and they age
// out with every other span.
func (s *SyntheticStore) DeleteCheck(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM synthetic_checks WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete synthetic check: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// RecordResult keeps a check's latest run.
func (s *SyntheticStore) RecordResult(ctx context.Context, id int64, r synthetic.Result) error {
	_, err := s.client.Pool.Exec(ctx, `
UPDATE synthetic_checks SET last_run_at = $2, last_duration_ms = $3, last_status = $4,
	last_ok = $5, last_error = $6
WHERE id = $1`, id, r.At.UTC(), r.DurationMs, r.Status, r.OK, r.Error)
	if err != nil {
		return fmt.Errorf("record synthetic result: %w", err)
	}
	return nil
}
