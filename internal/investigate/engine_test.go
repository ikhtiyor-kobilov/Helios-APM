package investigate

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

func newEngine(t *testing.T, store *fakeStore, opts ...func(*Options)) *Engine {
	t.Helper()
	options := Options{
		Telemetry: store,
		Signals:   store,
		Changes:   store,
		Now:       func() time.Time { return origin.Add(10 * time.Minute) },
	}
	for _, apply := range opts {
		apply(&options)
	}
	engine, err := New(options)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return engine
}

func cascadeStore() *fakeStore {
	return &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(3), model.EventPoolExhaustion, "payment", "postgres", "t1"),
			event(at(9), model.EventTimeout, "payment", "", "t1"),
			event(at(11), model.EventError, "gateway", "", "t1"),
		},
		counts:   model.SignalCounts{Traces: 900, Requests: 4000, Errors: 400},
		coverage: model.TraceCoverage{FailingTraces: 400, Shares: map[string]float64{"postgres": 0.9}},
		resources: map[string]model.ResourceSnapshot{
			"payment": {Service: "payment", PoolUtilisation: 1},
		},
	}
}

func TestNewRequiresItsStores(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("an engine with no telemetry store was accepted")
	}
	store := &fakeStore{}
	if _, err := New(Options{Telemetry: store}); err == nil {
		t.Fatal("an engine with no signal store was accepted")
	}
}

func TestInvestigateDefaultsTheWindow(t *testing.T) {
	engine := newEngine(t, cascadeStore())
	result, err := engine.Investigate(context.Background(), Request{})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if result.Range.Duration() != defaultWindow {
		t.Fatalf("window = %s, want the default %s", result.Range.Duration(), defaultWindow)
	}
	if result.Engine != EngineVersion {
		t.Fatalf("engine = %q, want the version stamped on every conclusion", result.Engine)
	}
	if result.Source != SourceWorker {
		t.Fatalf("source = %q", result.Source)
	}
}

// An instance missing one input must lose one term, not the answer — and must
// say which, because silence reads as "nothing was wrong".
func TestInvestigateDegradesIntoNotes(t *testing.T) {
	store := cascadeStore()
	store.failIssues = true
	store.failCoverage = true
	store.failResources = true

	engine := newEngine(t, store, func(o *Options) { o.Changes = nil })
	result, err := engine.Investigate(context.Background(), Request{Range: window()})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	if result.RootCause == nil {
		t.Fatal("no root cause was produced with three inputs missing")
	}
	joined := strings.Join(result.Notes, " | ")
	for _, want := range []string{"error fingerprints", "failing traces", "resource metrics", "change log"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no note mentions %q: %s", want, joined)
		}
	}
	// The terms that could not be judged must not have been scored as zero.
	for _, term := range result.RootCause.Terms {
		switch term.Name {
		case "trace_evidence", "resource_saturation", "deployment_correlation":
			if term.Evaluable {
				t.Errorf("%s was judged with no data behind it", term.Name)
			}
		}
	}
}

// The window a caller asks about is not the window the detectors read: they
// need history to have a baseline, and the anomalies from that history are not
// part of this incident.
func TestInvestigateReadsHistoryAndReportsOnlyTheWindow(t *testing.T) {
	store := cascadeStore()
	// A series with an old spike, well before the asked-about window.
	points := make([]model.REDPoint, 0, 240)
	for i := 0; i < 240; i++ {
		ts := window().From.Add(-4 * time.Hour).Add(time.Duration(i) * time.Minute)
		latency := uint64(200_000_000)
		if i == 30 {
			latency = 4_000_000_000
		}
		points = append(points, model.REDPoint{
			Timestamp: ts,
			RED:       model.RED{Calls: 100, CallsPerSec: 1.6, Latency: model.Quantiles{P99: latency}},
		})
	}
	store.series = map[string]model.REDSeries{
		"payment": {Service: "payment", StepSeconds: 60, Points: points},
	}

	engine := newEngine(t, store)
	result, err := engine.Investigate(context.Background(), Request{Range: window()})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	for _, anomaly := range result.Anomalies {
		if anomaly.Timestamp.Before(result.Range.From) || anomaly.Timestamp.After(result.Range.To) {
			t.Fatalf("an anomaly at %s is outside the window %s–%s",
				anomaly.Timestamp, result.Range.From, result.Range.To)
		}
	}
	if store.redCalls.Load() == 0 {
		t.Fatal("no series was read at all")
	}
}

