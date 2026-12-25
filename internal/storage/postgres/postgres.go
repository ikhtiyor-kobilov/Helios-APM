// Package postgres holds the SIRIUS control plane store: identity, SLOs, alert
// rules, incidents, baseline model state and the change-event log.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sirius-io/sirius/internal/config"
	"github.com/sirius-io/sirius/internal/secretbox"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded migration files as a flat filesystem.
func Migrations() (fs.FS, error) {
	return fs.Sub(migrationFiles, "migrations")
}

// Client wraps a pgx connection pool.
type Client struct {
	Pool *pgxpool.Pool
	// secrets encrypts the values SIRIUS has to read back (secrets.go).
	secrets *secretbox.Box
}

// Connect opens the control-plane pool and verifies it is reachable.
func Connect(ctx context.Context, cfg config.PostgresConfig) (*Client, error) {
	client, err := Open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, cfg); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

// Open builds the control-plane pool without dialling it. The pool connects
// on first use and again after every outage, so a process that starts while
// PostgreSQL is still coming up recovers on its own once it answers. Only a
// configuration that cannot be parsed is an error here.
func Open(ctx context.Context, cfg config.PostgresConfig) (*Client, error) {
	secrets, err := secretbox.Parse(cfg.SecretsKey)
	if err != nil {
		return nil, fmt.Errorf("SIRIUS_SECRETS_KEY: %w", err)
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("parse postgres dsn: %w", err)
	}
	poolCfg.MaxConns = int32(cfg.MaxConns)
	poolCfg.MaxConnLifetime = time.Hour
	poolCfg.MaxConnIdleTime = 10 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	return &Client{Pool: pool, secrets: secrets}, nil
}

// Ping reports whether the control plane answers now, naming where it looked.
func (c *Client) Ping(ctx context.Context, cfg config.PostgresConfig) error {
	if err := c.Pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres at %s:%d: %w", cfg.Host, cfg.Port, err)
	}
	return nil
}

// isUniqueViolation reports whether an error is PostgreSQL refusing a duplicate.
//
// It is here rather than at each call site so a store returns model.ErrConflict
// — which the API already turns into a 409 — instead of a driver error that
// becomes a 500 and tells the caller nothing they can act on.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode
}

// uniqueViolationCode is SQLSTATE 23505.
const uniqueViolationCode = "23505"

func (c *Client) Close() {
	if c != nil && c.Pool != nil {
		c.Pool.Close()
	}
}
