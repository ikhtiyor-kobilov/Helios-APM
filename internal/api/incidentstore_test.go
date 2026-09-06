package api_test

import (
	"context"
	"sort"
	"sync"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

// The incident control plane in memory. The partial unique index is modelled,
// because "one open incident per alert" is the invariant the handlers are
// allowed to rely on.
type memoryIncidents struct {
	mu          sync.Mutex
	nextID      int64
	nextEventID int64
	incidents   map[int64]incident.Incident
	events      map[int64][]incident.Event

	nextAnnotationID int64
	annotations      []model.Annotation
}

func newMemoryIncidents() *memoryIncidents {
	return &memoryIncidents{
		incidents: map[int64]incident.Incident{},
		events:    map[int64][]incident.Event{},
	}
}

func (m *memoryIncidents) Incidents(_ context.Context, f incident.Filter) ([]incident.Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	wanted := make(map[incident.Status]struct{}, len(f.Statuses))
	for _, status := range f.Statuses {
		wanted[status] = struct{}{}
	}

	out := make([]incident.Incident, 0, len(m.incidents))
	for _, one := range m.incidents {
		if len(wanted) > 0 {
			if _, ok := wanted[one.Status]; !ok {
				continue
			}
		}
		if f.Service != "" && one.Service != f.Service {
			continue
		}
		if f.Services != nil && one.Service != "" && !containsString(f.Services, one.Service) {
			continue
		}
		out = append(out, one)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out, nil
}

func (m *memoryIncidents) Incident(_ context.Context, id int64) (incident.Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	one, ok := m.incidents[id]
	if !ok {
		return incident.Incident{}, model.ErrNotFound
	}
	return one, nil
}

func (m *memoryIncidents) CreateIncident(_ context.Context, one incident.Incident, first incident.Event) (incident.Incident, error) {
	if err := one.Validate(); err != nil {
		return incident.Incident{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if one.Fingerprint != "" {
		for _, existing := range m.incidents {
			if existing.Fingerprint == one.Fingerprint && existing.Status != incident.StatusResolved {
				return incident.Incident{}, model.ErrConflict
			}
		}
	}
	m.nextID++
	one.ID = m.nextID
	m.incidents[one.ID] = one
	if first.Kind != "" {
		m.appendLocked(one.ID, first)
	}
	return one, nil
}

func (m *memoryIncidents) UpdateIncident(_ context.Context, one incident.Incident) (incident.Incident, error) {
	if err := one.Validate(); err != nil {
		return incident.Incident{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[one.ID]; !ok {
		return incident.Incident{}, model.ErrNotFound
	}
	m.incidents[one.ID] = one
	return one, nil
}

func (m *memoryIncidents) AppendEvent(_ context.Context, id int64, event incident.Event) (incident.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[id]; !ok {
		return incident.Event{}, model.ErrNotFound
	}
	return m.appendLocked(id, event), nil
}

func (m *memoryIncidents) appendLocked(id int64, event incident.Event) incident.Event {
	m.nextEventID++
	event.ID = m.nextEventID
	event.IncidentID = id
	m.events[id] = append(m.events[id], event)
	return event
}

func (m *memoryIncidents) Timeline(_ context.Context, id int64) ([]incident.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]incident.Event(nil), m.events[id]...), nil
}

func (m *memoryIncidents) Annotations(_ context.Context, f model.AnnotationFilter) ([]model.Annotation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.Annotation, 0, len(m.annotations))
	for _, a := range m.annotations {
		if !a.Overlaps(f.Range) {
			continue
		}
		if f.Service != "" && a.Service != "" && a.Service != f.Service {
			continue
		}
		if f.Services != nil && a.Service != "" && !containsString(f.Services, a.Service) {
			continue
		}
		if f.IncidentID > 0 && a.IncidentID != f.IncidentID {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func (m *memoryIncidents) CreateAnnotation(_ context.Context, a model.Annotation) (model.Annotation, error) {
	if err := a.Validate(); err != nil {
		return model.Annotation{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextAnnotationID++
	a.ID = m.nextAnnotationID
	m.annotations = append(m.annotations, a)
	return a, nil
}

func (m *memoryIncidents) DeleteAnnotation(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, a := range m.annotations {
		if a.ID == id {
			m.annotations = append(m.annotations[:i], m.annotations[i+1:]...)
			return nil
		}
	}
	return model.ErrNotFound
}

// seed stores an incident directly, for tests about reading rather than
// declaring.
func (m *memoryIncidents) seed(one incident.Incident) incident.Incident {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	one.ID = m.nextID
	m.incidents[one.ID] = one
	return one
}

func containsString(haystack []string, needle string) bool {
	for _, value := range haystack {
		if value == needle {
			return true
		}
	}
	return false
}
