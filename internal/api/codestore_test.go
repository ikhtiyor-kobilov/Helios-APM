package api_test

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/code"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// memoryCodeIntel is the code intelligence surface, in memory. It records what
// it was asked, because half of what these endpoints can get wrong is passing
// the wrong thing down.
type memoryCodeIntel struct {
	// queued records the jobs handed to the indexing queue, and noQueue makes
	// the fake behave like a deployment without one.
	queued  []code.IndexJob
	noQueue bool

	mu           sync.Mutex
	repositories map[int64]code.Repository
	nextID       int64

	indexed     []int64
	fullRuns    []bool
	lastLocate  code.LocateRequest
	lastFilter  code.FindingFilter
	hotspots    []code.Hotspot
	findings    []code.Finding
	locations   []code.Location
	blame       []code.BlameLine
	commits     []code.Commit
	hunks       []code.Hunk
	locateError error

	lastAnalyze  code.AnalyzeRequest
	lastProve    code.ProveRequest
	analyzeError error
}

func newMemoryCodeIntel() *memoryCodeIntel {
	intel := &memoryCodeIntel{repositories: map[int64]code.Repository{}, nextID: 1}
	intel.repositories[1] = code.Repository{
		ID: 1, Name: "orders", Provider: code.ProviderGitHub,
		URL: "https://github.com/acme/orders", ProjectIdentifier: "acme/orders",
		DefaultBranch: "main", LocalPath: "/srv/repos/orders",
		Services: []string{"orders-api"}, Status: code.StatusReady,
		IndexedCommit: "abc123",
	}
	intel.nextID = 2
	intel.findings = []code.Finding{{
		ID: "f1", RuleID: "RULE-001", Rule: "HTTP call without explicit timeout",
		Severity: code.SeverityHigh, File: "internal/pay/client.go", Line: 184, Function: "Charge",
	}}
	intel.hotspots = []code.Hotspot{{
		LocationStats: code.LocationStats{File: "internal/pay/client.go", Line: 184, Errors: 18392},
		Score:         88, Grade: "🔥",
	}}
	intel.locations = []code.Location{{
		File: "internal/pay/client.go", Line: 184, Function: "Charge",
		Method: code.MethodCodeAttributes, Confidence: 1,
	}}
	intel.blame = []code.BlameLine{{Line: 184, SHA: "abc123", Author: "Ada", When: time.Now()}}
	intel.commits = []code.Commit{{SHA: "abc123", Short: "abc123", Author: "Ada", Subject: "fix: bound the call"}}
	intel.hunks = []code.Hunk{{File: "internal/pay/client.go", NewStart: 180, NewLines: 8}}
	return intel
}

func (m *memoryCodeIntel) ListRepositories(context.Context) ([]code.Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]code.Repository, 0, len(m.repositories))
	for _, repo := range m.repositories {
		out = append(out, repo)
	}
	return out, nil
}

func (m *memoryCodeIntel) Repository(_ context.Context, id int64) (code.Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	repo, ok := m.repositories[id]
	if !ok {
		return code.Repository{}, postgres.ErrRepositoryNotFound
	}
	return repo, nil
}