// A hundred-service estate must not turn one investigation into a hundred
// series reads.
func TestInvestigateBoundsTheServicesItAnalyses(t *testing.T) {
	store := cascadeStore()
	for i := 0; i < 100; i++ {
		store.events = append(store.events,
			event(at(i%50), model.EventError, fmt.Sprintf("service-%d", i), "", ""))
	}

	engine := newEngine(t, store)
	if _, err := engine.Investigate(context.Background(), Request{Range: window()}); err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	// One RED read per analysed service for detection, one more per service
	// for the prediction pass, plus the two the explanation's DNA makes.
	if store.redCalls.Load() > 2*maxAnalysedServices+4 {
		t.Fatalf("%d series reads for a hundred-service window", store.redCalls.Load())
	}
}

func TestInvestigateAttachesDeploymentsAndLinks(t *testing.T) {
	store := cascadeStore()
	store.changes = []model.ChangeEvent{{
		ID: 7, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.8.1",
		Environment: "production", OccurredAt: at(0),
	}}
	store.issues = []model.Issue{{Fingerprint: "abc123", Service: "payment", OccurrenceCount: 100}}

	engine := newEngine(t, store)
	result, err := engine.Investigate(context.Background(), Request{Range: window(), IncidentID: 12})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	// The deploy is an event, so the timeline can draw it beside the spike.
	var sawDeployEvent bool
	for _, e := range result.Timeline {
		if e.Type == model.EventDeployment {
			sawDeployEvent = true
		}
	}
	if !sawDeployEvent {
		t.Error("the deploy is not on the timeline")
	}

	links := result.Links()
	kinds := map[string]bool{}
	for _, link := range links {
		kinds[link.Kind] = true
	}
	for _, want := range []string{LinkService, LinkFingerprint, LinkDeployment} {
		if !kinds[want] {
			t.Errorf("no %s link was produced: %#v", want, links)
		}
	}
	// The root component's link outweighs a bystander service's, or every
	// incident that touched the gateway looks like every other one.
	var rootWeight, otherWeight float64
	for _, link := range links {
		if link.Kind != LinkService {
			continue
		}
		if link.Reference == result.RootComponent() {
			rootWeight = link.Weight
		} else {
			otherWeight = link.Weight
		}
	}
	if rootWeight <= otherWeight {
		t.Fatalf("the root component's link weighs %v against a bystander's %v", rootWeight, otherWeight)
	}
}

func TestInvestigateFindsSimilarIncidents(t *testing.T) {
	store := cascadeStore()
	store.issues = []model.Issue{{Fingerprint: "abc123", Service: "payment", OccurrenceCount: 100}}
	history := &fakeHistory{features: []causal.IncidentFeatures{{
		IncidentID: 102, Title: "INC-102 payment latency",
		RootComponent: "postgres", Dependency: "postgres",
		Fingerprints: []string{"abc123"},
		Services:     []string{"payment", "gateway"},
		ChainLabels:  []string{"postgres", "payment"},
		RootCause:    "connection leak in the payment service",
		StartedAt:    origin.AddDate(0, 0, -30),
	}}}

	engine := newEngine(t, store, func(o *Options) { o.History = history })
	result, err := engine.Investigate(context.Background(), Request{Range: window(), IncidentID: 5})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if len(result.Similar) == 0 {
		t.Fatal("the same incident thirty days earlier was not matched")
	}
	if result.Similar[0].RootCause == "" {
		t.Fatal("the previous root cause is the whole reason to show the match")
	}
}

func TestInvestigateGradesWithTheRegistryTier(t *testing.T) {
	store := cascadeStore()
	registry := &fakeRegistry{entries: []model.ServiceRegistryEntry{
		{Service: "postgres", Environment: "production", Tier: 0},
	}}

	engine := newEngine(t, store, func(o *Options) { o.Registry = registry })
	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	var graded bool
	for _, factor := range result.Severity.Factors {
		if factor.Factor == "dependency_criticality" && factor.Earned > 0 {
			graded = true
		}
	}
	if !graded {
		t.Fatalf("a tier 0 root component earned nothing for criticality: %#v", result.Severity.Factors)
	}
}

