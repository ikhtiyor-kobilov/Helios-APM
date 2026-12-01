//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/rum"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// An app survives the round trip, its name is unique, one app at a time
// watches the console, and a rotated key replaces the old one.
func TestRUMAppStore_RoundTripConsoleAndRotation(t *testing.T) {
	client := connectClient(t)
	store := postgres.NewRUMAppStore(client)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = client.Pool.Exec(context.Background(), "DELETE FROM rum_apps WHERE name LIKE $1", "%-"+suffix)
	})

	key := func() string {
		k, err := rum.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	shop := rum.App{Name: "shop-" + suffix, Platform: rum.PlatformWeb, PublicKey: key(),
		AllowedOrigins: []string{"https://shop.example.com"}, SampleRate: 0.1, Enabled: true, Console: true,
		CreatedBy: "ops@example.com"}
	created, err := store.CreateRUMApp(ctx, shop)
	if err != nil {
		t.Fatalf("CreateRUMApp: %v", err)
	}
	if created.ID == 0 || created.SampleRate != 0.1 || len(created.AllowedOrigins) != 1 || !created.Console ||
		created.CreatedAt.IsZero() {
		t.Fatalf("created = %+v", created)
	}

	dup := shop
	dup.PublicKey = key()
	dup.Console = false
	if _, err := store.CreateRUMApp(ctx, dup); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a second app with the same name = %v, want ErrConflict", err)
	}

	phone := rum.App{Name: "phone-" + suffix, Platform: rum.PlatformAndroid, PublicKey: key(), SampleRate: 1,
		Enabled: true}
	phoneApp, err := store.CreateRUMApp(ctx, phone)
	if err != nil {
		t.Fatalf("CreateRUMApp phone: %v", err)
	}
	if phoneApp.AllowedOrigins == nil {
		t.Fatal("origins read back nil; the API promises a list")
	}

	// A second console app takes the flag from the first.
	admin := rum.App{Name: "admin-" + suffix, Platform: rum.PlatformWeb, PublicKey: key(), SampleRate: 1,
		Enabled: true, Console: true}
	adminApp, err := store.CreateRUMApp(ctx, admin)
	if err != nil {
		t.Fatalf("CreateRUMApp admin: %v", err)
	}
	console, err := store.ConsoleRUMApp(ctx)
	if err != nil || console.ID != adminApp.ID {
		t.Fatalf("ConsoleRUMApp = %+v, %v; want the newest claimant", console, err)
	}
	if again, _ := store.RUMApp(ctx, created.ID); again.Console {
		t.Fatal("the first app still claims the console")
	}

	created.AllowedOrigins = []string{"https://shop.example.com", "https://m.shop.example.com"}
	created.Enabled = false
	created.Console = false
	updated, err := store.UpdateRUMApp(ctx, created)
	if err != nil || len(updated.AllowedOrigins) != 2 || updated.Enabled {
		t.Fatalf("UpdateRUMApp = %+v, %v", updated, err)
	}

	newKey := key()
	rotated, err := store.RotateRUMKey(ctx, created.ID, newKey)
	if err != nil || rotated.PublicKey != newKey {
		t.Fatalf("RotateRUMKey = %+v, %v", rotated, err)
	}
	byName, err := store.RUMAppByName(ctx, created.Name)
	if err != nil || byName.PublicKey != newKey {
		t.Fatalf("RUMAppByName = %+v, %v", byName, err)
	}

	if err := store.DeleteRUMApp(ctx, phoneApp.ID); err != nil {
		t.Fatalf("DeleteRUMApp: %v", err)
	}
	if err := store.DeleteRUMApp(ctx, phoneApp.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("deleting twice = %v, want ErrNotFound", err)
	}
	if _, err := store.RUMApp(ctx, phoneApp.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a deleted app = %v, want ErrNotFound", err)
	}
}
