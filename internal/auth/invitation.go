package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Invitations are how the second person gets an account.
//
// The alternative — an owner types a password into a form and reads it out over
// chat — puts a working credential into a medium nobody controls, and leaves it
// there. An invitation puts a single-use, expiring token in the same medium
// instead: intercepting it is still bad, but it is bad once and it is visible,
// because the real invitee's link stops working.

// DefaultInvitationTTL is how long a link stays good. A week survives a
// holiday; a token that never expires is a password with better manners.
const DefaultInvitationTTL = 7 * 24 * time.Hour

// ErrInvitationInvalid covers every reason a token cannot be spent: unknown,
// expired, or already used. They are one error on purpose — telling an
// anonymous caller which of the three applies turns the accept endpoint into an
// oracle for guessing tokens.
var ErrInvitationInvalid = errors.New("auth: invitation is not usable")

// Invitation is an offer of an account at a role.
type Invitation struct {
	ID         int64
	Email      string
	Role       Role
	TokenHash  string
	InvitedBy  int64
	ExpiresAt  time.Time
	AcceptedAt *time.Time
	CreatedAt  time.Time
}

// Invitation states, as the console renders them.
const (
	InvitationPending  = "pending"
	InvitationAccepted = "accepted"
	InvitationExpired  = "expired"
)

// Status is what a list shows. Expiry is computed rather than stored, so a row
// nobody has looked at since it lapsed still reports the truth.
func (i Invitation) Status(now time.Time) string {
	switch {
	case i.AcceptedAt != nil:
		return InvitationAccepted
	case !now.Before(i.ExpiresAt):
		return InvitationExpired
	default:
		return InvitationPending
	}
}

// Usable reports whether this token may still be spent.
func (i Invitation) Usable(now time.Time) bool { return i.Status(now) == InvitationPending }

// Invite mints an invitation and returns the plaintext token exactly once.
//
// The rank rule is CreateUser's: an admin cannot invite an owner, because an
// invitation that grants more than its author holds is privilege escalation
// with a covering email.
func (a *Authenticator) Invite(ctx context.Context, actor *Principal, email string, role Role, ttl time.Duration) (Invitation, string, error) {
	if _, err := ParseRole(string(role)); err != nil {
		return Invitation{}, "", err
	}
	if actor == nil || !actor.Role.AtLeast(role) {
		return Invitation{}, "", fmt.Errorf("%w: inviting a %s needs at least that role", ErrForbidden, role)
	}

	email = NormalizeEmail(email)
	if !strings.Contains(email, "@") {
		return Invitation{}, "", errors.New("auth: an invitation needs an email address")
	}
	// An invitation to somebody who already has an account is a link that can
	// only fail, and it fails at the moment they click it rather than now.
	if _, err := a.store.UserByEmail(ctx, email); err == nil {
		return Invitation{}, "", fmt.Errorf("%w: %s already has an account", ErrForbidden, email)
	}

	if ttl <= 0 {
		ttl = DefaultInvitationTTL
	}
	plain, hash, err := NewToken()
	if err != nil {
		return Invitation{}, "", err
	}

	now := a.now()
	inv, err := a.store.CreateInvitation(ctx, Invitation{
		Email: email, Role: role, TokenHash: hash, InvitedBy: actor.UserID,
		ExpiresAt: now.Add(ttl), CreatedAt: now,
	})
	if err != nil {
		return Invitation{}, "", fmt.Errorf("auth: create invitation: %w", err)
	}
	return inv, plain, nil
}

// PendingInvitation resolves a token for the page that renders the accept form.
//
// It exists so an invitee learns the link is dead before typing a password into
// it, and it returns no token material of its own.
func (a *Authenticator) PendingInvitation(ctx context.Context, token string) (Invitation, error) {
	if strings.TrimSpace(token) == "" {
		return Invitation{}, ErrInvitationInvalid
	}
	inv, err := a.store.InvitationByTokenHash(ctx, HashToken(token))
	if err != nil || !inv.Usable(a.now()) {
		return Invitation{}, ErrInvitationInvalid
	}
	return inv, nil
}

// AcceptInvitation spends a token and creates the account it offered.
//
// The account is created at the role the invitation carries, not one the
// caller names: the payload comes from an anonymous request, and a role in it
// would be a self-service promotion.
func (a *Authenticator) AcceptInvitation(ctx context.Context, token, displayName, password string) (User, error) {
	inv, err := a.PendingInvitation(ctx, token)
	if err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password, a.params)
	if err != nil {
		return User{}, err
	}

	if displayName = strings.TrimSpace(displayName); displayName == "" {
		displayName = inv.Email
	}
	// Marking the invitation spent and creating the user are one call because
	// they must be one transaction: a crash between them either leaves a
	// reusable token or an account nobody can explain.
	user, err := a.store.AcceptInvitation(ctx, inv.ID, a.now(), NewUser{
		Email: inv.Email, DisplayName: displayName, Role: inv.Role,
		PasswordHash: hash, CreatedBy: inv.InvitedBy,
	})
	if err != nil {
		return User{}, fmt.Errorf("auth: accept invitation: %w", err)
	}
	return user, nil
}
