package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

const invitationColumns = `id, email, role, token_hash, coalesce(invited_by, 0),
	expires_at, accepted_at, created_at`

func (s *IdentityStore) CreateInvitation(ctx context.Context, inv auth.Invitation) (auth.Invitation, error) {
	var invitedBy any
	if inv.InvitedBy > 0 {
		invitedBy = inv.InvitedBy
	}
	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO invitations (email, role, token_hash, invited_by, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+invitationColumns,
		auth.NormalizeEmail(inv.Email), string(inv.Role), inv.TokenHash, invitedBy, inv.ExpiresAt)

	created, err := scanInvitation(row)
	if err != nil {
		return auth.Invitation{}, fmt.Errorf("create invitation for %s: %w", inv.Email, err)
	}
	return created, nil
}

func (s *IdentityStore) InvitationByTokenHash(ctx context.Context, hash string) (auth.Invitation, error) {
	row := s.client.Pool.QueryRow(ctx,
		"SELECT "+invitationColumns+" FROM invitations WHERE token_hash = $1", hash)
	inv, err := scanInvitation(row)
	if err != nil {
		return auth.Invitation{}, err
	}
	return inv, nil
}

func (s *IdentityStore) ListInvitations(ctx context.Context) ([]auth.Invitation, error) {
	rows, err := s.client.Pool.Query(ctx,
		"SELECT "+invitationColumns+" FROM invitations ORDER BY created_at DESC")
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	defer rows.Close()

	out := make([]auth.Invitation, 0, 16)
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// DeleteInvitation withdraws an offer. It removes the row rather than marking
// it, because a withdrawn invitation has nothing left to say: the token must
// stop working, and an audit line already records that it was withdrawn.
func (s *IdentityStore) DeleteInvitation(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM invitations WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete invitation %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// AcceptInvitation spends the token and creates the account in one transaction.
//
// The UPDATE carries its own "not yet accepted" condition rather than trusting
// the caller's earlier read: two people opening the same link at the same
// moment both pass that read, and only one of them may get an account.
func (s *IdentityStore) AcceptInvitation(ctx context.Context, id int64, at time.Time, u auth.NewUser) (auth.User, error) {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return auth.User{}, fmt.Errorf("begin accept invitation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
UPDATE invitations SET accepted_at = $2
WHERE id = $1 AND accepted_at IS NULL AND expires_at > $2`, id, at)
	if err != nil {
		return auth.User{}, fmt.Errorf("mark invitation %d accepted: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return auth.User{}, auth.ErrInvitationInvalid
	}

	var createdBy any
	if u.CreatedBy > 0 {
		createdBy = u.CreatedBy
	}
	row := tx.QueryRow(ctx, `
INSERT INTO users (email, display_name, role, password_hash, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+userColumns,
		auth.NormalizeEmail(u.Email), u.DisplayName, string(u.Role), u.PasswordHash, createdBy)

	user, err := scanUser(row)
	if err != nil {
		return auth.User{}, fmt.Errorf("create invited user %s: %w", u.Email, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return auth.User{}, fmt.Errorf("commit accept invitation: %w", err)
	}
	return user, nil
}

func scanInvitation(row scanner) (auth.Invitation, error) {
	var (
		inv  auth.Invitation
		role string
	)
	err := row.Scan(&inv.ID, &inv.Email, &role, &inv.TokenHash, &inv.InvitedBy,
		&inv.ExpiresAt, &inv.AcceptedAt, &inv.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return auth.Invitation{}, model.ErrNotFound
	case err != nil:
		return auth.Invitation{}, fmt.Errorf("scan invitation: %w", err)
	}
	inv.Role = auth.Role(role)
	return inv, nil
}
