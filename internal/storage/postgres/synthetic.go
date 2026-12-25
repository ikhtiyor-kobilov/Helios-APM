package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/synthetic"
)

// SyntheticStore keeps synthetic checks and their results.
type SyntheticStore struct{ client *Client }

func NewSyntheticStore(c *Client) *SyntheticStore { return &SyntheticStore{client: c} }

var _ synthetic.Store = (*SyntheticStore)(nil)

// The table is migration 015's, so its column names are that design's:
// expect_body is Contains, service and environment are unprefixed.
const checkColumns = `id, name, url, method, expect_status, expect_body, interval_seconds, timeout_ms,
	enabled, service, environment`

func (s *SyntheticStore) Checks(ctx context.Context) ([]synthetic.Check, error) {
	return s.checks(ctx, "SELECT "+checkColumns+" FROM synthetic_checks ORDER BY name")
}

func (s *SyntheticStore) EnabledChecks(ctx context.Context) ([]synthetic.Check, error) {
	return s.checks(ctx, "SELECT "+checkColumns+" FROM synthetic_checks WHERE enabled ORDER BY id")
}

func (s *SyntheticStore) checks(ctx context.Context, sql string) ([]synthetic.Check, error) {
	rows, err := s.client.Pool.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("list synthetic checks: %w", err)
	}
	defer rows.Close()
	checks := make([]synthetic.Check, 0, 8)
	for rows.Next() {
		check, err := scanCheck(rows)
		if err != nil {
			return nil, err
		}
		checks = append(checks, check)
	}
	return checks, rows.Err()
}

func (s *SyntheticStore) Check(ctx context.Context, id int64) (synthetic.Check, error) {
	return scanCheck(s.client.Pool.QueryRow(ctx, "SELECT "+checkColumns+" FROM synthetic_checks WHERE id = $1", id))
}

