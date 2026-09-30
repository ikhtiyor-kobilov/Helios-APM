// Package clickhouse holds the HELIOS span store: connection, schema
// migrations, writers and queries.
package clickhouse

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/helios-io/helios/internal/config"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded migration files as a flat filesystem.
func Migrations() (fs.FS, error) {
	return fs.Sub(migrationFiles, "migrations")
}

// Client is a ClickHouse connection plus the database name it operates on.
type Client struct {
	Conn     driver.Conn
	Database string
}

// Connect dials ClickHouse over the native protocol.
//
// The database is not selected at dial time: migrations must be able to run
// before it exists. Queries name it explicitly.
func Connect(ctx context.Context, cfg config.ClickHouseConfig) (*Client, error) {
	conn, err := ch.Open(&ch.Options{
		Addr: []string{cfg.Addr},
		Auth: ch.Auth{
			Username: cfg.User,
			Password: cfg.Password,
		},
		DialTimeout:     cfg.DialTimeout,
		MaxOpenConns:    cfg.MaxOpenConns,
		MaxIdleConns:    cfg.MaxOpenConns / 2,
		ConnMaxLifetime: 10 * time.Minute,
		Compression:     &ch.Compression{Method: ch.CompressionLZ4},
		Settings: ch.Settings{
			// The collector inserts continuously; letting the server coalesce
			// batches keeps part count and merge pressure low.
			"async_insert": 1,
			// Wait for the flush. Returning before ClickHouse has the data
			// would make WriteSpans lie: the batcher drops the batch from the
			// WAL on success, so a "success" that is still sitting in an
			// in-memory async buffer is a silent data-loss window on crash.
			"wait_for_async_insert": 1,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("open clickhouse: %w", err)
	}

	if err := conn.Ping(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping clickhouse at %s: %w", cfg.Addr, err)
	}

	return &Client{Conn: conn, Database: cfg.Database}, nil
}

// batchedInsert turns async_insert off for one insert that is already a
// batch. The connection keeps it on for the small writes the API makes — a
// synthetic run, an uploaded profile — where server-side coalescing is what
// keeps the part count down. The collector's writers hand ClickHouse up to
// HELIOS_BATCH_MAX_SPANS rows at a time, and for those the async buffer only
// adds a wait: with wait_for_async_insert the insert returns when the buffer
// flushes, which under load was 2.7s on average and 6.9s at worst for 10,000
// spans, all of it with the batcher blocked and the ring filling behind it.
// A synchronous insert is acknowledged once the part is written, which is
// the same durability promise the async wait was there to keep.
func batchedInsert(ctx context.Context) context.Context {
	return ch.Context(ctx, ch.WithSettings(ch.Settings{"async_insert": 0}))
}

func (c *Client) Close() error {
	if c == nil || c.Conn == nil {
		return nil
	}
	return c.Conn.Close()
}
