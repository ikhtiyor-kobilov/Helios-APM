package auth_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/config"
	"github.com/sirius-io/sirius/internal/model"
)

// --- fake store --------------------------------------------------------------

type fakeStore struct {
	users    map[int64]auth.User
	sessions map[int64]auth.Session
	keys     map[int64]auth.APIKey
	services map[int64][]string
	audit    []auth.AuditEntry

	invitations map[int64]auth.Invitation
	totp        map[int64]auth.TOTP

	nextID  int64
	touches int // TouchSession calls, so the once-a-minute rule is observable
	failErr error

	// mu guards audit only: the buffered sink writes from its own goroutine
	// while a caller may be writing on the fallback path.
	mu sync.Mutex
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		users:    map[int64]auth.User{},
		sessions: map[int64]auth.Session{},
		keys:     map[int64]auth.APIKey{},
		services: map[int64][]string{},

		invitations: map[int64]auth.Invitation{},

		nextID: 1,
	}
}

func (f *fakeStore) id() int64 { id := f.nextID; f.nextID++; return id }

func (f *fakeStore) CountUsers(context.Context) (int, error) { return len(f.users), nil }

func (f *fakeStore) CreateUser(_ context.Context, u auth.NewUser) (auth.User, error) {
	if f.failErr != nil {
		return auth.User{}, f.failErr
	}
	user := auth.User{
		ID: f.id(), Email: u.Email, DisplayName: u.DisplayName, Role: u.Role,
		PasswordHash: u.PasswordHash, ScopeMode: auth.ScopeModeAll, IsActive: true,
	}
	f.users[user.ID] = user
	return user, nil
}

func (f *fakeStore) UserByID(_ context.Context, id int64) (auth.User, error) {
	u, ok := f.users[id]
	if !ok {
		return auth.User{}, model.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) UserByEmail(_ context.Context, email string) (auth.User, error) {
	for _, u := range f.users {
		if u.Email == email {
			return u, nil
		}
	}
	return auth.User{}, model.ErrNotFound
}

func (f *fakeStore) SetPasswordHash(_ context.Context, id int64, hash string) error {
	u, ok := f.users[id]
	if !ok {
		return model.ErrNotFound
	}
	u.PasswordHash = hash
	f.users[id] = u
	return nil
}

func (f *fakeStore) WhatsNewSeen(context.Context, int64) (*int, error) { return nil, nil }

func (f *fakeStore) MarkWhatsNewSeen(context.Context, int64, int) error { return nil }

func (f *fakeStore) RecordLoginSuccess(_ context.Context, id int64, at time.Time) error {
	u := f.users[id]
	u.FailedLoginCount = 0
	u.LockedUntil = nil
	u.LastLoginAt = &at
	f.users[id] = u
	return nil
}

func (f *fakeStore) RecordLoginFailure(_ context.Context, id int64, max int, lockout time.Duration, at time.Time) (bool, error) {
	u := f.users[id]
	if u.LockedUntil != nil && !at.Before(*u.LockedUntil) {
		u.FailedLoginCount, u.LockedUntil = 0, nil
	}
	u.FailedLoginCount++
	if u.FailedLoginCount >= max {
		until := at.Add(lockout)
		u.LockedUntil = &until
	}
	f.users[id] = u
	return u.LockedUntil != nil, nil
}

func (f *fakeStore) CreateSession(_ context.Context, s auth.Session) (auth.Session, error) {
	s.ID = f.id()
	f.sessions[s.ID] = s
	return s, nil
}

func (f *fakeStore) SessionByTokenHash(_ context.Context, hash string) (auth.Session, auth.User, error) {
	for _, s := range f.sessions {
		if s.TokenHash == hash && s.RevokedAt == nil {
			return s, f.users[s.UserID], nil
		}
	}
	return auth.Session{}, auth.User{}, model.ErrNotFound
}

func (f *fakeStore) TouchSession(_ context.Context, id int64, at time.Time) error {
	f.touches++
	s := f.sessions[id]
	s.LastSeenAt = at
	f.sessions[id] = s
	return nil
}

func (f *fakeStore) RevokeSession(_ context.Context, id int64) error {
	s, ok := f.sessions[id]
	if !ok {
		return model.ErrNotFound
	}
	now := time.Now()
	s.RevokedAt = &now
	f.sessions[id] = s
	return nil
}

func (f *fakeStore) RevokeUserSessionsExcept(_ context.Context, userID, keep int64) error {
	now := time.Now()
	for id, s := range f.sessions {
		if s.UserID == userID && id != keep {
			s.RevokedAt = &now
			f.sessions[id] = s
		}
	}
	return nil
}

func (f *fakeStore) ListSessions(_ context.Context, userID int64) ([]auth.Session, error) {
	var out []auth.Session
	for _, s := range f.sessions {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStore) CreateAPIKey(_ context.Context, k auth.APIKey) (auth.APIKey, error) {
	k.ID = f.id()
	f.keys[k.ID] = k
	return k, nil
}

func (f *fakeStore) APIKeyByHash(_ context.Context, hash string) (auth.APIKey, auth.User, error) {
	for _, k := range f.keys {
		if k.KeyHash == hash && k.RevokedAt == nil {
			return k, f.users[k.CreatedBy], nil
		}
	}
	return auth.APIKey{}, auth.User{}, model.ErrNotFound
}

func (f *fakeStore) TouchAPIKey(context.Context, int64, time.Time) error { return nil }

func (f *fakeStore) ServicesForUser(_ context.Context, userID int64) ([]string, error) {
	return f.services[userID], nil
}

func (f *fakeStore) AppendAudit(_ context.Context, e auth.AuditEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, e)
	return nil
}

func (f *fakeStore) CreateInvitation(_ context.Context, inv auth.Invitation) (auth.Invitation, error) {
	if f.failErr != nil {
		return auth.Invitation{}, f.failErr
	}
	inv.ID = f.id()
	f.invitations[inv.ID] = inv
	return inv, nil
}

func (f *fakeStore) InvitationByTokenHash(_ context.Context, hash string) (auth.Invitation, error) {
	for _, inv := range f.invitations {
		if inv.TokenHash == hash {
			return inv, nil
		}
	}
	return auth.Invitation{}, model.ErrNotFound
}

func (f *fakeStore) AcceptInvitation(ctx context.Context, id int64, at time.Time, u auth.NewUser) (auth.User, error) {
	inv, ok := f.invitations[id]
	if !ok {
		return auth.User{}, model.ErrNotFound
	}
	user, err := f.CreateUser(ctx, u)
	if err != nil {
		return auth.User{}, err
	}
	inv.AcceptedAt = &at
	f.invitations[id] = inv
	return user, nil
}

func (f *fakeStore) auditLen() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.audit)
}

