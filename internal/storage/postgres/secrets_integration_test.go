//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/config"
	"github.com/sirius-io/sirius/internal/notify"
	"github.com/sirius-io/sirius/internal/secretbox"
	"github.com/sirius-io/sirius/internal/storage/migrate"
	pgstore "github.com/sirius-io/sirius/internal/storage/postgres"
)

// secretsDatabase is a database of its own: sealing rewrites every row there
// is, and the shared one belongs to a server that holds another key or none.
func secretsDatabase(t *testing.T) config.PostgresConfig {
	t.Helper()
	ctx := context.Background()
	admin := connectClient(t)
	name := fmt.Sprintf("sirius_secrets_%d", time.Now().UnixNano())
	if _, err := admin.Pool.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Pool.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Postgres.Database = name
	return cfg.Postgres
}

func openWithKey(t *testing.T, cfg config.PostgresConfig, key string) *pgstore.Client {
	t.Helper()
	cfg.SecretsKey = key
	client, err := pgstore.Connect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestSecrets_AreSealedAtRestAndMoveToANewKey(t *testing.T) {
	ctx := context.Background()
	cfg := secretsDatabase(t)
	key := func(fill byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32)) }

	// Written before there was a key.
	plain := openWithKey(t, cfg, "")
	fsys, err := pgstore.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := migrate.Parse(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Apply(ctx, pgstore.NewMigrator(plain), migrations); err != nil {
		t.Fatal(err)
	}
	user, err := pgstore.NewIdentityStore(plain).CreateUser(ctx, auth.NewUser{Email: "a@example.com", Role: auth.RoleOwner, PasswordHash: "x"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := pgstore.NewIdentityStore(plain).SaveTOTP(ctx, auth.TOTP{UserID: user.ID, Secret: "SEEDSEED", EnabledAt: &now}); err != nil {
		t.Fatal(err)
	}
	channel, err := pgstore.NewAlertStore(plain).SaveChannel(ctx, notify.Channel{
		Name: "ops", Kind: "webhook", Enabled: true, Config: map[string]any{"url": "https://example.com/hook-token"}})
	if err != nil {
		t.Fatal(err)
	}

	stored := func() string {
		t.Helper()
		var seed, conf string
		if err := plain.Pool.QueryRow(ctx, `SELECT (SELECT secret FROM user_totp), (SELECT config::text FROM notification_channels)`).
			Scan(&seed, &conf); err != nil {
			t.Fatal(err)
		}
		return seed + " " + conf
	}
	readable := func(client *pgstore.Client) {
		t.Helper()
		factor, err := pgstore.NewIdentityStore(client).TOTPForUser(ctx, user.ID)
		if err != nil || factor.Secret != "SEEDSEED" {
			t.Errorf("second factor = %q, %v", factor.Secret, err)
		}
		got, err := pgstore.NewAlertStore(client).Channel(ctx, channel.ID)
		if err != nil || got.Config["url"] != "https://example.com/hook-token" {
			t.Errorf("channel = %+v, %v", got, err)
		}
	}
	seal := func(client *pgstore.Client, want int) {
		t.Helper()
		if n, err := client.SealSecrets(ctx); err != nil || n != want {
			t.Errorf("SealSecrets = %d, %v; want %d", n, err, want)
		}
	}

	seal(plain, 0)
	first := openWithKey(t, cfg, key(1))
	readable(first)
	seal(first, 2)
	seal(first, 0)
	if got := stored(); strings.Contains(got, "SEEDSEED") || strings.Contains(got, "hook-token") {
		t.Errorf("still in the clear: %s", got)
	}
	readable(first)

	both := openWithKey(t, cfg, key(2)+","+key(1))
	seal(both, 2)
	second := openWithKey(t, cfg, key(2))
	seal(second, 0)
	readable(second)

	// Saved again from a console: sealed on the way in.
	channel.Config["url"] = "https://example.com/other-token"
	if _, err := pgstore.NewAlertStore(second).SaveChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored(), "other-token") {
		t.Error("a saved channel is in the clear")
	}

	if _, err := first.SealSecrets(ctx); !errors.Is(err, secretbox.ErrWrongKey) {
		t.Errorf("the old key alone: err = %v, want ErrWrongKey", err)
	}
	if _, err := plain.SealSecrets(ctx); !errors.Is(err, secretbox.ErrNoKey) {
		t.Errorf("no key: err = %v, want ErrNoKey", err)
	}
}
