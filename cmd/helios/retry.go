package main

import (
	"context"
	"log/slog"
	"time"
)

// migrateBackoff is how long the migrate command waits between attempts.
//
// On a first boot the stores report healthy before they can take a schema:
// PostgreSQL's image answers pg_isready from the temporary server it runs the
// init scripts on, then restarts, and a migration that connected in between
// fails on a closed connection. The one-shot container then exits 1, the API
// — which waits for it — never starts, and the stack looks broken until
// somebody runs it again by hand. Retrying here costs at most a minute and a
// half of a boot that was going to fail. Migrations are idempotent (each is
// recorded once applied, and the DDL says IF NOT EXISTS), so a retried run
// redoes nothing that already happened.
var migrateBackoff = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second}

// withRetries runs fn until it succeeds, the waits run out, or ctx ends.
func withRetries(ctx context.Context, logger *slog.Logger, what string, waits []time.Duration, fn func() error) error {
	err := fn()
	for _, wait := range waits {
		if err == nil || ctx.Err() != nil {
			return err
		}
		logger.Warn(what+" failed, retrying", "in", wait, "error", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		err = fn()
	}
	return err
}
