package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
)

// Saved views: a named filter set, private to one person.
//
// The store is deliberately thin. There is no sharing, no ordering column and
// no folder: every one of those is a product decision that has not been made,
// and a schema that anticipates them is a schema that has to be migrated when
// the decision goes another way.

// ErrViewNotFound is returned when a view does not exist, or belongs to
// somebody else — the two are the same answer on purpose, so an id probe
// cannot tell one from the other.
var ErrViewNotFound = errors.New("saved view not found")

// ViewStore reads and writes saved views.
type ViewStore struct {
	client *Client
}

func NewViewStore(c *Client) *ViewStore { return &ViewStore{client: c} }

// maxViewsPerUser bounds what one account can accumulate. A saved view is a
// shortcut, and an account with two hundred of them has a different problem
// that another two hundred will not fix.
const maxViewsPerUser = 100

// ListViews returns one person's views, optionally for a single route.
func (s *ViewStore) ListViews(ctx context.Context, userID int64, route string) ([]model.SavedView, error) {
	sql := `SELECT id, user_id, name, route, query, created_at, updated_at
FROM saved_views WHERE user_id = $1`
	args := []any{userID}
	if route != "" {
		sql += " AND route = $2"
		args = append(args, route)
	}
	sql += " ORDER BY route, lower(name)"

	rows, err := s.client.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("list saved views: %w", err)
	}
	defer rows.Close()

	views := []model.SavedView{}
	for rows.Next() {
		var view model.SavedView
		if err := rows.Scan(&view.ID, &view.UserID, &view.Name, &view.Route,
			&view.Query, &view.CreatedAt, &view.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan saved view: %w", err)
		}
		views = append(views, view)
	}
	return views, rows.Err()
}

// SaveView creates a view, or replaces the one that already carries the name
// on that route. Re-saving is what the console's one button does, and a second
// row with the same name would be indistinguishable in the menu.
func (s *ViewStore) SaveView(ctx context.Context, view model.SavedView) (model.SavedView, error) {
	view.Name = strings.TrimSpace(view.Name)
	view.Route = strings.TrimSpace(view.Route)
	view.Query = strings.TrimPrefix(strings.TrimSpace(view.Query), "?")
	if err := view.Validate(); err != nil {
		return model.SavedView{}, err
	}

	var count int
	if err := s.client.Pool.QueryRow(ctx,
		"SELECT count(*) FROM saved_views WHERE user_id = $1", view.UserID).Scan(&count); err != nil {
		return model.SavedView{}, fmt.Errorf("count saved views: %w", err)
	}
	if count >= maxViewsPerUser {
		return model.SavedView{}, fmt.Errorf("%w: at most %d saved views", model.ErrInvalid, maxViewsPerUser)
	}

	var saved model.SavedView
	err := s.client.Pool.QueryRow(ctx, `
INSERT INTO saved_views (user_id, name, route, query)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, route, name) DO UPDATE SET
	query = excluded.query, updated_at = now()
RETURNING id, user_id, name, route, query, created_at, updated_at`,
		view.UserID, view.Name, view.Route, view.Query).
		Scan(&saved.ID, &saved.UserID, &saved.Name, &saved.Route,
			&saved.Query, &saved.CreatedAt, &saved.UpdatedAt)
	if err != nil {
		return model.SavedView{}, fmt.Errorf("save view: %w", err)
	}
	return saved, nil
}

// DeleteView removes one of the caller's own views.
func (s *ViewStore) DeleteView(ctx context.Context, userID, id int64) error {
	tag, err := s.client.Pool.Exec(ctx,
		"DELETE FROM saved_views WHERE id = $1 AND user_id = $2", id, userID)
	if err != nil {
		return fmt.Errorf("delete saved view: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrViewNotFound
	}
	return nil
}

// View reads one of the caller's own views.
func (s *ViewStore) View(ctx context.Context, userID, id int64) (model.SavedView, error) {
	var view model.SavedView
	err := s.client.Pool.QueryRow(ctx, `
SELECT id, user_id, name, route, query, created_at, updated_at
FROM saved_views WHERE id = $1 AND user_id = $2`, id, userID).
		Scan(&view.ID, &view.UserID, &view.Name, &view.Route,
			&view.Query, &view.CreatedAt, &view.UpdatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.SavedView{}, ErrViewNotFound
	case err != nil:
		return model.SavedView{}, fmt.Errorf("read saved view: %w", err)
	}
	return view, nil
}