func (s *SyntheticStore) SaveCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error) {
	var row pgx.Row
	if c.ID > 0 {
		row = s.client.Pool.QueryRow(ctx, `
UPDATE synthetic_checks SET name = $2, url = $3, method = $4, expect_status = $5, expect_body = $6,
	interval_seconds = $7, timeout_ms = $8, enabled = $9, service = $10, environment = $11, updated_at = now()
WHERE id = $1 RETURNING `+checkColumns,
			c.ID, c.Name, c.URL, c.Method, c.ExpectStatus, c.Contains, c.IntervalSeconds, c.TimeoutMS,
			c.Enabled, c.Service, c.Environment)
	} else {
		row = s.client.Pool.QueryRow(ctx, `
INSERT INTO synthetic_checks (name, url, method, expect_status, expect_body, interval_seconds, timeout_ms,
	enabled, service, environment)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+checkColumns,
			c.Name, c.URL, c.Method, c.ExpectStatus, c.Contains, c.IntervalSeconds, c.TimeoutMS,
			c.Enabled, c.Service, c.Environment)
	}
	saved, err := scanCheck(row)
	if err != nil && isUniqueViolation(err) {
		return synthetic.Check{}, model.ErrConflict
	}
	return saved, err
}

func (s *SyntheticStore) DeleteCheck(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM synthetic_checks WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete synthetic check %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func (s *SyntheticStore) LastRuns(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT check_id, max(at) FROM synthetic_results GROUP BY check_id")
	if err != nil {
		return nil, fmt.Errorf("read last synthetic runs: %w", err)
	}
	defer rows.Close()
	last := map[int64]time.Time{}
	for rows.Next() {
		var (
			id int64
			at time.Time
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("scan last synthetic run: %w", err)
		}
		last[id] = at
	}
	return last, rows.Err()
}

func (s *SyntheticStore) RecordResult(ctx context.Context, r synthetic.Result) error {
	_, err := s.client.Pool.Exec(ctx, `
INSERT INTO synthetic_results (check_id, at, ok, status, duration_ms, error, cert_expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		r.CheckID, r.At, r.OK, r.Status, r.DurationMS, r.Error, r.CertExpiresAt)
	if err != nil {
		return fmt.Errorf("record synthetic result: %w", err)
	}
	return nil
}

func (s *SyntheticStore) TrimResults(ctx context.Context, before time.Time) error {
	if _, err := s.client.Pool.Exec(ctx, "DELETE FROM synthetic_results WHERE at < $1", before); err != nil {
		return fmt.Errorf("trim synthetic results: %w", err)
	}
	return nil
}

// Results is one check's runs, newest first.
func (s *SyntheticStore) Results(ctx context.Context, checkID int64, limit int) ([]synthetic.Result, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT check_id, at, ok, status, duration_ms, error, cert_expires_at FROM synthetic_results
WHERE check_id = $1 ORDER BY at DESC LIMIT $2`, checkID, limit)
	if err != nil {
		return nil, fmt.Errorf("list synthetic results: %w", err)
	}
	defer rows.Close()
	results := make([]synthetic.Result, 0, limit)
	for rows.Next() {
		var r synthetic.Result
		if err := rows.Scan(&r.CheckID, &r.At, &r.OK, &r.Status, &r.DurationMS, &r.Error, &r.CertExpiresAt); err != nil {
			return nil, fmt.Errorf("scan synthetic result: %w", err)
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

// Summaries is every check's record since a moment, with its latest run.
func (s *SyntheticStore) Summaries(ctx context.Context, since time.Time) (map[int64]synthetic.Summary, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT check_id, count(*), count(*) FILTER (WHERE NOT ok), avg(duration_ms),
	(array_agg(at ORDER BY at DESC))[1], (array_agg(ok ORDER BY at DESC))[1],
	(array_agg(status ORDER BY at DESC))[1], (array_agg(error ORDER BY at DESC))[1],
	(array_agg(cert_expires_at ORDER BY at DESC) FILTER (WHERE cert_expires_at IS NOT NULL))[1]
FROM synthetic_results WHERE at >= $1 GROUP BY check_id`, since)
	if err != nil {
		return nil, fmt.Errorf("summarise synthetic results: %w", err)
	}
	defer rows.Close()
	out := map[int64]synthetic.Summary{}
	for rows.Next() {
		var sum synthetic.Summary
		if err := rows.Scan(&sum.CheckID, &sum.Runs, &sum.Failures, &sum.AvgMS,
			&sum.LastAt, &sum.LastOK, &sum.LastStatus, &sum.LastError, &sum.CertExpiresAt); err != nil {
			return nil, fmt.Errorf("scan synthetic summary: %w", err)
		}
		out[sum.CheckID] = sum
	}
	return out, rows.Err()
}

// Availability counts a check's passing and total runs in a window, for the
// alert evaluator.
func (s *SyntheticStore) Availability(ctx context.Context, checkID int64, from, to time.Time) (ok, total int, err error) {
	err = s.client.Pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE ok), count(*) FROM synthetic_results WHERE check_id = $1 AND at >= $2 AND at < $3`,
		checkID, from, to).Scan(&ok, &total)
	if err != nil {
		return 0, 0, fmt.Errorf("read synthetic availability: %w", err)
	}
	return ok, total, nil
}

// SyntheticLockKey is the prober's lock: one replica runs the checks.
const SyntheticLockKey int64 = 0x48454C494F5306

func (s *SyntheticStore) Lock() *AdvisoryLock { return NewAdvisoryLock(s.client, SyntheticLockKey) }

func scanCheck(row scanner) (synthetic.Check, error) {
	var c synthetic.Check
	err := row.Scan(&c.ID, &c.Name, &c.URL, &c.Method, &c.ExpectStatus, &c.Contains, &c.IntervalSeconds,
		&c.TimeoutMS, &c.Enabled, &c.Service, &c.Environment)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return synthetic.Check{}, model.ErrNotFound
	case err != nil:
		return synthetic.Check{}, fmt.Errorf("scan synthetic check: %w", err)
	}
	return c, nil
}
