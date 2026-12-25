package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
)

// RFC 6238 appendix B, SHA-1, cut to six digits: the secret is the ASCII
// "12345678901234567890" in base32, and T=59s is step 1.
func TestTOTPCode_MatchesTheRFCVector(t *testing.T) {
	code, err := auth.TOTPCode("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", 1)
	if err != nil {
		t.Fatal(err)
	}
	if code != "287082" {
		t.Fatalf("code = %s, want 287082", code)
	}
}

func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := auth.TOTPCode(secret, at.Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestTwoStepSignIn(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	user := seedUser(t, store, "sre@example.com", auth.RoleEditor, "a fine passphrase")
	a := newTestAuthenticator(t, store, c)

	secret, uri, err := a.BeginTOTP(ctx, user.ID, user.Email)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "otpauth://totp/SIRIUS:") || !strings.Contains(uri, "secret="+secret) {
		t.Fatalf("uri = %s", uri)
	}

	// Pending: the password alone still signs in, so a setup abandoned
	// halfway locks nobody out.
	if _, err := a.Login(ctx, user.Email, "a fine passphrase", "", ""); err != nil {
		t.Fatalf("pending secret must not ask for a code: %v", err)
	}
	if _, err := a.EnableTOTP(ctx, user.ID, "000000"); !errors.Is(err, auth.ErrInvalidSecondFactor) {
		t.Fatalf("wrong code enabled it: %v", err)
	}
	recovery, err := a.EnableTOTP(ctx, user.ID, codeAt(t, secret, c.t))
	if err != nil || len(recovery) != 10 {
		t.Fatalf("enable: %v, %d codes", err, len(recovery))
	}

	if _, err := a.Login(ctx, user.Email, "a fine passphrase", "", ""); !errors.Is(err, auth.ErrSecondFactorRequired) {
		t.Fatalf("no code: %v, want ErrSecondFactorRequired", err)
	}

	// The code that enabled it is spent: the next step's code works, once.
	c.t = c.t.Add(30 * time.Second)
	next := codeAt(t, secret, c.t)
	if _, err := a.LoginWithCode(ctx, user.Email, "a fine passphrase", next, "", ""); err != nil {
		t.Fatalf("right code refused: %v", err)
	}
	if _, err := a.LoginWithCode(ctx, user.Email, "a fine passphrase", next, "", ""); !errors.Is(err, auth.ErrInvalidSecondFactor) {
		t.Fatalf("a code must not sign in twice: %v", err)
	}

	// A recovery code, typed in capitals without its dash, works once.
	typed := strings.ToUpper(strings.ReplaceAll(recovery[0], "-", ""))
	if _, err := a.LoginWithCode(ctx, user.Email, "a fine passphrase", typed, "", ""); err != nil {
		t.Fatalf("recovery code refused: %v", err)
	}
	if _, err := a.LoginWithCode(ctx, user.Email, "a fine passphrase", recovery[0], "", ""); !errors.Is(err, auth.ErrInvalidSecondFactor) {
		t.Fatalf("a recovery code must be spent: %v", err)
	}
	if status, _ := a.TOTPStatus(ctx, user.ID); !status.Enabled || status.RecoveryLeft != 9 {
		t.Fatalf("status = %+v", status)
	}

	if _, _, err := a.BeginTOTP(ctx, user.ID, user.Email); !errors.Is(err, auth.ErrTOTPAlreadyOn) {
		t.Fatalf("a new secret over a working one: %v", err)
	}
	if err := a.DisableTOTP(ctx, user.ID, "wrong"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("disable without the password: %v", err)
	}
	if err := a.DisableTOTP(ctx, user.ID, "a fine passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Login(ctx, user.Email, "a fine passphrase", "", ""); err != nil {
		t.Fatalf("off again, the password is enough: %v", err)
	}
}
