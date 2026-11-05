//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/migrate"
	pgstore "github.com/helios-io/helios/internal/storage/postgres"
)

// newStore connects to the Compose PostgreSQL and applies the schema, so the
// suite is self-contained: it does not depend on `make migrate` having been run
// against a stack that may or may not be up.
func newStore(t *testing.T) *pgstore.IdentityStore {
	t.Helper()
	return pgstore.NewIdentityStore(connectClient(t))
}

// connectClient is newStore's connection, for the suites of the other stores.
func connectClient(t *testing.T) *pgstore.Client {
	t.Helper()

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := pgstore.Connect(ctx, cfg.Postgres)
	if err != nil {
		t.Skipf("postgres is not reachable at %s:%d: %v", cfg.Postgres.Host, cfg.Postgres.Port, err)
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

	return client
}

// uniqueEmail keeps parallel runs and repeated runs from colliding on the
// unique index, without the suite having to truncate a shared table.
func uniqueEmail(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%s-%d@identity.test", t.Name(), time.Now().UnixNano())
}

func createUser(t *testing.T, s *pgstore.IdentityStore, email string, role auth.Role) auth.User {
	t.Helper()
	ctx := context.Background()

	u, err := s.CreateUser(ctx, auth.NewUser{
		Email: email, DisplayName: "Test User", Role: role, PasswordHash: "$argon2id$placeholder",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		if err := s.DeleteUser(context.Background(), u.ID); err != nil && !errors.Is(err, model.ErrNotFound) {
			t.Errorf("cleanup user %d: %v", u.ID, err)
		}
	})
	return u
}

func TestIdentity_CreateAndFindUser(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	email := uniqueEmail(t)

	created := createUser(t, s, email, auth.RoleEditor)
	if created.Role != auth.RoleEditor || !created.IsActive || created.ScopeMode != auth.ScopeModeAll {
		t.Fatalf("created = %+v", created)
	}

	byID, err := s.UserByID(ctx, created.ID)
	if err != nil || byID.Email != auth.NormalizeEmail(email) {
		t.Fatalf("UserByID = %+v, %v", byID, err)
	}

	// A login typed with different capitalisation must find the same account.
	byEmail, err := s.UserByEmail(ctx, "  "+upper(email)+"  ")
	if err != nil || byEmail.ID != created.ID {
		t.Fatalf("UserByEmail did not match case-insensitively: %+v, %v", byEmail, err)
	}
}

func TestIdentity_MissingRowsAreNotFound(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if _, err := s.UserByID(ctx, -1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("UserByID: err = %v, want ErrNotFound", err)
	}
	if _, err := s.UserByEmail(ctx, "nobody@identity.test"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("UserByEmail: err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.SessionByTokenHash(ctx, "no-such-hash"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SessionByTokenHash: err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.APIKeyByHash(ctx, "no-such-hash"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("APIKeyByHash: err = %v, want ErrNotFound", err)
	}
}

func TestIdentity_UpdateUserIsPartial(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)

	role := auth.RoleAdmin
	updated, err := s.UpdateUser(ctx, u.ID, auth.UserPatch{Role: &role})
	if err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if updated.Role != auth.RoleAdmin {
		t.Errorf("role = %s, want admin", updated.Role)
	}
	if updated.DisplayName != u.DisplayName {
		t.Errorf("a role change rewrote the display name: %q", updated.DisplayName)
	}
}

func TestIdentity_WhatsNewMarkOnlyMovesForward(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)

	// An account created after the migration has never opened the console.
	if seen, err := s.WhatsNewSeen(ctx, u.ID); err != nil || seen != nil {
		t.Fatalf("new account: seen = %v, err = %v, want nil", seen, err)
	}

	for _, step := range []struct{ mark, want int }{{5, 5}, {3, 5}, {7, 7}} {
		if err := s.MarkWhatsNewSeen(ctx, u.ID, step.mark); err != nil {
			t.Fatalf("mark %d: %v", step.mark, err)
		}
		seen, err := s.WhatsNewSeen(ctx, u.ID)
		if err != nil || seen == nil || *seen != step.want {
			t.Fatalf("after mark %d: seen = %v, err = %v, want %d", step.mark, seen, err, step.want)
		}
	}

	if _, err := s.WhatsNewSeen(ctx, -1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("WhatsNewSeen on a missing account: err = %v, want ErrNotFound", err)
	}
	if err := s.MarkWhatsNewSeen(ctx, -1, 1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("MarkWhatsNewSeen on a missing account: err = %v, want ErrNotFound", err)
	}
}

