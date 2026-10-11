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

func TestTransactionRules_CreateIsIdempotentAndDeleteRemoves(t *testing.T) {
	store := pgstore.NewTransactionRuleStore(connectClient(t))
	ctx := context.Background()
	service := fmt.Sprintf("rules-%d", time.Now().UnixNano())

	first, err := store.CreateTransactionRule(ctx, model.TransactionRule{
		Service: service, Pattern: " GET /api/health ", Note: "probe",
	})
	if err != nil {
		t.Fatalf("CreateTransactionRule: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteTransactionRule(context.Background(), first.ID) })
	if first.Pattern != "GET /api/health" || first.Service != service || first.ID == 0 {
		t.Errorf("created = %+v", first)
	}

	again, err := store.CreateTransactionRule(ctx, model.TransactionRule{Service: service, Pattern: "GET /api/health"})
	if err != nil {
		t.Fatalf("second CreateTransactionRule: %v", err)
	}
	if again.ID != first.ID || again.Note != "probe" {
		t.Errorf("the same rule twice made %+v, want the first row back", again)
	}

	if _, err := store.CreateTransactionRule(ctx, model.TransactionRule{Pattern: "*"}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("a pattern of only * was accepted: %v", err)
	}

	rules, err := store.TransactionRules(ctx)
	if err != nil {
		t.Fatalf("TransactionRules: %v", err)
	}
	found := 0
	for _, rule := range rules {
		if rule.Service == service {
			found++
		}
	}
	if found != 1 {
		t.Errorf("listed %d rules for the service, want 1", found)
	}

	if err := store.DeleteTransactionRule(ctx, first.ID); err != nil {
		t.Fatalf("DeleteTransactionRule: %v", err)
	}
	if err := store.DeleteTransactionRule(ctx, first.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("deleting twice: err = %v, want ErrNotFound", err)
	}
}
