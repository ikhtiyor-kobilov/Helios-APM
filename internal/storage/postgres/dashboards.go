package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
)

// Dashboards: an ordered list of panels plus a window, owned by a person and
// optionally readable by a team.
//
// Two rules run through every query here. The owner is always a parameter, never
// a column the caller can name, so a body cannot plant a dashboard in somebody
// else's list. And reading is wider than writing: a team member may open a
// dashboard shared with their team, but only the owner may change or delete it.
// That is the smallest thing that answers "the team's dashboard" without
// inventing a per-object ACL beside roles, teams and API-key scopes.

// ErrDashboardNotFound is returned when a dashboard does not exist, or is not
// visible to the caller. The two are the same answer on purpose: a 403 would
// confirm that an id exists.
var ErrDashboardNotFound = errors.New("dashboard not found")

// DashboardStore reads and writes dashboards and their panels.
type DashboardStore struct {
	client *Client
}

func NewDashboardStore(c *Client) *DashboardStore { return &DashboardStore{client: c} }

// maxDashboardsPerUser bounds what one account can accumulate. A dashboard is
// a morning glance; an account with fifty of them has a different problem.
const maxDashboardsPerUser = 50

// visibleToUser is the read predicate: mine, plus the ones shared with a team
// I belong to. It is a fragment rather than a view so the same reasoning is in
// one place and every query that reads a dashboard uses it.
const visibleToUser = `(d.user_id = $1 OR (d.team_id IS NOT NULL AND d.team_id IN (
	SELECT team_id FROM team_members WHERE user_id = $1)))`

const dashboardColumns = `d.id, d.user_id, d.team_id, d.name, d.description,
	d.time_window, d.created_at, d.updated_at`

// ListDashboards returns everything the caller may open, their own first.
func (s *DashboardStore) ListDashboards(ctx context.Context, userID int64) ([]model.Dashboard, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT `+dashboardColumns+`
FROM dashboards d
WHERE `+visibleToUser+`
-- Mine first: a list that opens with somebody else's shared dashboard reads
-- like the wrong account is logged in.
ORDER BY (d.user_id = $1) DESC, lower(d.name)`, userID)
	if err != nil {
		return nil, fmt.Errorf("list dashboards: %w", err)
	}
	defer rows.Close()

	dashboards := []model.Dashboard{}
	byID := map[int64]int{}
	for rows.Next() {
		dashboard, err := scanDashboard(rows)
		if err != nil {
			return nil, err
		}
		byID[dashboard.ID] = len(dashboards)
		dashboards = append(dashboards, dashboard)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(dashboards) == 0 {
		return dashboards, nil
	}

	// The panels come back in one query rather than one per dashboard: the
	// list screen renders a panel count and the editor opens from the same
	// payload, and N+1 queries for a page somebody refreshes on a timer is the
	// kind of cost that only shows up on a busy instance.
	ids := make([]int64, 0, len(dashboards))
	for _, dashboard := range dashboards {
		ids = append(ids, dashboard.ID)
	}
	panelRows, err := s.client.Pool.Query(ctx, `
SELECT dashboard_id, id, position, title, kind, params, chart, span
FROM dashboard_panels WHERE dashboard_id = ANY($1) ORDER BY dashboard_id, position`, ids)
	if err != nil {
		return nil, fmt.Errorf("list dashboard panels: %w", err)
	}
	defer panelRows.Close()

	for panelRows.Next() {
		var dashboardID int64
		panel, err := scanPanel(panelRows, &dashboardID)
		if err != nil {
			return nil, err
		}
		if at, ok := byID[dashboardID]; ok {
			dashboards[at].Panels = append(dashboards[at].Panels, panel)
		}
	}
	return dashboards, panelRows.Err()
}

// Dashboard reads one the caller may open, with its panels.
func (s *DashboardStore) Dashboard(ctx context.Context, userID, id int64) (model.Dashboard, error) {
	row := s.client.Pool.QueryRow(ctx, `
SELECT `+dashboardColumns+`
FROM dashboards d WHERE d.id = $2 AND `+visibleToUser, userID, id)

	dashboard, err := scanDashboard(row)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.Dashboard{}, ErrDashboardNotFound
	case err != nil:
		return model.Dashboard{}, err
	}

	panels, err := s.panels(ctx, s.client.Pool, dashboard.ID)
	if err != nil {
		return model.Dashboard{}, err
	}
	dashboard.Panels = panels
	return dashboard, nil
}

// CreateDashboard stores a new dashboard and its panels in one transaction: a
// dashboard whose panels failed to insert is a blank screen with a name, and
// the console would have no way to tell it from one somebody emptied.
func (s *DashboardStore) CreateDashboard(ctx context.Context, dashboard model.Dashboard) (model.Dashboard, error) {
	dashboard.Normalise()
	if err := dashboard.Validate(); err != nil {
		return model.Dashboard{}, err
	}

	var count int
	if err := s.client.Pool.QueryRow(ctx,
		"SELECT count(*) FROM dashboards WHERE user_id = $1", dashboard.UserID).Scan(&count); err != nil {
		return model.Dashboard{}, fmt.Errorf("count dashboards: %w", err)
	}
	if count >= maxDashboardsPerUser {
		return model.Dashboard{}, fmt.Errorf("%w: at most %d dashboards", model.ErrInvalid, maxDashboardsPerUser)
	}

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return model.Dashboard{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
INSERT INTO dashboards (user_id, team_id, name, description, time_window)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, team_id, name, description, time_window, created_at, updated_at`,
		dashboard.UserID, dashboard.TeamID, dashboard.Name, dashboard.Description, dashboard.Window)

	saved, err := scanDashboard(row)
	if err != nil {
		return model.Dashboard{}, dashboardWriteError(err)
	}
	if err := replacePanels(ctx, tx, saved.ID, dashboard.Panels); err != nil {
		return model.Dashboard{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Dashboard{}, fmt.Errorf("commit dashboard: %w", err)
	}

	saved.Panels = dashboard.Panels
	if saved.Panels == nil {
		saved.Panels = []model.DashboardPanel{}
	}
	return saved, nil
}