func TestIdentity_LoginFailureLocksAndSuccessClears(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)
	now := time.Now().UTC()

	for i := 1; i <= 2; i++ {
		locked, err := s.RecordLoginFailure(ctx, u.ID, 3, 15*time.Minute, now)
		if err != nil {
			t.Fatalf("RecordLoginFailure: %v", err)
		}
		if locked {
			t.Fatalf("locked after %d of 3 attempts", i)
		}
	}

	locked, err := s.RecordLoginFailure(ctx, u.ID, 3, 15*time.Minute, now)
	if err != nil {
		t.Fatalf("RecordLoginFailure: %v", err)
	}
	if !locked {
		t.Fatal("the third of three attempts must lock the account")
	}

	after, _ := s.UserByID(ctx, u.ID)
	if after.LockedUntil == nil || after.FailedLoginCount != 3 {
		t.Fatalf("user = %+v", after)
	}

	if err := s.RecordLoginSuccess(ctx, u.ID, now); err != nil {
		t.Fatalf("RecordLoginSuccess: %v", err)
	}
	cleared, _ := s.UserByID(ctx, u.ID)
	if cleared.LockedUntil != nil || cleared.FailedLoginCount != 0 || cleared.LastLoginAt == nil {
		t.Fatalf("a success must clear the lockout: %+v", cleared)
	}
}

