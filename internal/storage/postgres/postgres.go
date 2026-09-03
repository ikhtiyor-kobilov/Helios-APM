// Package postgres holds the HELIOS control plane store: identity, SLOs, alert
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

	"github.com/helios-io/helios/internal/config"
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
}

// Connect opens the control-plane pool and verifies it is reachable.
func Connect(ctx context.Context, cfg config.PostgresConfig) (*Client, error) {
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
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres at %s:%d: %w", cfg.Host, cfg.Port, err)
	}

	return &Client{Pool: pool}, nil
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
