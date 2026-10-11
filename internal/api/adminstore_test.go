package api_test

import (
	"context"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/model"
)

// In-memory stands-in for the three control-plane stores the admin panel and
// quick setup read. They exist for the same reason memoryDirectory does: these
// endpoints are HTTP logic, and exercising them against PostgreSQL would test
// the driver instead.

type memoryRegistry struct {
	mu      sync.Mutex
	entries map[string]model.ServiceRegistryEntry
}

func newMemoryRegistry() *memoryRegistry {
	return &memoryRegistry{entries: map[string]model.ServiceRegistryEntry{}}
}

func registryKey(service, environment string) string {
	if environment == "" {
		environment = "production"
	}
	return service + "|" + environment
}

func (m *memoryRegistry) Registry(_ context.Context, environment string) ([]model.ServiceRegistryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.ServiceRegistryEntry, 0, len(m.entries))
	for _, e := range m.entries {
		if environment != "" && e.Environment != environment {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (m *memoryRegistry) RegistryEntry(_ context.Context, service, environment string) (model.ServiceRegistryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[registryKey(service, environment)]
	if !ok {
		return model.ServiceRegistryEntry{}, model.ErrNotFound
	}
	return e, nil
}

func (m *memoryRegistry) UpdateRegistryEntry(_ context.Context, service, environment string, p model.RegistryPatch) (model.ServiceRegistryEntry, error) {
	if p.Tier != nil && (*p.Tier < 0 || *p.Tier > 5) {
		return model.ServiceRegistryEntry{}, model.ErrInvalid
	}
	if p.Application != nil {
		if err := model.ValidateApplicationName(*p.Application); err != nil {
			return model.ServiceRegistryEntry{}, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	key := registryKey(service, environment)
	e, ok := m.entries[key]
	if !ok {
		e = model.ServiceRegistryEntry{
			ID: int64(len(m.entries) + 1), Service: service, Tier: model.TierUnset,
			Environment: "production", FirstSeenAt: time.Now().UTC(), LastSeenAt: time.Now().UTC(),
		}
		if environment != "" {
			e.Environment = environment
		}
	}
	if p.DisplayName != nil {
		e.DisplayName = *p.DisplayName
	}
	if p.Team != nil {
		e.Team = *p.Team
	}
	if p.Tier != nil {
		e.Tier = *p.Tier
	}
	if p.RepositoryURL != nil {
		e.RepositoryURL = *p.RepositoryURL
	}
	if p.RunbookURL != nil {
		e.RunbookURL = *p.RunbookURL
	}
	if p.Application != nil {
		e.Application = *p.Application
	}
	m.entries[key] = e
	return e, nil
}

func (m *memoryRegistry) SetRegistryRetired(_ context.Context, service, environment string, retired bool) (model.ServiceRegistryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := registryKey(service, environment)
	e, ok := m.entries[key]
	if !ok {
		return model.ServiceRegistryEntry{}, model.ErrNotFound
	}
	if retired {
		at := time.Now().UTC()
		e.RetiredAt = &at
	} else {
		e.RetiredAt = nil
	}
	m.entries[key] = e
	return e, nil
}

func (m *memoryRegistry) DeleteRegistryEntry(_ context.Context, service, environment string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := registryKey(service, environment)
	if _, ok := m.entries[key]; !ok {
		return model.ErrNotFound
	}
	delete(m.entries, key)
	return nil
}

func (m *memoryRegistry) RetiredServices(_ context.Context, environment string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.entries))
	for _, e := range m.entries {
		if e.RetiredAt == nil || (environment != "" && e.Environment != environment) {
			continue
		}
		names = append(names, e.Service)
	}
	return names, nil
}

// fakePurger records what a purge asked for. The statements themselves are
// asserted in the ClickHouse package; what matters here is that the API reaches
// the purger at all, and only after the interlocks.
type fakePurger struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakePurger) PurgeService(_ context.Context, service, environment string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, service+"|"+environment)
	return f.PurgeTables(), nil
}

// fakeProvisioned stands in for the automatic rules a purged service leaves
// behind. Whether the right rows are chosen is the store's test; this one only
// proves the route reaches it, and only after the telemetry is gone.
type fakeProvisioned struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeProvisioned) DeleteAutomatic(_ context.Context, service, environment string) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, 0, f.err
	}
	f.calls = append(f.calls, service+"|"+environment)
	return 3, 1, nil
}

func (f *fakePurger) PurgeTables() []string {
	return []string{"spans", "trace_index", "logs", "metrics", "profiles"}
}

type memorySettings struct {
	mu        sync.Mutex
	settings  model.InstanceSettings
	updatedBy int64
	saved     bool
}

func newMemorySettings() *memorySettings {
	s := model.DefaultSettings()
	s.OTLPHTTPEndpoint = "https://helios.example.com:4318"
	s.OTLPGRPCEndpoint = "helios.example.com:4317"
	return &memorySettings{settings: s}
}

func (m *memorySettings) Settings(context.Context) (model.InstanceSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}

func (m *memorySettings) SaveSettings(_ context.Context, in model.InstanceSettings, updatedBy int64) (model.InstanceSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings, m.updatedBy, m.saved = in, updatedBy, true
	return in, nil
}

type memoryIngestEvents struct {
	mu        sync.Mutex
	summaries []ingest.Summary
	filter    ingest.SummaryFilter
}

func (m *memoryIngestEvents) IngestSummary(_ context.Context, f ingest.SummaryFilter) ([]ingest.Summary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.filter = f
	return m.summaries, nil
}

func (m *memoryIngestEvents) set(summaries ...ingest.Summary) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.summaries = summaries
}

// fakeRetention records what a settings write pushed into storage, so a test
// can assert that a retention change reaches the TTLs rather than only the row.
type fakeRetention struct {
	applied []model.RetentionPolicy
	err     error
}

func (f *fakeRetention) ApplyRetention(_ context.Context, policy model.RetentionPolicy) error {
	if f.err != nil {
		return f.err
	}
	f.applied = append(f.applied, policy)
	return nil
}

func (f *fakeRetention) RetentionTables() []string { return []string{"spans", "service_ops_1m"} }