// --- helpers -----------------------------------------------------------------

func testAuthConfig() config.AuthConfig {
	return config.AuthConfig{
		Enabled:            true,
		SessionTTL:         720 * time.Hour,
		SessionIdleTimeout: 24 * time.Hour,
		Argon2MemoryKiB:    1024,
		Argon2Time:         1,
		Argon2Parallelism:  1,
		LoginMaxAttempts:   3,
		LoginLockout:       15 * time.Minute,
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestAuthenticator(t *testing.T, store auth.Store, c *clock) *auth.Authenticator {
	t.Helper()
	a, err := auth.NewAuthenticator(auth.Options{
		Store:  store,
		Config: testAuthConfig(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    c.now,
	})
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}
	return a
}

// seedUser puts a user with a known password into the fake store.
func seedUser(t *testing.T, store *fakeStore, email string, role auth.Role, password string) auth.User {
	t.Helper()
	p := auth.DefaultParams()
	p.MemoryKiB, p.Time, p.Parallelism = 1024, 1, 1
	hash, err := auth.HashPassword(password, p)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	u, err := store.CreateUser(context.Background(), auth.NewUser{
		Email: email, DisplayName: email, Role: role, PasswordHash: hash,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return u
}

// --- tests -------------------------------------------------------------------

func TestLogin_Succeeds(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	seedUser(t, store, "sre@example.com", auth.RoleEditor, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	res, err := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.1", "curl")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if res.Principal.Role != auth.RoleEditor || res.Principal.Kind != auth.KindUser {
		t.Fatalf("principal = %+v", res.Principal)
	}
	if res.Token == "" || res.CSRFToken == "" {
		t.Fatal("login must mint both a session token and a CSRF token")
	}
	if want := c.t.Add(testAuthConfig().SessionTTL); !res.Session.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %s, want %s", res.Session.ExpiresAt, want)
	}
	if u, _ := store.UserByEmail(context.Background(), "sre@example.com"); u.LastLoginAt == nil {
		t.Error("a successful login must be recorded")
	}
}

func TestLogin_UnknownEmailStillCostsAHash(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})

	_, err := a.Login(context.Background(), "nobody@example.com", "a fine passphrase", "", "")
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
	// The message must not distinguish an unknown address from a wrong
	// password, or the login form becomes an account enumerator.
	if err.Error() != auth.ErrInvalidCredentials.Error() {
		t.Errorf("err = %q; an unknown email must be indistinguishable from a wrong password", err)
	}
}

func TestLogin_LocksAfterRepeatedFailures(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	for i := 0; i < testAuthConfig().LoginMaxAttempts; i++ {
		if _, err := a.Login(context.Background(), "sre@example.com", "wrong password", "", ""); err == nil {
			t.Fatal("a wrong password must not log in")
		}
	}

	// Even the right password is refused while the account is locked: that is
	// the whole point of a lockout.
	_, err := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")
	if !errors.Is(err, auth.ErrAccountLocked) {
		t.Fatalf("err = %v, want ErrAccountLocked", err)
	}

	c.t = c.t.Add(testAuthConfig().LoginLockout + time.Minute)
	if _, err := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", ""); err != nil {
		t.Fatalf("the lockout must expire: %v", err)
	}
}

