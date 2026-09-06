package api_test

import (
	"context"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/investigate"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// In-memory stand-ins for the phase 19 dependencies.
//
// The handlers under test are routing, scoping and status codes; the engine
// behind them has its own ten scenario tests, and running it here would test
// the arithmetic twice and the routing not at all.

type memoryInvestigator struct {
	mu sync.Mutex

	issues      []model.Issue
	anomalies   []model.Anomaly
	predictions []model.Prediction
	dna         model.ServiceDNA
	health      model.HealthScore
	explanation model.Explanation
	playbooks   []playbook.Playbook
	simulation  model.Simulation

	err error
	// lastScope records the visibility scope the handler passed down, so a
	// test can assert the scope reached the engine rather than being dropped
	// on the way.
	lastScope   []string
	lastService string
}

func newMemoryInvestigator() *memoryInvestigator {
	return &memoryInvestigator{
		issues: []model.Issue{{
			Fingerprint: "abc123", Service: "checkout", Exception: "TimeoutError",
			Message: "connection timeout orderId=<num>", OccurrenceCount: 412,
			FirstSeen: time.Now().UTC().Add(-time.Hour), LastSeen: time.Now().UTC(),
		}},
		anomalies: []model.Anomaly{{
			Subject: "checkout", Service: "checkout", Metric: "latency_p99",
			Kind: model.EventMetricAnomaly, Severity: model.SeverityHigh,
			Baseline: 180, Current: 920, Deviation: 4.1, Unit: causal.UnitSigma,
			Summary: "checkout latency_p99 is 920 (5.1× its baseline)",
		}},
		predictions: []model.Prediction{{
			Subject: "checkout", Metric: "error_rate", Current: 0.4, Ceiling: 1,
			RSquared: 0.94, SecondsToCeiling: 480, Severity: model.SeverityHigh,
			Summary: "checkout error_rate reaches 1 in about 8m",
		}},
		dna:         model.ServiceDNA{Service: "checkout", Changed: true, Summary: "checkout behaviour changed"},
		health:      model.HealthScore{Service: "checkout", Score: 78, Level: model.SeverityLow, Summary: "78 out of 100"},
		explanation: model.Explanation{Subject: "checkout", Reasons: []string{"error rate changed from 0.004 to 0.081."}},
		playbooks:   []playbook.Playbook{{ID: playbook.DependencyTimeout, Title: "Dependency timeout", Confidence: 1}},
		simulation: model.Simulation{
			Target: "redis", Mode: causal.ModeFail, DryRun: true,
			DirectlyAffected: []model.ImpactNode{{Service: "cart", Hops: 1}},
			Risk:             model.SeverityHigh, Summary: "if redis stops answering: 1 service directly affected",
		},
	}
}

func (m *memoryInvestigator) record(service string, allowed []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastService, m.lastScope = service, allowed
}

func (m *memoryInvestigator) scope() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastScope
}

func (m *memoryInvestigator) Issues(_ context.Context, f model.IssueFilter) ([]model.Issue, error) {
	m.record(f.Service, f.AllowedServices)
	if m.err != nil {
		return nil, m.err
	}
	if f.Fingerprint == "" {
		return m.issues, nil
	}
	for _, issue := range m.issues {
		if issue.Fingerprint == f.Fingerprint {
			return []model.Issue{issue}, nil
		}
	}
	return nil, nil
}

func (m *memoryInvestigator) Anomalies(_ context.Context, service, _ string, _ model.TimeRange, allowed []string) ([]model.Anomaly, error) {
	m.record(service, allowed)
	return m.anomalies, m.err
}

func (m *memoryInvestigator) Predictions(_ context.Context, _ string, _ model.TimeRange, allowed []string) ([]model.Prediction, error) {
	m.record("", allowed)
	return m.predictions, m.err
}

func (m *memoryInvestigator) DNA(_ context.Context, service, _ string, _ model.TimeRange, allowed []string) (model.ServiceDNA, error) {
	m.record(service, allowed)
	return m.dna, m.err
}

func (m *memoryInvestigator) Health(_ context.Context, service, _ string, _ model.TimeRange, allowed []string) (model.HealthScore, error) {
	m.record(service, allowed)
	return m.health, m.err
}

func (m *memoryInvestigator) ExplainService(_ context.Context, service, _ string, _ model.TimeRange, allowed []string) (model.Explanation, error) {
	m.record(service, allowed)
	return m.explanation, m.err
}

func (m *memoryInvestigator) Playbooks(_ context.Context, service, _ string, _ model.TimeRange, allowed []string) ([]playbook.Playbook, error) {
	m.record(service, allowed)
	return m.playbooks, m.err
}

