package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// DiagnosticSessionStore reads and writes diagnostic sessions.
type DiagnosticSessionStore struct {
	client *Client
}

func NewDiagnosticSessionStore(c *Client) *DiagnosticSessionStore {
	return &DiagnosticSessionStore{client: c}
}

// maxActiveSessions bounds what can run at once. Each one overrides the
// sampler's budget for a transaction; twenty at a time is an incident room,
// more is sampling switched off one transaction at a time.
const maxActiveSessions = 20

const diagnosticSessionColumns = `id, service_name, transaction_name, note, starts_at, ends_at, created_by`

func scanSessions(ctx context.Context, c *Client, query string, args ...any) ([]model.DiagnosticSession, error) {
	rows, err := c.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list diagnostic sessions: %w", err)
	}
	defer rows.Close()
	sessions := []model.DiagnosticSession{}
	for rows.Next() {
		var s model.DiagnosticSession
		if err := rows.Scan(&s.ID, &s.Service, &s.Transaction, &s.Note, &s.StartsAt, &s.EndsAt, &s.CreatedBy); err != nil {
			return nil, fmt.Errorf("scan diagnostic session: %w", err)
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

// ActiveDiagnosticSessions is what the collector's sampler applies: every
// session that has not ended.
func (s *DiagnosticSessionStore) ActiveDiagnosticSessions(ctx context.Context) ([]model.DiagnosticSession, error) {
	return scanSessions(ctx, s.client,
		`SELECT `+diagnosticSessionColumns+` FROM diagnostic_sessions WHERE ends_at > now() ORDER BY id`)
}

// DiagnosticSessions lists the sessions running or ended since `since`,
// newest first.
func (s *DiagnosticSessionStore) DiagnosticSessions(ctx context.Context, since time.Time) ([]model.DiagnosticSession, error) {
	return scanSessions(ctx, s.client,
		`SELECT `+diagnosticSessionColumns+` FROM diagnostic_sessions WHERE ends_at > $1 ORDER BY starts_at DESC, id DESC LIMIT 200`, since)
}

// StartDiagnosticSession starts a session now, for its Minutes. A session
// already running for the same transaction is extended rather than
// duplicated: two people chasing one complaint want one session.
func (s *DiagnosticSessionStore) StartDiagnosticSession(ctx context.Context, session model.DiagnosticSession) (model.DiagnosticSession, error) {
	session.Normalize()
	if err := session.Validate(); err != nil {
		return model.DiagnosticSession{}, err
	}
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialized, so two starts at once cannot both pass the cap or both
	// insert where one should extend.
	if _, err := tx.Exec(ctx, "LOCK TABLE diagnostic_sessions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("lock diagnostic sessions: %w", err)
	}
	interval := fmt.Sprintf("%d minutes", session.Minutes)

	rows, err := tx.Query(ctx, `
UPDATE diagnostic_sessions SET ends_at = GREATEST(ends_at, now() + $3::interval)
WHERE service_name = $1 AND transaction_name = $2 AND ends_at > now()
RETURNING `+diagnosticSessionColumns, session.Service, session.Transaction, interval)
	if err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("extend diagnostic session: %w", err)
	}
	var extended []model.DiagnosticSession
	for rows.Next() {
		var e model.DiagnosticSession
		if err := rows.Scan(&e.ID, &e.Service, &e.Transaction, &e.Note, &e.StartsAt, &e.EndsAt, &e.CreatedBy); err != nil {
			rows.Close()
			return model.DiagnosticSession{}, fmt.Errorf("scan diagnostic session: %w", err)
		}
		extended = append(extended, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("extend diagnostic session: %w", err)
	}
	if len(extended) > 0 {
		if err := tx.Commit(ctx); err != nil {
			return model.DiagnosticSession{}, fmt.Errorf("commit: %w", err)
		}
		return extended[0], nil
	}

	var active int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM diagnostic_sessions WHERE ends_at > now()").Scan(&active); err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("count diagnostic sessions: %w", err)
	}
	if active >= maxActiveSessions {
		return model.DiagnosticSession{}, fmt.Errorf("%w: at most %d diagnostic sessions run at once", model.ErrInvalid, maxActiveSessions)
	}

	var saved model.DiagnosticSession
	err = tx.QueryRow(ctx, `
INSERT INTO diagnostic_sessions (service_name, transaction_name, note, ends_at, created_by)
VALUES ($1, $2, $3, now() + $4::interval, $5)
RETURNING `+diagnosticSessionColumns,
		session.Service, session.Transaction, session.Note, interval, session.CreatedBy).
		Scan(&saved.ID, &saved.Service, &saved.Transaction, &saved.Note, &saved.StartsAt, &saved.EndsAt, &saved.CreatedBy)
	if err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("start diagnostic session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.DiagnosticSession{}, fmt.Errorf("commit: %w", err)
	}
	return saved, nil
}

// StopDiagnosticSession ends a running session now. The row stays, so the
// console can still say it ran.
func (s *DiagnosticSessionStore) StopDiagnosticSession(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx,
		`UPDATE diagnostic_sessions SET ends_at = GREATEST(starts_at + interval '1 microsecond', now())
		 WHERE id = $1 AND ends_at > now()`, id)
	if err != nil {
		return fmt.Errorf("stop diagnostic session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