// UpdateDashboard applies a patch. Only the owner may: a shared dashboard is
// readable by a team, not editable by it, so the write predicate is the user id
// alone rather than visibleToUser.
func (s *DashboardStore) UpdateDashboard(ctx context.Context, userID, id int64, patch model.DashboardPatch) (model.Dashboard, error) {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return model.Dashboard{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Read the current row under the transaction, apply the patch in Go and
	// write it back whole. Building a partial UPDATE from the set fields would
	// mean a second place that knows what a dashboard's columns are, and the
	// validation below needs the merged value anyway.
	current, err := scanDashboard(tx.QueryRow(ctx, `
SELECT `+dashboardColumns+`
FROM dashboards d WHERE d.id = $1 AND d.user_id = $2 FOR UPDATE`, id, userID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.Dashboard{}, ErrDashboardNotFound
	case err != nil:
		return model.Dashboard{}, err
	}

	patch.ApplyTo(&current)
	current.Normalise()
	if err := current.Validate(); err != nil {
		return model.Dashboard{}, err
	}

	updated, err := scanDashboard(tx.QueryRow(ctx, `
UPDATE dashboards SET team_id = $3, name = $4, description = $5, time_window = $6, updated_at = now()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, team_id, name, description, time_window, created_at, updated_at`,
		id, userID, current.TeamID, current.Name, current.Description, current.Window))
	if err != nil {
		return model.Dashboard{}, dashboardWriteError(err)
	}

	if patch.Panels != nil {
		// Panels are replaced wholesale. A dashboard is edited as a document —
		// add one, move two, save — and a per-panel merge would be three more
		// endpoints and a conflict nobody can resolve at this size.
		if err := replacePanels(ctx, tx, id, current.Panels); err != nil {
			return model.Dashboard{}, err
		}
		updated.Panels = current.Panels
	} else {
		panels, err := s.panels(ctx, tx, id)
		if err != nil {
			return model.Dashboard{}, err
		}
		updated.Panels = panels
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Dashboard{}, fmt.Errorf("commit dashboard: %w", err)
	}
	if updated.Panels == nil {
		updated.Panels = []model.DashboardPanel{}
	}
	return updated, nil
}

// DeleteDashboard removes one of the caller's own. Panels go with it through
// the foreign key.
func (s *DashboardStore) DeleteDashboard(ctx context.Context, userID, id int64) error {
	tag, err := s.client.Pool.Exec(ctx,
		"DELETE FROM dashboards WHERE id = $1 AND user_id = $2", id, userID)
	if err != nil {
		return fmt.Errorf("delete dashboard: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDashboardNotFound
	}
	return nil
}

// querier is the part of pgx both a pool and a transaction satisfy, so the
// panel read is written once and used from either.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *DashboardStore) panels(ctx context.Context, q querier, dashboardID int64) ([]model.DashboardPanel, error) {
	rows, err := q.Query(ctx, `
SELECT id, position, title, kind, params, chart, span
FROM dashboard_panels WHERE dashboard_id = $1 ORDER BY position`, dashboardID)
	if err != nil {
		return nil, fmt.Errorf("read dashboard panels: %w", err)
	}
	defer rows.Close()

	panels := []model.DashboardPanel{}
	for rows.Next() {
		panel, err := scanPanel(rows, nil)
		if err != nil {
			return nil, err
		}
		panels = append(panels, panel)
	}
	return panels, rows.Err()
}

func replacePanels(ctx context.Context, tx pgx.Tx, dashboardID int64, panels []model.DashboardPanel) error {
	if _, err := tx.Exec(ctx, "DELETE FROM dashboard_panels WHERE dashboard_id = $1", dashboardID); err != nil {
		return fmt.Errorf("clear dashboard panels: %w", err)
	}
	for i := range panels {
		panel := &panels[i]
		params, err := json.Marshal(panel.Params)
		if err != nil {
			return fmt.Errorf("encode panel parameters: %w", err)
		}
		if err := tx.QueryRow(ctx, `
INSERT INTO dashboard_panels (dashboard_id, position, title, kind, params, chart, span)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			dashboardID, panel.Position, panel.Title, string(panel.Kind), params, panel.Chart, panel.Span).
			Scan(&panel.ID); err != nil {
			return fmt.Errorf("insert dashboard panel: %w", err)
		}
	}
	return nil
}

func scanDashboard(r row) (model.Dashboard, error) {
	var dashboard model.Dashboard
	if err := r.Scan(&dashboard.ID, &dashboard.UserID, &dashboard.TeamID, &dashboard.Name,
		&dashboard.Description, &dashboard.Window, &dashboard.CreatedAt, &dashboard.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Dashboard{}, err
		}
		return model.Dashboard{}, fmt.Errorf("scan dashboard: %w", err)
	}
	dashboard.Panels = []model.DashboardPanel{}
	return dashboard, nil
}

func scanPanel(r row, dashboardID *int64) (model.DashboardPanel, error) {
	var (
		panel  model.DashboardPanel
		kind   string
		params []byte
	)
	dest := []any{&panel.ID, &panel.Position, &panel.Title, &kind, &params, &panel.Chart, &panel.Span}
	if dashboardID != nil {
		dest = append([]any{dashboardID}, dest...)
	}
	if err := r.Scan(dest...); err != nil {
		return model.DashboardPanel{}, fmt.Errorf("scan dashboard panel: %w", err)
	}
	panel.Kind = model.PanelKind(kind)
	panel.Params = map[string]string{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &panel.Params); err != nil {
			return model.DashboardPanel{}, fmt.Errorf("decode panel parameters: %w", err)
		}
	}
	return panel, nil
}

// dashboardWriteError turns the one constraint a person can trip into an
// answer they can act on. Everything else is a bug and stays a 500.
func dashboardWriteError(err error) error {
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: a dashboard with that name already exists", model.ErrInvalid)
	}
	return fmt.Errorf("write dashboard: %w", err)
}
