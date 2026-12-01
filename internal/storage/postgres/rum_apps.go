package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/rum"
)

// RUMAppStore keeps the real-user-monitoring apps (migration 034). The API
// writes them; the collector reads them to admit a public key.
type RUMAppStore struct{ client *Client }

func NewRUMAppStore(c *Client) *RUMAppStore { return &RUMAppStore{client: c} }

const rumAppColumns = `id, name, platform, public_key, allowed_origins, sample_rate, enabled, console,
	created_at, created_by`

// RUMApps lists every app by name.
func (s *RUMAppStore) RUMApps(ctx context.Context) ([]rum.App, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+rumAppColumns+" FROM rum_apps ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list rum apps: %w", err)
	}
	defer rows.Close()
	apps := []rum.App{}
	for rows.Next() {
		app, err := scanRUMApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, app)
	}
	return apps, rows.Err()
}

// RUMApp returns one app, or model.ErrNotFound.
func (s *RUMAppStore) RUMApp(ctx context.Context, id int64) (rum.App, error) {
	return scanRUMApp(s.client.Pool.QueryRow(ctx, "SELECT "+rumAppColumns+" FROM rum_apps WHERE id = $1", id))
}

// RUMAppByName returns one app by its name, or model.ErrNotFound.
func (s *RUMAppStore) RUMAppByName(ctx context.Context, name string) (rum.App, error) {
	return scanRUMApp(s.client.Pool.QueryRow(ctx, "SELECT "+rumAppColumns+" FROM rum_apps WHERE name = $1", name))
}

// ConsoleRUMApp returns the app the console reports to, or model.ErrNotFound.
func (s *RUMAppStore) ConsoleRUMApp(ctx context.Context) (rum.App, error) {
	return scanRUMApp(s.client.Pool.QueryRow(ctx, "SELECT "+rumAppColumns+" FROM rum_apps WHERE console"))
}

// CreateRUMApp stores a new app with the key it was given. A taken name or
// key is model.ErrConflict.
func (s *RUMAppStore) CreateRUMApp(ctx context.Context, a rum.App) (rum.App, error) {
	return s.write(ctx, func(tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `
INSERT INTO rum_apps (name, platform, public_key, allowed_origins, sample_rate, enabled, console, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+rumAppColumns,
			a.Name, string(a.Platform), a.PublicKey, nonNilStrings(a.AllowedOrigins), a.SampleRate, a.Enabled,
			a.Console, a.CreatedBy)
	}, a.Console)
}

// UpdateRUMApp rewrites what a person may change: origins, sample rate,
// enabled and console. The name and platform are fixed at creation, since
// the name is already on every row the app sent.
func (s *RUMAppStore) UpdateRUMApp(ctx context.Context, a rum.App) (rum.App, error) {
	return s.write(ctx, func(tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, `
UPDATE rum_apps SET allowed_origins = $2, sample_rate = $3, enabled = $4, console = $5
WHERE id = $1 RETURNING `+rumAppColumns,
			a.ID, nonNilStrings(a.AllowedOrigins), a.SampleRate, a.Enabled, a.Console)
	}, a.Console)
}

// RotateRUMKey gives an app a new key. The old one stops working when the
// collector next refreshes its cache.
func (s *RUMAppStore) RotateRUMKey(ctx context.Context, id int64, key string) (rum.App, error) {
	return s.write(ctx, func(tx pgx.Tx) pgx.Row {
		return tx.QueryRow(ctx, "UPDATE rum_apps SET public_key = $2 WHERE id = $1 RETURNING "+rumAppColumns, id, key)
	}, false)
}

// DeleteRUMApp removes an app. Its data stays until its retention ends.
func (s *RUMAppStore) DeleteRUMApp(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM rum_apps WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete rum app %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// write runs one statement in a transaction that first takes the console
// flag off every other app when this one claims it: there is one console app,
// and choosing a new one is how the old one stops being it.
func (s *RUMAppStore) write(ctx context.Context, stmt func(pgx.Tx) pgx.Row, claimsConsole bool) (rum.App, error) {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return rum.App{}, fmt.Errorf("rum app: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if claimsConsole {
		if _, err := tx.Exec(ctx, "UPDATE rum_apps SET console = false WHERE console"); err != nil {
			return rum.App{}, fmt.Errorf("rum app: release console: %w", err)
		}
	}
	app, err := scanRUMApp(stmt(tx))
	if err != nil {
		if isUniqueViolation(err) {
			return rum.App{}, model.ErrConflict
		}
		return rum.App{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return rum.App{}, fmt.Errorf("rum app: commit: %w", err)
	}
	return app, nil
}

func scanRUMApp(row pgx.Row) (rum.App, error) {
	var (
		a        rum.App
		platform string
		rate     float32
	)
	err := row.Scan(&a.ID, &a.Name, &platform, &a.PublicKey, &a.AllowedOrigins, &rate, &a.Enabled, &a.Console,
		&a.CreatedAt, &a.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return rum.App{}, model.ErrNotFound
	}
	if err != nil {
		return rum.App{}, err
	}
	a.Platform = rum.Platform(platform)
	// REAL is float32; rounding it back keeps 0.1 from reading as
	// 0.10000000149.
	a.SampleRate = float64(int64(float64(rate)*1e6+0.5)) / 1e6
	if a.AllowedOrigins == nil {
		a.AllowedOrigins = []string{}
	}
	return a, nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
