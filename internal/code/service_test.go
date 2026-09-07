package code

import (
	"context"
	"testing"
	"time"
)

// memoryStore is the store, in memory. It counts LoadIndex calls, because the
// service's one real responsibility beyond delegation is not rebuilding the
// symbol index per lookup.
type memoryStore struct {
	repositories map[int64]Repository
	index        Index
	hotspots     []Hotspot
	loads        int
	applied      []Index
	statuses     []IndexStatus
}

func newMemoryStore() *memoryStore {
	return &memoryStore{repositories: map[int64]Repository{
		1: func() Repository {
			repo := validRepo()
			repo.ID = 1
			repo.IndexedCommit = "abc123"
			repo.Status = StatusReady
			return repo
		}(),
	}}
}

func (m *memoryStore) ListRepositories(context.Context) ([]Repository, error) {
	out := []Repository{}
	for _, repo := range m.repositories {
		out = append(out, repo)
	}
	return out, nil
}
func (m *memoryStore) Repository(_ context.Context, id int64) (Repository, error) {
	repo, ok := m.repositories[id]
	if !ok {
		return Repository{}, ErrNotConfigured
	}
	return repo, nil
}
func (m *memoryStore) RepositoryForService(_ context.Context, service string) (Repository, error) {
	for _, repo := range m.repositories {
		if repo.Serves(service) {
			return repo, nil
		}
	}
	return Repository{}, ErrNotConfigured
}
func (m *memoryStore) CreateRepository(_ context.Context, repo Repository) (Repository, error) {
	repo.ID = int64(len(m.repositories) + 1)
	m.repositories[repo.ID] = repo
	return repo, nil
}
func (m *memoryStore) DeleteRepository(_ context.Context, id int64) error {
	delete(m.repositories, id)
	return nil
}
func (m *memoryStore) SetIndexingStatus(_ context.Context, _ int64, status IndexStatus, _ string) error {
	m.statuses = append(m.statuses, status)
	return nil
}
func (m *memoryStore) ApplyIndex(_ context.Context, index Index) error {
	m.applied = append(m.applied, index)
	m.index = index
	repo := m.repositories[index.RepositoryID]
	repo.IndexedCommit = index.Commit
	repo.Status = StatusReady
	m.repositories[index.RepositoryID] = repo
	return nil
}
func (m *memoryStore) LoadIndex(_ context.Context, _ int64) (Index, error) {
	m.loads++
	return m.index, nil
}
func (m *memoryStore) ListFindings(_ context.Context, _ FindingFilter) ([]Finding, error) {
	return m.index.Findings, nil
}
func (m *memoryStore) SaveHotspots(_ context.Context, _ int64, _ string, _, _ time.Time, hotspots []Hotspot) error {
	m.hotspots = hotspots
	return nil
}
func (m *memoryStore) ListHotspots(context.Context, int64, int) ([]Hotspot, error) {
	return m.hotspots, nil
}

func newTestService(t *testing.T) (*Service, *memoryStore, *fakeGit) {
	t.Helper()
	store := newMemoryStore()
	git := testTree()
	service := NewService(store).WithGit(func(Repository) Git { return git })
	return service, store, git
}

