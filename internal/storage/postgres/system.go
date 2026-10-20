package postgres

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// ControlPlaneStats is this process's pool and the database's two hang
// signals: the oldest open transaction and the requests waiting on a lock.
//
// Scoped to the current database: a server shared with something else should
// not page HELIOS's operators about another application's long report query.
func (c *Client) ControlPlaneStats(ctx context.Context) (model.ControlPlaneStats, error) {
	stat := c.Pool.Stat()
	out := model.ControlPlaneStats{
		PoolMax:       stat.MaxConns(),
		PoolTotal:     stat.TotalConns(),
		PoolAcquired:  stat.AcquiredConns(),
		PoolIdle:      stat.IdleConns(),
		EmptyAcquires: stat.EmptyAcquireCount(),
	}
	err := c.Pool.QueryRow(ctx, `SELECT
	coalesce(extract(epoch FROM max(now() - xact_start)), 0)::float8,
	(SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
	 WHERE NOT l.granted AND a.datname = current_database())
FROM pg_stat_activity
WHERE datname = current_database() AND state <> 'idle' AND xact_start IS NOT NULL AND pid <> pg_backend_pid()`,
	).Scan(&out.OldestTransactionSeconds, &out.WaitingLocks)
	if err != nil {
		return out, fmt.Errorf("query control plane stats: %w", err)
	}
	return out, nil
}
