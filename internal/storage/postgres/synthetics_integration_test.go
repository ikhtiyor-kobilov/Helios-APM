//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/migrate"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
	"github.com/helios-io/helios/internal/synthetic"
)

func newSyntheticStore(t *testing.T) *pgstore.SyntheticStore {
	t.Helper()
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := pgstore.Connect(ctx, cfg.Postgres)
	if err != nil {
		t.Skipf("postgres is not reachable: %v", err)
	}
	t.Cleanup(client.Close)

	fsys, err := pgstore.Migrations()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	migrations, err := migrate.Parse(fsys)
	if err != nil {
		t.Fatalf("parse migrations: %v", err)
	}
	if _, err := migrate.Apply(ctx, pgstore.NewMigrator(client), migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return pgstore.NewSyntheticStore(client)
}

func TestSynthetics_Lifecycle(t *testing.T) {
	store := newSyntheticStore(t)
	ctx := context.Background()
	name := fmt.Sprintf("itest-%d", time.Now().UnixNano())

	created, err := store.CreateCheck(ctx, synthetic.Check{
		Name: name, URL: "https://example.com/health", IntervalSeconds: 60, Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateCheck: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteCheck(context.Background(), created.ID) })
	if created.ID == 0 || created.Service != synthetic.DefaultService || created.Last != nil {
		t.Fatalf("created = %+v", created)
	}

	if _, err := store.CreateCheck(ctx, synthetic.Check{Name: name, URL: "https://example.com", IntervalSeconds: 60}); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a second check with the same name: err = %v, want conflict", err)
	}

	at := time.Now().UTC().Truncate(time.Millisecond)
	if err := store.RecordResult(ctx, created.ID, synthetic.Result{At: at, DurationMs: 84, Status: 503, Error: "got 503"}); err != nil {
		t.Fatalf("RecordResult: %v", err)
	}
	got, err := store.Check(ctx, created.ID)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if got.Last == nil || got.Last.OK || got.Last.Status != 503 || got.Last.Error != "got 503" || !got.Last.At.Equal(at) {
		t.Fatalf("last = %+v", got.Last)
	}

	got.TimeoutMs = 2000
	updated, err := store.UpdateCheck(ctx, got)
	if err != nil {
		t.Fatalf("UpdateCheck: %v", err)
	}
	if updated.TimeoutMs != 2000 || updated.Last == nil {
		t.Fatalf("updated = %+v, want the new timeout and the last run kept", updated)
	}

	if err := store.DeleteCheck(ctx, created.ID); err != nil {
		t.Fatalf("DeleteCheck: %v", err)
	}
	if _, err := store.Check(ctx, created.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("after delete: err = %v, want not found", err)
	}
}
