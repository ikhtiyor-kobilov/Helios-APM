package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/storage/migrate"
)

// migrator adapts a ClickHouse connection to migrate.Driver.
type migrator struct {
	client *Client
}

// NewMigrator returns a migrate.Driver backed by this ClickHouse client.
func NewMigrator(c *Client) migrate.Driver { return &migrator{client: c} }

func (m *migrator) EnsureVersionTable(ctx context.Context) error {
	db := m.client.Database
	if err := m.client.Conn.Exec(ctx,
		fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s", quoteIdent(db))); err != nil {
		return fmt.Errorf("create database %s: %w", db, err)
	}

	// ReplacingMergeTree so a retried record cannot produce two rows for one
	// version; queries read FINAL.
	stmt := fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s.schema_migrations (
    version    Int32,
    name       String,
    checksum   String,
    applied_at DateTime DEFAULT now()
) ENGINE = ReplacingMergeTree(applied_at)
ORDER BY version`, quoteIdent(db))
	if err := m.client.Conn.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

func (m *migrator) AppliedVersions(ctx context.Context) (map[int]string, error) {
	rows, err := m.client.Conn.Query(ctx,
		fmt.Sprintf("SELECT version, checksum FROM %s.schema_migrations FINAL", quoteIdent(m.client.Database)))
	if err != nil {
		return nil, fmt.Errorf("query schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]string)
	for rows.Next() {
		var (
			version  int32
			checksum string
		)
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[int(version)] = checksum
	}
	return applied, rows.Err()
}

func (m *migrator) Exec(ctx context.Context, statement string) error {
	return m.client.Conn.Exec(ctx, m.qualify(statement))
}

func (m *migrator) RecordApplied(ctx context.Context, mig migrate.Migration) error {
	return m.client.Conn.Exec(ctx,
		fmt.Sprintf("INSERT INTO %s.schema_migrations (version, name, checksum) VALUES (?, ?, ?)",
			quoteIdent(m.client.Database)),
		int32(mig.Version), mig.Name, mig.Checksum())
}

// qualify rewrites the literal database name the migration files are written
// against, so a non-default HELIOS_CLICKHOUSE_DATABASE still works.
func (m *migrator) qualify(statement string) string {
	if m.client.Database == defaultDatabase {
		return statement
	}
	return strings.ReplaceAll(statement, defaultDatabase+".", quoteIdent(m.client.Database)+".")
}

const defaultDatabase = "helios"

// quoteIdent backtick-quotes an identifier. ClickHouse escapes an embedded
// backtick by doubling it.
func quoteIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
