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

func TestJourneys_CreateReadDelete(t *testing.T) {
	store := pgstore.NewJourneyStore(connectClient(t))
	ctx := context.Background()
	name := fmt.Sprintf("journey-%d", time.Now().UnixNano())
	steps := []model.JourneyStep{{Service: "web", Transaction: "GET /cart"}, {Service: "api", Transaction: "POST /pay"}}

	saved, err := store.CreateJourney(ctx, model.Journey{Name: " " + name + " ", Steps: steps})
	if err != nil {
		t.Fatalf("CreateJourney: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteJourney(context.Background(), saved.ID) })
	if saved.Name != name || saved.WindowMinutes != model.DefaultJourneyWindow || len(saved.Steps) != 2 {
		t.Errorf("saved = %+v", saved)
	}

	if _, err := store.CreateJourney(ctx, model.Journey{Name: name, Steps: steps}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("a second journey of the same name: err = %v, want ErrInvalid", err)
	}

	got, err := store.Journey(ctx, saved.ID)
	if err != nil || got.Steps[1].Transaction != "POST /pay" {
		t.Fatalf("Journey = %+v, %v", got, err)
	}
	all, err := store.Journeys(ctx)
	if err != nil || len(all) == 0 {
		t.Fatalf("Journeys = %v, %v", all, err)
	}

	if err := store.DeleteJourney(ctx, saved.ID); err != nil {
		t.Fatalf("DeleteJourney: %v", err)
	}
	if _, err := store.Journey(ctx, saved.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a deleted journey: err = %v, want ErrNotFound", err)
	}
}
