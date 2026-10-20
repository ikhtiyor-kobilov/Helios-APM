//go:build integration

package postgres_test

import (
	"context"
	"testing"
	"time"
)

// The control plane section of the system health page, against a real
// server: the pool is this process's, and an open transaction shows its age.
func TestClient_ControlPlaneStatsSeesAnOpenTransaction(t *testing.T) {
	client := connectClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tx, err := client.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)

	stats, err := client.ControlPlaneStats(ctx)
	if err != nil {
		t.Fatalf("ControlPlaneStats: %v", err)
	}
	if stats.PoolMax == 0 || stats.PoolAcquired < 1 {
		t.Fatalf("pool = %+v, want the transaction's connection acquired", stats)
	}
	if stats.OldestTransactionSeconds < 1 {
		t.Fatalf("oldest transaction = %.2fs, want the one held open", stats.OldestTransactionSeconds)
	}
}