func TestServiceIndexesThenLocatesFromCache(t *testing.T) {
	service, store, git := newTestService(t)
	ctx := context.Background()

	index, err := service.Index(ctx, 1, true)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if index.Mode != ModeFull || len(store.applied) != 1 {
		t.Fatalf("index = %+v, applied = %d", index.Mode, len(store.applied))
	}
	if len(store.statuses) == 0 || store.statuses[0] != StatusIndexing {
		t.Fatalf("statuses = %v", store.statuses)
	}

	result, err := service.Locate(ctx, LocateRequest{
		Service: "orders-api", CodeFile: "/app/internal/pay/client.go", CodeLine: 4,
	})
	if err != nil {
		t.Fatalf("Locate: %v", err)
	}
	if len(result.Locations) == 0 || result.Locations[0].File != "internal/pay/client.go" {
		t.Fatalf("locations = %+v", result.Locations)
	}
	if result.Locations[0].Method != MethodCodeAttributes {
		t.Fatalf("method = %s", result.Locations[0].Method)
	}
	// The static finding at that line comes back with the mapping, so the
	// caller does not need a second request to learn the call is unbounded.
	if len(result.Findings) == 0 {
		t.Fatalf("findings at the located line = %+v", result.Findings)
	}

	// A second lookup must not rebuild the index.
	loadsAfterFirst := store.loads
	if _, err := service.Locate(ctx, LocateRequest{Service: "orders-api", CodeFile: "/app/internal/pay/client.go", CodeLine: 4}); err != nil {
		t.Fatalf("Locate: %v", err)
	}
	if store.loads != loadsAfterFirst {
		t.Fatalf("the index was reloaded: %d loads", store.loads)
	}

	// Re-indexing must invalidate it, or the console would keep answering from
	// a commit that no longer exists.
	git.head = "cccccccccccccccccccccccccccccccccccccccc"
	if _, err := service.Index(ctx, 1, true); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if _, err := service.Locate(ctx, LocateRequest{Service: "orders-api", CodeFile: "/app/internal/pay/client.go", CodeLine: 4}); err != nil {
		t.Fatalf("Locate: %v", err)
	}
	if store.loads <= loadsAfterFirst {
		t.Fatal("the cache survived a re-index")
	}
}

func TestServiceLocateWithoutARepositoryIsANormalState(t *testing.T) {
	service, _, _ := newTestService(t)
	_, err := service.Locate(context.Background(), LocateRequest{Service: "payments-api"})
	if err == nil {
		t.Fatal("an unmapped service resolved to a repository")
	}
	if !isNotConfigured(err) {
		t.Fatalf("error = %v, want ErrNotConfigured", err)
	}
}

func isNotConfigured(err error) bool {
	for err != nil {
		if err == ErrNotConfigured {
			return true
		}
		unwrapped, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapped.Unwrap()
	}
	return false
}

func TestServiceScoreHotspotsFillsInTheLastChangeFromGit(t *testing.T) {
	service, store, _ := newTestService(t)
	ctx := context.Background()
	if _, err := service.Index(ctx, 1, true); err != nil {
		t.Fatalf("Index: %v", err)
	}

	from := time.Now().Add(-time.Hour)
	hotspots, err := service.ScoreHotspots(ctx, 1, "orders-api", from, time.Now(), []LocationStats{
		{File: "internal/pay/client.go", Line: 4, Errors: 100, Executions: 120, LatencyNS: 5e9},
		{File: "internal/api/routes.go", Line: 7, Errors: 0, Executions: 900, LatencyNS: 1e9},
	})
	if err != nil {
		t.Fatalf("ScoreHotspots: %v", err)
	}
	if len(hotspots) != 2 || hotspots[0].File != "internal/pay/client.go" {
		t.Fatalf("hotspots = %+v", hotspots)
	}
	// The change term comes from the repository's history, which the fake git
	// reports as now — so it must be at, not near, the full weight.
	if hotspots[0].ChangeScore < WeightChange-0.5 {
		t.Fatalf("change score = %.2f", hotspots[0].ChangeScore)
	}
	if len(store.hotspots) != 2 {
		t.Fatalf("the window was not stored: %+v", store.hotspots)
	}
}

func TestServiceCorrelateDeploymentUsesStoredHotspots(t *testing.T) {
	service, store, _ := newTestService(t)
	ctx := context.Background()
	store.hotspots = []Hotspot{{
		LocationStats: LocationStats{File: "internal/pay/client.go", Line: 4}, Score: 90,
	}}

	deployed := time.Now().Add(-10 * time.Minute)
	out, err := service.CorrelateDeployment(ctx, 1, RegressionInput{
		Service: "orders-api", Version: "v2.8.1",
		DeployedAt: deployed, FirstBadAt: deployed.Add(90 * time.Second),
		Deltas: []MetricDelta{Delta("error_rate", 0.2, 18.3)},
		Hunks:  []Hunk{{File: "internal/pay/client.go", NewStart: 1, NewLines: 20}},
	})
	if err != nil {
		t.Fatalf("CorrelateDeployment: %v", err)
	}
	if out.Grade != RegressionHigh {
		t.Fatalf("grade = %s (%.1f): %v", out.Grade, out.Score, out.Reasons)
	}
	if len(out.ChangedHotspots) != 1 {
		t.Fatalf("the stored hotspots were not used: %+v", out)
	}
}
