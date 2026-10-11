//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

func TestTransactionThresholds_SetReplaceAndDelete(t *testing.T) {
	store := pgstore.NewTransactionRuleStore(connectClient(t))
	ctx := context.Background()
	service := fmt.Sprintf("thresholds-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = store.DeleteTransactionThresholds(context.Background(), service, "POST /checkout") })

	if _, err := store.SetTransactionThresholds(ctx, model.TransactionThresholds{
		Service: service, Name: "POST /checkout", SlowMs: 800, VerySlowMs: 2000, StalledMs: 5000,
	}); err != nil {
		t.Fatalf("SetTransactionThresholds: %v", err)
	}
	saved, err := store.SetTransactionThresholds(ctx, model.TransactionThresholds{
		Service: service, Name: "POST /checkout", SlowMs: 500, VerySlowMs: 1500, StalledMs: 4000,
	})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if saved.SlowMs != 500 || saved.StalledMs != 4000 {
		t.Errorf("replaced = %+v", saved)
	}

	all, err := store.TransactionThresholds(ctx)
	if err != nil {
		t.Fatalf("TransactionThresholds: %v", err)
	}
	if got := model.ThresholdsFor(all, service, "POST /checkout"); got == nil || got.SlowMs != 500 {
		t.Errorf("listed %+v, want the replacement and only it", got)
	}

	if _, err := store.SetTransactionThresholds(ctx, model.TransactionThresholds{
		Service: service, Name: "GET /x", SlowMs: 900, VerySlowMs: 100, StalledMs: 5000,
	}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("out-of-order thresholds: err = %v, want ErrInvalid", err)
	}

	if err := store.DeleteTransactionThresholds(ctx, service, "POST /checkout"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := store.DeleteTransactionThresholds(ctx, service, "POST /checkout"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("second delete: err = %v, want ErrNotFound", err)
	}
}
