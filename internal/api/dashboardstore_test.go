package api_test

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// memoryDashboards repeats the schema's two ownership rules, because they are
// what the endpoints are tested against: reading is mine plus my teams', and
// writing is mine alone.
type memoryDashboards struct {
	mu     sync.Mutex
	rows   []model.Dashboard
	nextID int64
	// teams maps a user to the teams they belong to, standing in for
	// team_members.
	teams map[int64][]int64
}

func newMemoryDashboards() *memoryDashboards {
	return &memoryDashboards{nextID: 1, teams: map[int64][]int64{}}
}

func (m *memoryDashboards) join(userID, teamID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.teams[userID] = append(m.teams[userID], teamID)
}

func (m *memoryDashboards) visible(d model.Dashboard, userID int64) bool {
	if d.UserID == userID {
		return true
	}
	if d.TeamID == nil {
		return false
	}
	for _, team := range m.teams[userID] {
		if team == *d.TeamID {
			return true
		}
	}
	return false
}

func (m *memoryDashboards) ListDashboards(_ context.Context, userID int64) ([]model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Dashboard{}
	for _, dashboard := range m.rows {
		if m.visible(dashboard, userID) {
			out = append(out, dashboard)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].UserID == userID) != (out[j].UserID == userID) {
			return out[i].UserID == userID
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (m *memoryDashboards) Dashboard(_ context.Context, userID, id int64) (model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, dashboard := range m.rows {
		if dashboard.ID == id && m.visible(dashboard, userID) {
			return dashboard, nil
		}
	}
	return model.Dashboard{}, postgres.ErrDashboardNotFound
}

func (m *memoryDashboards) CreateDashboard(_ context.Context, dashboard model.Dashboard) (model.Dashboard, error) {
	dashboard.Normalise()
	if err := dashboard.Validate(); err != nil {
		return model.Dashboard{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dashboard.ID = m.nextID
	m.nextID++
	if dashboard.Panels == nil {
		dashboard.Panels = []model.DashboardPanel{}
	}
	m.rows = append(m.rows, dashboard)
	return dashboard, nil
}

func (m *memoryDashboards) UpdateDashboard(_ context.Context, userID, id int64, patch model.DashboardPatch) (model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, dashboard := range m.rows {
		// The write predicate is the owner alone: a shared dashboard is
		// readable by a team, not editable by it.
		if dashboard.ID != id || dashboard.UserID != userID {
			continue
		}
		patch.ApplyTo(&dashboard)
		dashboard.Normalise()
		if err := dashboard.Validate(); err != nil {
			return model.Dashboard{}, err
		}
		m.rows[i] = dashboard
		return dashboard, nil
	}
	return model.Dashboard{}, postgres.ErrDashboardNotFound
}

func (m *memoryDashboards) DeleteDashboard(_ context.Context, userID, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, dashboard := range m.rows {
		if dashboard.ID == id && dashboard.UserID == userID {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return postgres.ErrDashboardNotFound
}
