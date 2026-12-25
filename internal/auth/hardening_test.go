package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
)

func TestLogin_ADisabledAccountIsNamedOnlyToWhoKnowsThePassword(t *testing.T) {
	store := newFakeStore()
	u := seedUser(t, store, "gone@example.com", auth.RoleViewer, "a fine passphrase")
	u.IsActive = false
	store.users[u.ID] = u
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})

	_, err := a.Login(context.Background(), "gone@example.com", "a guess", "", "")
	if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("err = %v; a stranger must not learn that the address has an account", err)
	}
}

func TestLogin_ALockoutThatRanOutStartsTheCountAgain(t *testing.T) {
	ctx, store, c := context.Background(), newFakeStore(), &clock{t: time.Now()}
	seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)
	for range testAuthConfig().LoginMaxAttempts {
		_, _ = a.Login(ctx, "sre@example.com", "wrong", "", "")
	}
	c.t = c.t.Add(testAuthConfig().LoginLockout + time.Second)
	_, _ = a.Login(ctx, "sre@example.com", "one typo", "", "")
	if _, err := a.Login(ctx, "sre@example.com", "a fine passphrase", "", ""); err != nil {
		t.Fatalf("one typo after the wait locked the account again: %v", err)
	}
}

// A session left open must not be a way to guess the password without the
// limit the login form has.
func TestProvingYourselfCountsTowardsTheLockout(t *testing.T) {
	ctx := context.Background()
	for name, guess := range map[string]func(a *auth.Authenticator, id int64, password string) error{
		"change password": func(a *auth.Authenticator, id int64, password string) error {
			return a.ChangePassword(ctx, id, password, "another fine passphrase")
		},
		"turn two-step off": func(a *auth.Authenticator, id int64, password string) error {
			return a.DisableTOTP(ctx, id, password)
		},
	} {
		store := newFakeStore()
		u := seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
		a := newTestAuthenticator(t, store, &clock{t: time.Now()})
		for range testAuthConfig().LoginMaxAttempts {
			if err := guess(a, u.ID, "wrong"); !errors.Is(err, auth.ErrInvalidCredentials) {
				t.Fatalf("%s: err = %v, want ErrInvalidCredentials", name, err)
			}
		}
		if err := guess(a, u.ID, "a fine passphrase"); !errors.Is(err, auth.ErrAccountLocked) {
			t.Errorf("%s: err = %v after repeated failures, want ErrAccountLocked", name, err)
		}
	}
}

// staleTOTP answers reads with the record as it was before the first sign-in,
// which is what the slower of two racing requests holds.
type staleTOTP struct {
	*fakeStore
	record auth.TOTP
}

func (s staleTOTP) TOTPForUser(context.Context, int64) (auth.TOTP, error) { return s.record, nil }

func TestTwoSignInsRacingWithOneCodeDoNotBothPass(t *testing.T) {
	ctx, store, c := context.Background(), newFakeStore(), &clock{t: time.Now()}
	u := seedUser(t, store, "sre@example.com", auth.RoleViewer, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)
	secret, _, err := a.BeginTOTP(ctx, u.ID, u.Email)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.EnableTOTP(ctx, u.ID, codeAt(t, secret, c.t)); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(30 * time.Second)
	racing := newTestAuthenticator(t, staleTOTP{store, store.totp[u.ID]}, c)
	code := codeAt(t, secret, c.t)
	if _, err := racing.LoginWithCode(ctx, u.Email, "a fine passphrase", code, "", ""); err != nil {
		t.Fatalf("the first sign-in: %v", err)
	}
	if _, err := racing.LoginWithCode(ctx, u.Email, "a fine passphrase", code, "", ""); !errors.Is(err, auth.ErrInvalidSecondFactor) {
		t.Fatalf("the second sign-in with the same code: %v, want ErrInvalidSecondFactor", err)
	}
}

func TestResolve_AKeyIsScopedLikeItsCreatorIsNow(t *testing.T) {
	ctx, store := context.Background(), newFakeStore()
	owner := seedUser(t, store, "lead@example.com", auth.RoleAdmin, "a fine passphrase")
	a := newTestAuthenticator(t, store, &clock{t: time.Now()})
	_, plain, err := a.IssueAPIKey(ctx, &auth.Principal{Kind: auth.KindUser, UserID: owner.ID, Role: auth.RoleAdmin},
		auth.NewAPIKeyRequest{Name: "report", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}

	owner.Role, owner.ScopeMode, owner.DeniedSections = auth.RoleViewer, auth.ScopeModeTeams, []auth.Section{"logs"}
	store.users[owner.ID] = owner
	store.services[owner.ID] = []string{"payments"}

	p, err := a.Resolve(ctx, plain, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.AllowedServices(); len(got) != 1 || got[0] != "payments" {
		t.Errorf("the key reads %v, want only what its creator may see now", got)
	}
	if p.CanSeeSection("logs") {
		t.Error("the key reads a section its creator is refused")
	}
}

func TestFirstPasswordInUse_UntilItIsChanged(t *testing.T) {
	ctx, store := context.Background(), newFakeStore()
	const shipped = "the password in .env"
	cfg := testAuthConfig()
	cfg.BootstrapEmail, cfg.BootstrapPassword = "Owner@example.com", shipped
	a, err := auth.NewAuthenticator(auth.Options{Store: store, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	asked := func(email string) bool {
		t.Helper()
		first, err := a.FirstPasswordInUse(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		return first
	}

	if asked("owner@example.com") {
		t.Error("an account that does not exist has the first password")
	}
	owner, _, err := a.Bootstrap(ctx, cfg.BootstrapEmail, shipped)
	if err != nil {
		t.Fatal(err)
	}
	seedUser(t, store, "other@example.com", auth.RoleViewer, shipped)
	if !asked("owner@example.com") || asked("other@example.com") {
		t.Error("want the reminder for the bootstrapped owner and nobody else")
	}
	if err := a.ChangePassword(ctx, owner.ID, shipped, "a fine passphrase"); err != nil {
		t.Fatal(err)
	}
	if asked("owner@example.com") {
		t.Error("still reminded after the password was changed")
	}
}