func TestLogin_RefusesDisabledAccount(t *testing.T) {
	store := newFakeStore()
	u := seedUser(t, store, "gone@example.com", auth.RoleViewer, "a fine passphrase")
	u.IsActive = false
	store.users[u.ID] = u
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})

	if _, err := a.Login(context.Background(), "gone@example.com", "a fine passphrase", "", ""); !errors.Is(err, auth.ErrAccountDisabled) {
		t.Fatalf("err = %v, want ErrAccountDisabled", err)
	}
}

func TestLogin_RehashesWhenParametersMoved(t *testing.T) {
	store := newFakeStore()
	u := seedUser(t, store, "old@example.com", auth.RoleViewer, "a fine passphrase")
	before := store.users[u.ID].PasswordHash

	cfg := testAuthConfig()
	cfg.Argon2MemoryKiB = 2048 // the operator raised the cost
	a, err := auth.NewAuthenticator(auth.Options{
		Store: store, Config: cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    time.Now,
	})
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}

	if _, err := a.Login(context.Background(), "old@example.com", "a fine passphrase", "", ""); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if store.users[u.ID].PasswordHash == before {
		t.Fatal("a password stored under weaker parameters must be rewritten on login")
	}
}

func TestResolve_Session(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	seedUser(t, store, "sre@example.com", auth.RoleAdmin, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	res, err := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	p, err := a.Resolve(context.Background(), res.Token, true)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.UserID != res.Principal.UserID || p.Role != auth.RoleAdmin {
		t.Fatalf("principal = %+v", p)
	}
}

func TestResolve_TouchesAtMostOnceAMinute(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)
	res, _ := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")

	store.touches = 0
	c.t = c.t.Add(time.Second)
	if _, err := a.Resolve(context.Background(), res.Token, true); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	c.t = c.t.Add(time.Second)
	if _, err := a.Resolve(context.Background(), res.Token, true); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if store.touches != 0 {
		t.Errorf("TouchSession called %d times within a minute; a read-mostly API must not write per request", store.touches)
	}

	c.t = c.t.Add(2 * time.Minute)
	if _, err := a.Resolve(context.Background(), res.Token, true); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if store.touches != 1 {
		t.Errorf("TouchSession called %d times after a minute, want 1", store.touches)
	}
}

func TestResolve_IdleTimeout(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)
	res, _ := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")

	// Well inside the absolute TTL, well past the idle window.
	c.t = c.t.Add(testAuthConfig().SessionIdleTimeout + time.Minute)
	if _, err := a.Resolve(context.Background(), res.Token, true); !errors.Is(err, auth.ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
}

func TestResolve_RefusesRevokedSessionAndDisabledUser(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Now()}
	u := seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	res, _ := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")
	if err := a.Logout(context.Background(), res.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := a.Resolve(context.Background(), res.Token, true); err == nil {
		t.Fatal("a logged-out session must not resolve")
	}

	res2, _ := a.Login(context.Background(), "sre@example.com", "a fine passphrase", "", "")
	disabled := store.users[u.ID]
	disabled.IsActive = false
	store.users[u.ID] = disabled
	if _, err := a.Resolve(context.Background(), res2.Token, true); !errors.Is(err, auth.ErrAccountDisabled) {
		t.Fatalf("err = %v; disabling an account must end its live sessions", err)
	}
}

func TestResolve_APIKey(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Now()}
	owner := seedUser(t, store, "owner@example.com", auth.RoleAdmin, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	actor := &auth.Principal{Kind: auth.KindUser, UserID: owner.ID, Role: auth.RoleAdmin}
	key, plain, err := a.IssueAPIKey(context.Background(), actor, auth.NewAPIKeyRequest{Name: "collector", Scopes: []auth.Scope{auth.ScopeIngest}})
	if err != nil {
		t.Fatalf("IssueAPIKey: %v", err)
	}
	if plain == "" || key.KeyHash == "" {
		t.Fatal("IssueAPIKey must return the plaintext once and store only the hash")
	}

	p, err := a.Resolve(context.Background(), plain, false)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Kind != auth.KindAPIKey || !p.Can(auth.PermIngestWrite) || p.Can(auth.PermTelemetryRead) {
		t.Fatalf("key principal = %+v; an ingest key must write telemetry and read nothing", p)
	}
}

