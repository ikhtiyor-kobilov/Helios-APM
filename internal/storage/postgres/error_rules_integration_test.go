//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

func TestErrorRules_CreateIsIdempotentAndDeleteRemoves(t *testing.T) {
	store := pgstore.NewErrorRuleStore(connectClient(t))
	ctx := context.Background()
	service := fmt.Sprintf("errors-%d", time.Now().UnixNano())

	first, err := store.CreateErrorRule(ctx, model.ErrorRule{
		Service: service, Kind: model.ErrorRuleHTTPStatus, Match: " 4XX ", Note: "lookups",
	})
	if err != nil {
		t.Fatalf("CreateErrorRule: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteErrorRule(context.Background(), first.ID) })
	if first.Match != "4xx" || first.Service != service || first.ID == 0 {
		t.Errorf("created = %+v", first)
	}

	again, err := store.CreateErrorRule(ctx, model.ErrorRule{Service: service, Kind: model.ErrorRuleHTTPStatus, Match: "4xx"})
	if err != nil {
		t.Fatalf("second CreateErrorRule: %v", err)
	}
	if again.ID != first.ID || again.Note != "lookups" {
		t.Errorf("the same rule twice made %+v, want the first row back", again)
	}

	if _, err := store.CreateErrorRule(ctx, model.ErrorRule{Kind: model.ErrorRuleException, Match: "*"}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("a match of only * was accepted: %v", err)
	}

	rules, err := store.ErrorRules(ctx)
	if err != nil {
		t.Fatalf("ErrorRules: %v", err)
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

	if err := store.DeleteErrorRule(ctx, first.ID); err != nil {
		t.Fatalf("DeleteErrorRule: %v", err)
	}
	if err := store.DeleteErrorRule(ctx, first.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("deleting twice: err = %v, want ErrNotFound", err)
	}
}

// A message condition is part of a rule: the same type with two expected
// messages is two rules, each kept with its message.
func TestErrorRules_AMessageMakesItsOwnRule(t *testing.T) {
	store := pgstore.NewErrorRuleStore(connectClient(t))
	ctx := context.Background()
	service := fmt.Sprintf("errors-msg-%d", time.Now().UnixNano())

	var ids []int64
	for _, message := range []string{"", " invalid format "} {
		rule, err := store.CreateErrorRule(ctx, model.ErrorRule{
			Service: service, Kind: model.ErrorRuleException, Match: "java.lang.RuntimeException", Message: message,
		})
		if err != nil {
			t.Fatalf("CreateErrorRule(%q): %v", message, err)
		}
		ids = append(ids, rule.ID)
		t.Cleanup(func() { _ = store.DeleteErrorRule(context.Background(), rule.ID) })
		if want := strings.TrimSpace(message); rule.Message != want {
			t.Errorf("message = %q, want %q", rule.Message, want)
		}
	}
	if ids[0] == ids[1] {
		t.Errorf("a type with and without a message is one rule (%d)", ids[0])
	}
}
