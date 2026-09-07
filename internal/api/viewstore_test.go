package api_test

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// memoryViews is the saved-view store in memory. It repeats the schema's two
// rules — one row per (user, route, name), and a view belongs to exactly one
// person — because those are the rules the endpoints are tested against.
type memoryViews struct {
	mu     sync.Mutex
	rows   []model.SavedView
	nextID int64
}

func newMemoryViews() *memoryViews { return &memoryViews{nextID: 1} }

func (m *memoryViews) ListViews(_ context.Context, userID int64, route string) ([]model.SavedView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.SavedView{}
	for _, view := range m.rows {
		if view.UserID != userID {
			continue
		}
		if route != "" && view.Route != route {
			continue
		}
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Route != out[j].Route {
			return out[i].Route < out[j].Route
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (m *memoryViews) SaveView(_ context.Context, view model.SavedView) (model.SavedView, error) {
	view.Name = strings.TrimSpace(view.Name)
	view.Route = strings.TrimSpace(view.Route)
	view.Query = strings.TrimPrefix(strings.TrimSpace(view.Query), "?")
	if err := view.Validate(); err != nil {
		return model.SavedView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for i, existing := range m.rows {
		if existing.UserID == view.UserID && existing.Route == view.Route && existing.Name == view.Name {
			m.rows[i].Query = view.Query
			return m.rows[i], nil
		}
	}
	view.ID = m.nextID
	m.nextID++
	m.rows = append(m.rows, view)
	return view, nil
}

func (m *memoryViews) DeleteView(_ context.Context, userID, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, view := range m.rows {
		if view.ID == id && view.UserID == userID {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return postgres.ErrViewNotFound
}