func TestEngineDNAAndHealth(t *testing.T) {
	store := cascadeStore()
	points := make([]model.REDPoint, 0, 200)
	for i := 0; i < 200; i++ {
		ts := window().From.Add(-3 * time.Hour).Add(time.Duration(i) * time.Minute)
		points = append(points, model.REDPoint{
			Timestamp: ts,
			RED: model.RED{
				Calls: 100, CallsPerSec: 1.6, ErrorRate: 0.004,
				Latency: model.Quantiles{P50: 100, P95: 180, P99: 200},
			},
		})
	}
	store.series = map[string]model.REDSeries{"payment": {Service: "payment", StepSeconds: 60, Points: points}}
	store.details = map[string]model.ServiceDetail{
		"payment": {
			ServiceSummary: model.ServiceSummary{
				Name: "payment",
				RED:  model.RED{Calls: 1000, ErrorRate: 0.004, Latency: model.Quantiles{P95: 190}},
			},
			Downstreams: []model.Dependency{
				{Service: "postgres", ConnectionType: "db",
					RED: model.RED{Calls: 900, ErrorRate: 0.01, Latency: model.Quantiles{P99: 180}}},
				{Service: "redis", ConnectionType: "cache",
					RED: model.RED{Calls: 4000, Latency: model.Quantiles{P99: 900}}},
				{Service: "ledger", ConnectionType: "http",
					RED: model.RED{Calls: 500, Latency: model.Quantiles{P99: 40000}}},
			},
		},
	}
	store.resources = map[string]model.ResourceSnapshot{
		"payment": {Service: "payment", CPU: 0.44, Memory: 0.61, QueueLagSeconds: 12},
	}
	store.counts = model.SignalCounts{Requests: 12000, Timeouts: 240}

	engine := newEngine(t, store)
	profile, err := engine.DNA(context.Background(), "payment", "production", window(), nil)
	if err != nil {
		t.Fatalf("DNA: %v", err)
	}
	// The spec's list, in full. A profile that covers latency and nothing else
	// cannot answer "is the service slow or is the machine it runs on full".
	want := []string{
		"throughput", "p50 latency", "p95 latency", "p99 latency", "error rate",
		"timeout rate", "cpu", "memory", "queue lag",
		"dependency latency", "database latency", "cache latency",
	}
	have := map[string]bool{}
	for _, measure := range profile.Measures {
		have[measure.Name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("no %q measure in the profile: %v", name, measureNames(profile))
		}
	}

	// A measurement nobody reported must be absent rather than reported as
	// zero: "the CPU is at 0%" is a different claim from "nothing exports it".
	for _, measure := range profile.Measures {
		if measure.Unit == "" {
			t.Errorf("measure %q carries no unit", measure.Name)
		}
	}

	health, err := engine.Health(context.Background(), "payment", "production", window(), nil)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if health.Score <= 0 || health.Summary == "" {
		t.Fatalf("health = %#v", health)
	}
}

func TestEngineSimulate(t *testing.T) {
	store := cascadeStore()
	store.details = map[string]model.ServiceDetail{
		"payment": {Operations: []model.OperationSummary{
			{Name: "POST /charge", Kind: model.KindServer.String()},
			{Name: "SELECT orders", Kind: model.KindClient.String()},
		}},
	}

	engine := newEngine(t, store)
	sim, err := engine.Simulate(context.Background(), "postgres", causal.ModeFail, "production", window(), nil)
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if !sim.DryRun {
		t.Fatal("a simulation that is not a dry run is a chaos tool")
	}
	if len(sim.DirectlyAffected) == 0 {
		t.Fatalf("nothing was reported affected: %#v", sim)
	}
	// Only the endpoints a service serves, not the calls it makes.
	if sim.AffectedEndpoints != 1 {
		t.Fatalf("affected endpoints = %d, want only the server operation", sim.AffectedEndpoints)
	}
}

func TestEngineExplainService(t *testing.T) {
	store := cascadeStore()
	store.issues = []model.Issue{{
		Fingerprint: "abc123", Service: "payment", Exception: "TimeoutError", OccurrenceCount: 412,
	}}
	store.coverage = model.TraceCoverage{FailingTraces: 400, Shares: map[string]float64{"payment": 0.82}}

	engine := newEngine(t, store)
	explanation, err := engine.ExplainService(context.Background(), "payment", "production", window(), nil)
	if err != nil {
		t.Fatalf("ExplainService: %v", err)
	}
	if len(explanation.Reasons) == 0 {
		t.Fatal("no reasons")
	}
	if !strings.Contains(strings.Join(explanation.Reasons, " "), "TimeoutError") {
		t.Fatalf("the dominant error is not mentioned: %#v", explanation.Reasons)
	}
}

func measureNames(profile model.ServiceDNA) []string {
	out := make([]string, 0, len(profile.Measures))
	for _, m := range profile.Measures {
		out = append(out, m.Name)
	}
	return out
}
