package postgres

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/storage/migrate"
)

// migrator adapts a pgx pool to migrate.Driver.
type migrator struct {
	client *Client
}

// NewMigrator returns a migrate.Driver backed by this Postgres client.
func NewMigrator(c *Client) migrate.Driver { return &migrator{client: c} }

func (m *migrator) EnsureVersionTable(ctx context.Context) error {
	const stmt = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER     PRIMARY KEY,
    name       TEXT        NOT NULL,
    checksum   TEXT        NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`
	if _, err := m.client.Pool.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

func (m *migrator) AppliedVersions(ctx context.Context) (map[int]string, error) {
	rows, err := m.client.Pool.Query(ctx, "SELECT version, checksum FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("query schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]string)
	for rows.Next() {
		var (
			version  int
			checksum string
		)
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[version] = checksum
	}
	return applied, rows.Err()
}

func (m *migrator) Exec(ctx context.Context, statement string) error {
	_, err := m.client.Pool.Exec(ctx, statement)
	return err
}

func (m *migrator) RecordApplied(ctx context.Context, mig migrate.Migration) error {
	_, err := m.client.Pool.Exec(ctx,
		`INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)
		 ON CONFLICT (version) DO UPDATE SET name = EXCLUDED.name, checksum = EXCLUDED.checksum`,
		mig.Version, mig.Name, mig.Checksum())
	return err
}
