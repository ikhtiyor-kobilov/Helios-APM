package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

func TestInviteMintsASingleUseToken(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)}
	a := newTestAuthenticator(t, store, c)
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	inv, token, err := a.Invite(context.Background(), admin, "New.Person@Example.com", auth.RoleEditor, 0)
	if err != nil {
		t.Fatalf("Invite: %v", err)
	}
	if inv.Email != "new.person@example.com" {
		t.Errorf("email not normalised: %q", inv.Email)
	}
	if token == "" || inv.TokenHash == token {
		t.Fatal("the plaintext token must be returned and must not be what is stored")
	}
	if inv.TokenHash != auth.HashToken(token) {
		t.Error("stored digest does not match the token handed out")
	}
	if want := c.t.Add(auth.DefaultInvitationTTL); !inv.ExpiresAt.Equal(want) {
		t.Errorf("expiry = %v, want the default TTL %v", inv.ExpiresAt, want)
	}

	user, err := a.AcceptInvitation(context.Background(), token, "New Person", "correct horse battery staple")
	if err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}
	if user.Role != auth.RoleEditor {
		t.Errorf("role = %s, want the invited editor", user.Role)
	}
	if user.Email != "new.person@example.com" {
		t.Errorf("email = %q, want the invited address", user.Email)
	}

	// Spent: a link forwarded on must not create a second account.
	if _, err := a.AcceptInvitation(context.Background(), token, "Someone Else", "correct horse battery staple"); !errors.Is(err, auth.ErrInvitationInvalid) {
		t.Errorf("second accept error = %v, want ErrInvitationInvalid", err)
	}
}

func TestAcceptInvitationRefusesExpiredAndUnknownTokens(t *testing.T) {
	store := newFakeStore()
	c := &clock{t: time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)}
	a := newTestAuthenticator(t, store, c)
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	_, token, err := a.Invite(context.Background(), admin, "late@example.com", auth.RoleViewer, time.Hour)
	if err != nil {
		t.Fatalf("Invite: %v", err)
	}

	c.t = c.t.Add(2 * time.Hour)
	if _, err := a.PendingInvitation(context.Background(), token); !errors.Is(err, auth.ErrInvitationInvalid) {
		t.Errorf("expired token error = %v, want ErrInvitationInvalid", err)
	}
	if _, err := a.AcceptInvitation(context.Background(), "not-a-token", "x", "correct horse battery staple"); !errors.Is(err, auth.ErrInvitationInvalid) {
		t.Errorf("unknown token error = %v, want ErrInvitationInvalid", err)
	}
}

func TestInviteRefusesARoleTheActorDoesNotHold(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now().UTC()})
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	if _, _, err := a.Invite(context.Background(), admin, "boss@example.com", auth.RoleOwner, 0); !errors.Is(err, auth.ErrForbidden) {
		t.Errorf("error = %v, want ErrForbidden: an admin must not invite an owner", err)
	}
}

func TestInviteRefusesAnAddressThatAlreadyHasAnAccount(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now().UTC()})
	seedUser(t, store, "taken@example.com", auth.RoleViewer, "correct horse battery staple")
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	if _, _, err := a.Invite(context.Background(), admin, "taken@example.com", auth.RoleViewer, 0); !errors.Is(err, auth.ErrForbidden) {
		t.Errorf("error = %v, want ErrForbidden: the link could only ever fail", err)
	}
}

func TestAcceptInvitationRejectsAWeakPassword(t *testing.T) {
	store := newFakeStore()
	a := newTestAuthenticator(t, store, &clock{t: time.Now().UTC()})
	admin := &auth.Principal{Kind: auth.KindUser, UserID: 1, Role: auth.RoleAdmin}

	_, token, err := a.Invite(context.Background(), admin, "weak@example.com", auth.RoleViewer, 0)
	if err != nil {
		t.Fatalf("Invite: %v", err)
	}
	if _, err := a.AcceptInvitation(context.Background(), token, "", "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Errorf("error = %v, want ErrWeakPassword", err)
	}
}

func TestInvitationStatus(t *testing.T) {
	now := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	accepted := now.Add(-time.Hour)

	cases := []struct {
		name string
		inv  auth.Invitation
		want string
	}{
		{"pending", auth.Invitation{ExpiresAt: now.Add(time.Hour)}, auth.InvitationPending},
		{"expired", auth.Invitation{ExpiresAt: now.Add(-time.Minute)}, auth.InvitationExpired},
		{"accepted beats expired", auth.Invitation{ExpiresAt: now.Add(-time.Minute), AcceptedAt: &accepted}, auth.InvitationAccepted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.inv.Status(now); got != tc.want {
				t.Errorf("Status() = %q, want %q", got, tc.want)
			}
		})
	}
}