func (m *memoryInvestigator) Simulate(_ context.Context, target, _, _ string, _ model.TimeRange, allowed []string) (model.Simulation, error) {
	m.record(target, allowed)
	return m.simulation, m.err
}

// memoryInvestigations is what the worker would have stored.
type memoryInvestigations struct {
	mu     sync.Mutex
	stored map[int64]investigate.Investigation
}

func newMemoryInvestigations() *memoryInvestigations {
	return &memoryInvestigations{stored: map[int64]investigate.Investigation{}}
}

func (m *memoryInvestigations) seed(incidentID int64, inv investigate.Investigation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv.IncidentID = incidentID
	m.stored[incidentID] = inv
}

func (m *memoryInvestigations) LatestInvestigation(_ context.Context, incidentID int64) (investigate.Investigation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if inv, ok := m.stored[incidentID]; ok {
		return inv, nil
	}
	return investigate.Investigation{}, model.ErrNotFound
}

// memoryQueue is the worker's request channel, with a switch for the full case.
type memoryQueue struct {
	mu       sync.Mutex
	requests []int64
	full     bool
}

func (q *memoryQueue) Request(incidentID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.full {
		return false
	}
	q.requests = append(q.requests, incidentID)
	return true
}

func (q *memoryQueue) queued() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]int64(nil), q.requests...)
}

// sampleInvestigation is what the worker computes for the incident the tests
// seed.
func sampleInvestigation() investigate.Investigation {
	root := model.RootCauseCandidate{
		Component: "postgres", Kind: model.NodeInfrastructure, Service: "checkout",
		Score: 92, ScoreLabel: "evidence score out of 100",
		Summary: "postgres scores 92: the first confirmed event of the incident is on this component",
		Terms: []model.ScoreTerm{
			{Name: "first_anomaly", Weight: 30, Earned: 30, Evaluable: true, Why: "the first confirmed event is on this component"},
		},
		Evidence: []model.Evidence{{
			Kind: model.EvidenceFirstAnomaly, Source: "postgres",
			Relation: model.RelationSupports, Summary: "91% of the failing traces touch it",
		}},
	}
	return investigate.Investigation{
		Range:      model.TimeRange{From: time.Now().UTC().Add(-time.Hour), To: time.Now().UTC()},
		Engine:     investigate.EngineVersion,
		Source:     investigate.SourceWorker,
		ComputedAt: time.Now().UTC(),
		RootCause:  &root,
		Candidates: []model.RootCauseCandidate{root},
		Weights:    causal.DefaultWeights(),
		Explanation: model.Explanation{
			Subject: "checkout", Reasons: []string{"error rate changed from 0.004 to 0.081."},
			Summary: "checkout: the leading candidate is postgres at 92 out of 100",
		},
		FirstBad: &causal.FirstBadResult{
			Event:  model.SignalEvent{ID: "e1", Type: model.EventPoolExhaustion, Service: "checkout", Dependency: "postgres"},
			Reason: "postgres at 10:42:03 is the earliest failure",
		},
		Graph: model.CausalGraph{
			Events:      []model.SignalEvent{{ID: "e1", Service: "checkout", Dependency: "postgres"}},
			Edges:       []model.CausalEdge{{Source: "e1", Target: "e2", Type: model.RelCaused, Confidence: 0.85}},
			Chain:       []string{"e1", "e2"},
			ChainLabels: []string{"postgres", "checkout"},
		},
		Blast:    model.BlastRadius{Services: []string{"checkout", "gateway"}, ServiceCount: 2, ErrorCount: 9823, Summary: "2 services across 34 endpoints"},
		Severity: model.IncidentSeverity{Level: model.SeverityCritical, Score: 82, Factors: []model.SeverityBreakdown{{Factor: "error_rate", Weight: 25, Earned: 25}}},
		Issues:   []model.Issue{{Fingerprint: "abc123", Service: "checkout", OccurrenceCount: 412}},
		Playbooks: []playbook.Playbook{{
			ID: playbook.DBPoolExhaustion, Title: "Database connection pool exhaustion", Confidence: 1,
			Diagnostics: []playbook.Step{{Order: 1, Action: "Inspect the active database connections"}},
			Commands: []playbook.Command{{
				Label: "Connections by state", Platform: playbook.PlatformPostgres,
				Command: "SELECT state, count(*) FROM pg_stat_activity GROUP BY state;", Safety: playbook.SafetySafe,
			}},
		}},
		Similar: []model.SimilarIncident{{IncidentID: 102, Title: "INC-102", Similarity: 93, RootCause: "connection leak"}},
	}
}
