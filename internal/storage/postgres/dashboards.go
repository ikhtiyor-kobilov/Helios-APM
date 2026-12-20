package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
)

// DashboardStore keeps the dashboards people build.
type DashboardStore struct {
	client *Client
}

func NewDashboardStore(c *Client) *DashboardStore {
	return &DashboardStore{client: c}
}

// maxDashboardsPerUser bounds one account's list; past it they are not
// dashboards but a filing system.
const maxDashboardsPerUser = 50

const dashboardColumns = `d.id, d.name, d.panels, d.shared, d.owner_user_id,
	coalesce(nullif(u.display_name, ''), u.email), d.created_at, d.updated_at`

// Dashboards is what a person may open: their own and everybody's shared
// ones, theirs first, then by name.
func (s *DashboardStore) Dashboards(ctx context.Context, viewerID int64) ([]model.Dashboard, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT `+dashboardColumns+`
FROM dashboards d JOIN users u ON u.id = d.owner_user_id
WHERE d.owner_user_id = $1 OR d.shared
ORDER BY (d.owner_user_id = $1) DESC, lower(d.name), d.id`, viewerID)
	if err != nil {
		return nil, fmt.Errorf("list dashboards: %w", err)
	}
	defer rows.Close()
	out := []model.Dashboard{}
	for rows.Next() {
		d, err := scanDashboard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *DashboardStore) Dashboard(ctx context.Context, id int64) (model.Dashboard, error) {
	row := s.client.Pool.QueryRow(ctx, `
SELECT `+dashboardColumns+`
FROM dashboards d JOIN users u ON u.id = d.owner_user_id WHERE d.id = $1`, id)
	return scanDashboard(row)
}

func (s *DashboardStore) CreateDashboard(ctx context.Context, d model.Dashboard) (model.Dashboard, error) {
	var count int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM dashboards WHERE owner_user_id = $1", d.OwnerID).Scan(&count); err != nil {
		return model.Dashboard{}, fmt.Errorf("count dashboards: %w", err)
	}
	if count >= maxDashboardsPerUser {
		return model.Dashboard{}, fmt.Errorf("%w: at most %d dashboards per person", model.ErrInvalid, maxDashboardsPerUser)
	}
	panels, err := json.Marshal(d.Panels)
	if err != nil {
		return model.Dashboard{}, fmt.Errorf("encode panels: %w", err)
	}
	var id int64
	if err := s.client.Pool.QueryRow(ctx, `
INSERT INTO dashboards (owner_user_id, name, panels, shared) VALUES ($1, $2, $3, $4) RETURNING id`,
		d.OwnerID, d.Name, panels, d.Shared).Scan(&id); err != nil {
		return model.Dashboard{}, fmt.Errorf("create dashboard: %w", err)
	}
	return s.Dashboard(ctx, id)
}

// UpdateDashboard replaces the name, panels and sharing; the owner stays.
func (s *DashboardStore) UpdateDashboard(ctx context.Context, d model.Dashboard) (model.Dashboard, error) {
	panels, err := json.Marshal(d.Panels)
	if err != nil {
		return model.Dashboard{}, fmt.Errorf("encode panels: %w", err)
	}
	tag, err := s.client.Pool.Exec(ctx, `
UPDATE dashboards SET name = $2, panels = $3, shared = $4, updated_at = now() WHERE id = $1`,
		d.ID, d.Name, panels, d.Shared)
	if err != nil {
		return model.Dashboard{}, fmt.Errorf("update dashboard %d: %w", d.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return model.Dashboard{}, model.ErrNotFound
	}
	return s.Dashboard(ctx, d.ID)
}

func (s *DashboardStore) DeleteDashboard(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM dashboards WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete dashboard %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

func scanDashboard(row scanner) (model.Dashboard, error) {
	var (
		d      model.Dashboard
		panels []byte
	)
	err := row.Scan(&d.ID, &d.Name, &panels, &d.Shared, &d.OwnerID, &d.Owner, &d.CreatedAt, &d.UpdatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.Dashboard{}, model.ErrNotFound
	case err != nil:
		return model.Dashboard{}, fmt.Errorf("scan dashboard: %w", err)
	}
	if err := json.Unmarshal(panels, &d.Panels); err != nil {
		return model.Dashboard{}, fmt.Errorf("decode panels of dashboard %d: %w", d.ID, err)
	}
	if d.Panels == nil {
		d.Panels = []model.DashboardPanel{}
	}
	return d, nil
}