func (m *memoryCodeIntel) CreateRepository(_ context.Context, repo code.Repository) (code.Repository, error) {
	repo = repo.Normalize()
	if err := repo.Validate(); err != nil {
		return code.Repository{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	repo.ID = m.nextID
	repo.Status = code.StatusPending
	m.nextID++
	m.repositories[repo.ID] = repo
	return repo, nil
}

func (m *memoryCodeIntel) DeleteRepository(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.repositories[id]; !ok {
		return postgres.ErrRepositoryNotFound
	}
	delete(m.repositories, id)
	return nil
}

func (m *memoryCodeIntel) Index(_ context.Context, id int64, full bool) (code.Index, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.repositories[id]; !ok {
		return code.Index{}, postgres.ErrRepositoryNotFound
	}
	m.indexed = append(m.indexed, id)
	m.fullRuns = append(m.fullRuns, full)
	mode := code.ModeIncremental
	if full {
		mode = code.ModeFull
	}
	return code.Index{
		RepositoryID: id, Commit: "abc123", Mode: mode,
		Files: []string{"internal/pay/client.go"}, Languages: []string{"go"},
	}, nil
}

func (m *memoryCodeIntel) Symbols(_ context.Context, id int64, file string) ([]code.Symbol, error) {
	if _, ok := m.repositories[id]; !ok {
		return nil, postgres.ErrRepositoryNotFound
	}
	return []code.Symbol{{File: file, Name: "Charge", Kind: code.SymbolFunction, StartLine: 180}}, nil
}

func (m *memoryCodeIntel) Routes(_ context.Context, id int64) ([]code.Route, error) {
	if _, ok := m.repositories[id]; !ok {
		return nil, postgres.ErrRepositoryNotFound
	}
	return []code.Route{{Method: "POST", Path: "/api/orders", Handler: "createOrder"}}, nil
}

func (m *memoryCodeIntel) Findings(_ context.Context, filter code.FindingFilter) ([]code.Finding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastFilter = filter
	return m.findings, nil
}

func (m *memoryCodeIntel) Hotspots(_ context.Context, _ int64, _ int) ([]code.Hotspot, error) {
	return m.hotspots, nil
}

func (m *memoryCodeIntel) Locate(_ context.Context, request code.LocateRequest) (code.LocateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastLocate = request
	if m.locateError != nil {
		return code.LocateResult{}, m.locateError
	}
	return code.LocateResult{
		Repository: m.repositories[1], Locations: m.locations, Findings: m.findings,
	}, nil
}

func (m *memoryCodeIntel) Blame(_ context.Context, _ int64, _ string, _, _ int) ([]code.BlameLine, error) {
	return m.blame, nil
}

func (m *memoryCodeIntel) Commits(_ context.Context, _ int64, _ string, _ int) ([]code.Commit, error) {
	return m.commits, nil
}

func (m *memoryCodeIntel) Diff(_ context.Context, _ int64, _, _, _ string) ([]code.Hunk, error) {
	return m.hunks, nil
}

func (m *memoryCodeIntel) failLocate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.locateError = fmt.Errorf("%w: checkout", code.ErrNotConfigured)
}

func (m *memoryCodeIntel) Analyze(_ context.Context, request code.AnalyzeRequest) (code.Analysis, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastAnalyze = request
	if m.analyzeError != nil {
		return code.Analysis{}, m.analyzeError
	}
	return code.Analysis{
		Repository: m.repositories[1], Service: request.Service,
		From: request.From, To: request.To,
		Hotspots:  m.hotspots,
		Diagnoses: code.Combine(m.hotspots, m.findings, nil),
	}, nil
}

func (m *memoryCodeIntel) ProveLocation(_ context.Context, request code.ProveRequest) (code.Proof, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastProve = request
	if m.analyzeError != nil {
		return code.Proof{}, m.analyzeError
	}
	return code.Prove(code.ProofInput{
		File: request.File, Line: request.Line, Function: "Charge",
		Executions: 81292, Failures: 18392, Timeouts: 18392,
		LocalTimeoutMS: request.LocalTimeoutMS, DependencyP99MS: 4100, FailedTraceShare: 0.92,
	}), nil
}

func (m *memoryCodeIntel) ProvenHotspots(ctx context.Context, request code.AnalyzeRequest, hotspots []code.Hotspot, top int) []code.Proof {
	proofs := []code.Proof{}
	for i, hotspot := range hotspots {
		if i >= top {
			break
		}
		proof, err := m.ProveLocation(ctx, code.ProveRequest{
			Service: request.Service, File: hotspot.File, Line: hotspot.Line,
			From: request.From, To: request.To,
		})
		if err != nil {
			continue
		}
		proofs = append(proofs, proof)
	}
	return proofs
}

func (m *memoryCodeIntel) SubmitIndex(_ context.Context, id int64, full bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.repositories[id]; !ok {
		return postgres.ErrRepositoryNotFound
	}
	if m.noQueue {
		return code.ErrNoQueue
	}
	m.queued = append(m.queued, code.IndexJob{RepositoryID: id, Full: full})
	return nil
}