func TestIdentity_SessionLifecycle(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleEditor)
	now := time.Now().UTC()

	session, err := s.CreateSession(ctx, auth.Session{
		UserID: u.ID, TokenHash: fmt.Sprintf("hash-%d", now.UnixNano()),
		UserAgent: "go test", IP: "10.0.0.1",
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	got, user, err := s.SessionByTokenHash(ctx, session.TokenHash)
	if err != nil || got.ID != session.ID || user.ID != u.ID {
		t.Fatalf("SessionByTokenHash = %+v, %+v, %v", got, user, err)
	}

	if err := s.RevokeSession(ctx, session.ID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if _, _, err := s.SessionByTokenHash(ctx, session.TokenHash); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a revoked session must not resolve: %v", err)
	}
}

func TestIdentity_ExpiredSessionDoesNotResolve(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)
	now := time.Now().UTC()

	hash := fmt.Sprintf("expired-%d", now.UnixNano())
	if _, err := s.CreateSession(ctx, auth.Session{
		UserID: u.ID, TokenHash: hash,
		CreatedAt: now.Add(-2 * time.Hour), LastSeenAt: now.Add(-2 * time.Hour),
		ExpiresAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Expiry is enforced in SQL rather than remembered by a caller.
	if _, _, err := s.SessionByTokenHash(ctx, hash); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("an expired session must not resolve: %v", err)
	}
}

func TestIdentity_DeletingAUserCascadesTheirSessions(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)
	now := time.Now().UTC()

	hash := fmt.Sprintf("cascade-%d", now.UnixNano())
	if _, err := s.CreateSession(ctx, auth.Session{
		UserID: u.ID, TokenHash: hash,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, _, err := s.SessionByTokenHash(ctx, hash); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a deleted user's sessions must stop resolving: %v", err)
	}
}

func TestIdentity_APIKeyLifecycle(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	owner := createUser(t, s, uniqueEmail(t), auth.RoleAdmin)

	plain, prefix, hash, err := auth.NewAPIKey()
	if err != nil {
		t.Fatalf("NewAPIKey: %v", err)
	}
	key, err := s.CreateAPIKey(ctx, auth.APIKey{
		Name: "integration", KeyHash: hash, KeyPrefix: prefix,
		Scopes: []auth.Scope{auth.ScopeIngest, auth.ScopeRead}, CreatedBy: owner.ID,
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	t.Cleanup(func() { _ = s.RevokeAPIKey(context.Background(), key.ID) })

	got, gotOwner, err := s.APIKeyByHash(ctx, auth.HashAPIKey(plain))
	if err != nil {
		t.Fatalf("APIKeyByHash: %v", err)
	}
	if got.ID != key.ID || gotOwner.ID != owner.ID || len(got.Scopes) != 2 {
		t.Fatalf("key = %+v, owner = %+v", got, gotOwner)
	}

	if err := s.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	if _, _, err := s.APIKeyByHash(ctx, auth.HashAPIKey(plain)); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a revoked key must not resolve: %v", err)
	}
}

func TestIdentity_ExpiredAPIKeyDoesNotResolve(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	owner := createUser(t, s, uniqueEmail(t), auth.RoleAdmin)

	plain, prefix, hash, _ := auth.NewAPIKey()
	past := time.Now().UTC().Add(-time.Hour)
	key, err := s.CreateAPIKey(ctx, auth.APIKey{
		Name: "expired", KeyHash: hash, KeyPrefix: prefix,
		Scopes: []auth.Scope{auth.ScopeIngest}, CreatedBy: owner.ID, ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	t.Cleanup(func() { _ = s.RevokeAPIKey(context.Background(), key.ID) })

	if _, _, err := s.APIKeyByHash(ctx, auth.HashAPIKey(plain)); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("an expired key must not resolve: %v", err)
	}
}

func TestIdentity_ServicesForUserIsEmptyWithoutATeam(t *testing.T) {
	s := newStore(t)
	u := createUser(t, s, uniqueEmail(t), auth.RoleViewer)

	services, err := s.ServicesForUser(context.Background(), u.ID)
	if err != nil {
		t.Fatalf("ServicesForUser: %v", err)
	}
	// Empty, not an error: under scope_mode 'teams' this means "sees nothing",
	// which is a valid state.
	if services == nil || len(services) != 0 {
		t.Fatalf("ServicesForUser = %v, want an empty slice", services)
	}
}

func TestIdentity_AuditRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleAdmin)
	now := time.Now().UTC()

	entry := auth.AuditEntry{
		ActorUserID: u.ID, ActorLabel: u.Email,
		Action: "POST /api/v1/admin/users", TargetKind: "user", TargetID: "42",
		StatusCode: 201, IP: "10.0.0.1", UserAgent: "go test",
		Metadata: map[string]any{"role": "viewer"}, OccurredAt: now,
	}
	if err := s.AppendAudit(ctx, entry); err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}

	entries, err := s.ListAudit(ctx, auth.AuditFilter{ActorUserID: u.ID, Limit: 10})
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ListAudit returned %d entries", len(entries))
	}
	if entries[0].Action != entry.Action || entries[0].StatusCode != 201 {
		t.Fatalf("entry = %+v", entries[0])
	}
	if entries[0].Metadata["role"] != "viewer" {
		t.Errorf("metadata did not survive the round trip: %v", entries[0].Metadata)
	}
}

// TestIdentity_AuditSurvivesItsActor pins why the foreign key is SET NULL: an
// audit trail that forgets who acted the moment they leave is not one.
func TestIdentity_AuditSurvivesItsActor(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u := createUser(t, s, uniqueEmail(t), auth.RoleAdmin)

	if err := s.AppendAudit(ctx, auth.AuditEntry{
		ActorUserID: u.ID, ActorLabel: u.Email, Action: "DELETE /api/v1/admin/users/9",
		StatusCode: 204, OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	entries, err := s.ListAudit(ctx, auth.AuditFilter{From: time.Now().Add(-time.Minute), Limit: 200})
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	for _, e := range entries {
		if e.ActorLabel == u.Email {
			if e.ActorUserID != 0 {
				t.Errorf("the foreign key should have been nulled, got %d", e.ActorUserID)
			}
			return
		}
	}
	t.Fatal("the deleted user's audit row is gone")
}

func upper(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'a' && r <= 'z' {
			out[i] = r - 32
		}
	}
	return string(out)
}