func TestResolve_ScopedUserGetsTheirTeamsServices(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Now()}
	u := seedUser(t, store, "guest@example.com", auth.RoleViewer, "a fine passphrase")
	scoped := store.users[u.ID]
	scoped.ScopeMode = auth.ScopeModeTeams
	store.users[u.ID] = scoped
	store.services[u.ID] = []string{"checkout", "payment"}

	a := newTestAuthenticator(t, store, c)
	res, err := a.Login(context.Background(), "guest@example.com", "a fine passphrase", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := res.Principal.AllowedServices(); len(got) != 2 {
		t.Fatalf("AllowedServices = %v, want the two services their team holds", got)
	}
}

func TestCreateUser_CannotOutrankTheActor(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	if _, err := a.CreateUser(context.Background(), admin, "new@example.com", "New", auth.RoleOwner, "a fine passphrase"); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("err = %v; an admin must not mint an owner", err)
	}
	if _, err := a.CreateUser(context.Background(), admin, "new@example.com", "New", auth.RoleEditor, "a fine passphrase"); err != nil {
		t.Fatalf("an admin may create an editor: %v", err)
	}
	if _, err := a.CreateUser(context.Background(), admin, "weak@example.com", "Weak", auth.RoleViewer, "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatalf("err = %v, want ErrWeakPassword", err)
	}
}

func TestIssueAPIKey_CannotExceedTheActorsRole(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})
	editor := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleEditor}

	if _, _, err := a.IssueAPIKey(context.Background(), editor, auth.NewAPIKeyRequest{Name: "k", Scopes: []auth.Scope{auth.ScopeAdmin}}); err == nil {
		t.Fatal("an editor must not mint an admin-scoped key")
	}
	if _, _, err := a.IssueAPIKey(context.Background(), editor, auth.NewAPIKeyRequest{Name: "k", Scopes: []auth.Scope{auth.ScopeWrite}}); err != nil {
		t.Fatalf("an editor may mint a write key: %v", err)
	}
}

func TestChangePassword(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Now()}
	u := seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	if err := a.ChangePassword(context.Background(), u.ID, "wrong password", "another fine passphrase"); err == nil {
		t.Fatal("the current password must be checked")
	}
	if err := a.ChangePassword(context.Background(), u.ID, "a fine passphrase", "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatal("the new password must meet the policy")
	}
	if err := a.ChangePassword(context.Background(), u.ID, "a fine passphrase", "another fine passphrase"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if _, err := a.Login(context.Background(), "sre@example.com", "another fine passphrase", "", ""); err != nil {
		t.Fatalf("the new password must work: %v", err)
	}
}

func TestBootstrap(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})

	u, created, err := a.Bootstrap(context.Background(), "owner@example.com", "a fine passphrase")
	if err != nil || !created {
		t.Fatalf("Bootstrap = %v, %v, %v", u, created, err)
	}
	if u.Role != auth.RoleOwner {
		t.Errorf("the first account is the owner, got %s", u.Role)
	}

	// Bootstrapping a populated instance must never overwrite the account that
	// is already there.
	if _, created, err := a.Bootstrap(context.Background(), "someone@example.com", "a fine passphrase"); err != nil || created {
		t.Fatalf("Bootstrap on a populated instance = %v, %v", created, err)
	}
	if _, _, err := a.Bootstrap(context.Background(), "owner@example.com", "short"); err == nil {
		t.Error("bootstrap must apply the password policy")
	}
}

func (f *fakeStore) TOTPForUser(_ context.Context, userID int64) (auth.TOTP, error) {
	if t, ok := f.totp[userID]; ok {
		return t, nil
	}
	return auth.TOTP{}, model.ErrNotFound
}

func (f *fakeStore) SaveTOTP(_ context.Context, t auth.TOTP) error {
	if f.totp == nil {
		f.totp = map[int64]auth.TOTP{}
	}
	f.totp[t.UserID] = t
	return nil
}

func (f *fakeStore) SpendTOTP(ctx context.Context, read, spent auth.TOTP) (bool, error) {
	current, ok := f.totp[read.UserID]
	if !ok || current.LastStep != read.LastStep || !slices.Equal(current.RecoveryHashes, read.RecoveryHashes) {
		return false, nil
	}
	return true, f.SaveTOTP(ctx, spent)
}

func (f *fakeStore) DeleteTOTP(_ context.Context, userID int64) error {
	delete(f.totp, userID)
	return nil
}
