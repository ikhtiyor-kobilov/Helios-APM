package investigate

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// The ten failure scenarios, each with an answer decided before the engine
// ran.
//
// These are the tests that fail when a weight is changed carelessly. Every one
// of them is a shape somebody has actually debugged at three in the morning,
// and the assertion is the thing they wanted the tool to tell them: what broke
// first, which component to look at, how it spread, and what to check.
//
// They run through the whole Engine — projection, detection, first bad event,
// graph, blast radius, scoring, playbook — against a fake store, so a bug in
// the plumbing fails here rather than in production.

type scenario struct {
	name  string
	store *fakeStore
	// The answer, decided in advance.
	wantFirstBad  string
	wantRootCause string
	wantChain     []string
	wantPlaybook  string
	wantServices  int
	// notRootCause names the component that looks guiltiest and is not. Every
	// cascade has one, and it is usually the gateway.
	notRootCause string
}

// checkoutTopology is gateway → order → payment → postgres, with a cache and a
// broker hanging off the order service.
func checkoutTopology() model.Topology {
	return model.Topology{
		Nodes: []model.TopologyNode{
			node("gateway", model.NodeService),
			node("order", model.NodeService),
			node("payment", model.NodeService),
			node("postgres", model.NodeInfrastructure),
			node("redis", model.NodeInfrastructure),
			node("kafka", model.NodeInfrastructure),
		},
		Edges: []model.TopologyEdge{
			edge("gateway", "order", "http"),
			edge("order", "payment", "http"),
			edge("payment", "postgres", "db"),
			edge("order", "redis", "cache"),
			edge("order", "kafka", "messaging"),
		},
	}
}

func scenarios() []scenario {
	return []scenario{
		{
			// 1. The spec's opening example. The gateway is loudest and the
			// payment dependency is the answer.
			name: "payment dependency timeout",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(3), model.EventDependencyFailure, "order", "payment", "t1"),
					event(at(7), model.EventTimeout, "order", "", "t1"),
					event(at(8), model.EventError, "gateway", "", "t1"),
				},
				counts:    model.SignalCounts{Traces: 8100, Requests: 12000, Errors: 900, Timeouts: 700},
				coverage:  model.TraceCoverage{FailingTraces: 900, Shares: map[string]float64{"payment": 0.92, "order": 0.7, "gateway": 0.7}},
				resources: map[string]model.ResourceSnapshot{},
			},
			wantFirstBad:  "payment",
			wantRootCause: "payment",
			wantChain:     []string{"payment", "order"},
			wantPlaybook:  playbook.DependencyTimeout,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 2. The pool, not the database: the queries are fine and the
			// queue for a connection is not.
			name: "postgres connection pool exhaustion",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(3), model.EventPoolExhaustion, "payment", "postgres", "t1"),
					event(at(9), model.EventTimeout, "payment", "", "t1"),
					event(at(11), model.EventError, "order", "", "t1"),
					event(at(12), model.EventError, "gateway", "", "t1"),
				},
				counts:   model.SignalCounts{Traces: 81932, Requests: 120443, Errors: 9823, Timeouts: 4100},
				coverage: model.TraceCoverage{FailingTraces: 9823, Shares: map[string]float64{"postgres": 0.91, "payment": 0.88}},
				resources: map[string]model.ResourceSnapshot{
					"payment": {Service: "payment", PoolUtilisation: 1.0, WaitingConnections: 27},
				},
			},
			wantFirstBad:  "postgres",
			wantRootCause: "postgres",
			wantChain:     []string{"postgres", "payment"},
			wantPlaybook:  playbook.DBPoolExhaustion,
			wantServices:  3,
			notRootCause:  "gateway",
		},
		{
			// 3. A cache is not a database: its outage degrades rather than
			// stops, and its playbook is a different one.
			name: "redis latency",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(2), model.EventCacheFailure, "order", "redis", "t1"),
					event(at(6), model.EventError, "order", "", "t1"),
					event(at(8), model.EventError, "gateway", "", "t1"),
				},
				counts:   model.SignalCounts{Traces: 4000, Requests: 9000, Errors: 400},
				coverage: model.TraceCoverage{FailingTraces: 400, Shares: map[string]float64{"redis": 0.86, "order": 0.9}},
			},
			wantFirstBad:  "redis",
			wantRootCause: "redis",
			wantChain:     []string{"redis", "order"},
			wantPlaybook:  playbook.CacheLatency,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 4. Lag is not latency: nothing is failing on the request path
			// and the consumer is falling behind anyway.
			name: "kafka consumer lag",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(1), model.EventQueueLag, "order", "kafka", ""),
					event(at(30), model.EventQueueLag, "order", "kafka", ""),
				},
				counts: model.SignalCounts{Traces: 500, Requests: 5000, Errors: 10},
				resources: map[string]model.ResourceSnapshot{
					"order": {Service: "order", QueueLagSeconds: 320},
				},
				coverage: model.TraceCoverage{FailingTraces: 10, Shares: map[string]float64{"kafka": 1}},
			},
			wantFirstBad:  "kafka",
			wantRootCause: "kafka",
			wantPlaybook:  playbook.QueueLag,
			wantServices:  1,
		},
		{
			// 5. The cascade. Three services returning 500 and one of them
			// started it.
			name: "http 500 cascade",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(4), model.EventError, "payment", "", "t1"),
					event(at(6), model.EventError, "order", "", "t1"),
					event(at(7), model.EventError, "gateway", "", "t1"),
				},
				counts:   model.SignalCounts{Traces: 20000, Requests: 40000, Errors: 6000},
				coverage: model.TraceCoverage{FailingTraces: 6000, Shares: map[string]float64{"payment": 0.95, "order": 0.9, "gateway": 0.9}},
				issues: []model.Issue{{
					Fingerprint: "abc123", Service: "payment", Exception: "NullPointerException",
					OccurrenceCount: 5800, Endpoint: "/charge",
				}},
			},
			wantFirstBad:  "payment",
			wantRootCause: "payment",
			wantChain:     []string{"payment", "order"},
			wantPlaybook:  playbook.HTTP5xxSpike,
			wantServices:  3,
			notRootCause:  "gateway",
		},
		{
			// 6. The regression. The deploy is what makes it a regression
			// rather than an outage, and it has to be attached.
			name: "deployment regression",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(60), model.EventError, "order", "", "t1"),
					event(at(64), model.EventError, "gateway", "", "t1"),
				},
				changes: []model.ChangeEvent{{
					ID: 41, Kind: model.ChangeDeploy, Service: "order", Version: "v2.8.1",
					PreviousVersion: "v2.8.0", CommitSHA: "abc123def4567890",
					Environment: "production", OccurredAt: at(0),
				}},
				counts:   model.SignalCounts{Traces: 9000, Requests: 20000, Errors: 1800},
				coverage: model.TraceCoverage{FailingTraces: 1800, Shares: map[string]float64{"order": 0.98, "gateway": 0.95}},
			},
			wantFirstBad:  "order",
			wantRootCause: "order",
			wantPlaybook:  playbook.DeployRegression,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 7. Refused, not slow. The latency never rises, which is the
			// signal that separates this from every timeout scenario.
			name: "connection refused",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(2), model.EventDependencyFailure, "order", "payment", "t1"),
					event(at(3), model.EventDependencyFailure, "order", "payment", "t2"),
					event(at(5), model.EventError, "gateway", "", "t1"),
				},
				counts:   model.SignalCounts{Traces: 3000, Requests: 7000, Errors: 2900},
				coverage: model.TraceCoverage{FailingTraces: 2900, Shares: map[string]float64{"payment": 1, "order": 1}},
			},
			wantFirstBad:  "payment",
			wantRootCause: "payment",
			wantPlaybook:  playbook.ConnectionRefused,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 8. The query, not the pool. The discriminator is the pool being
			// nowhere near saturated.
			name: "slow database query",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
					event(at(20), model.EventDBSlowQuery, "payment", "postgres", "t2"),
					event(at(40), model.EventTimeout, "payment", "", "t3"),
				},
				counts:   model.SignalCounts{Traces: 6000, Requests: 15000, Errors: 300},
				coverage: model.TraceCoverage{FailingTraces: 300, Shares: map[string]float64{"postgres": 0.97}},
				resources: map[string]model.ResourceSnapshot{
					"payment": {Service: "payment", PoolUtilisation: 0.55},
				},
			},
			wantFirstBad:  "postgres",
			wantRootCause: "postgres",
			wantPlaybook:  playbook.SlowQuery,
			wantServices:  1,
		},
		{
			// 9. The storm. The system is generating more load than its
			// callers asked for, and the dependency it is aimed at is the
			// thing that made it start.
			name: "retry storm",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(2), model.EventTimeout, "order", "payment", "t1"),
					event(at(3), model.EventTimeout, "order", "payment", "t2"),
					event(at(4), model.EventTimeout, "order", "payment", "t3"),
					event(at(6), model.EventError, "gateway", "", "t1"),
				},
				// Three attempts per logical call is what makes this a storm
				// rather than a busy service: the callers asked for 60,000
				// requests and the system generated 180,000 outbound calls.
				counts: model.SignalCounts{
					Traces: 15000, Requests: 60000, Errors: 30000, Timeouts: 28000,
					ClientCalls: 180000, DistinctClientCalls: 60000,
				},
				coverage: model.TraceCoverage{FailingTraces: 30000, Shares: map[string]float64{"payment": 0.99}},
			},
			wantFirstBad:  "payment",
			wantRootCause: "payment",
			wantPlaybook:  playbook.RetryStorm,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 12. A restart. The callers see refused connections, so every
			// error in the window belongs to somebody other than the thing
			// that went away, and the answer is still the thing that went
			// away.
			name: "service restart",
			store: &fakeStore{
				topology: checkoutTopology(),
				events: []model.SignalEvent{
					event(at(2), model.EventDependencyFailure, "order", "payment", "t1"),
					event(at(3), model.EventDependencyFailure, "gateway", "payment", "t2"),
					event(at(4), model.EventError, "order", "", "t1"),
					event(at(5), model.EventError, "gateway", "", "t2"),
				},
				counts:   model.SignalCounts{Traces: 2200, Requests: 6000, Errors: 2100},
				coverage: model.TraceCoverage{FailingTraces: 2100, Shares: map[string]float64{"payment": 1, "order": 0.6}},
			},
			wantFirstBad:  "payment",
			wantRootCause: "payment",
			wantPlaybook:  playbook.ConnectionRefused,
			wantServices:  2,
			notRootCause:  "gateway",
		},
		{
			// 14. A third party. It emits no span of its own and exists on the
			// map only because something called it, and it is still the
			// answer rather than the service that called it.
			name: "external api degradation",
			store: &fakeStore{
				topology: model.Topology{
					Nodes: []model.TopologyNode{
						node("gateway", model.NodeService),
						node("payment", model.NodeService),
						node("stripe.com", model.NodeInfrastructure),
					},
					Edges: []model.TopologyEdge{
						edge("gateway", "payment", "http"),
						edge("payment", "stripe.com", "http"),
					},
				},
				events: []model.SignalEvent{
					event(at(2), model.EventDependencyFailure, "payment", "stripe.com", "t1"),
					event(at(4), model.EventTimeout, "payment", "stripe.com", "t2"),
					event(at(9), model.EventError, "payment", "", "t1"),
					event(at(11), model.EventError, "gateway", "", "t1"),
				},
				counts:   model.SignalCounts{Traces: 7000, Requests: 18000, Errors: 1600, Timeouts: 1400},
				coverage: model.TraceCoverage{FailingTraces: 1600, Shares: map[string]float64{"stripe.com": 0.94, "payment": 0.9}},
			},
			wantFirstBad:  "stripe.com",
			wantRootCause: "stripe.com",
			wantChain:     []string{"stripe.com", "payment"},
			wantPlaybook:  playbook.DependencyTimeout,
			wantServices:  2,
			notRootCause:  "gateway",
		},
	}
}

// 11. A cache failure propagates. The distinction being tested is that it
// spreads: a cache that stops serving moves its whole load onto the origin,
// and the incident is the propagation rather than the cache alone.
func TestScenarioRedisFailurePropagation(t *testing.T) {
	store := &fakeStore{
		topology: checkoutTopology(),
		// Spread wider than the tie window on purpose. Inside it the search
		// falls back to dependency depth, and the database is deeper than the
		// cache — which is the right answer when two things break at the same
		// instant and the wrong one here, where the cache broke first.
		events: []model.SignalEvent{
			event(at(0), model.EventCacheFailure, "order", "redis", "t1"),
			event(at(70), model.EventDBSlowQuery, "payment", "postgres", "t1"),
			event(at(90), model.EventTimeout, "order", "", "t1"),
			event(at(100), model.EventError, "gateway", "", "t1"),
		},
		counts: model.SignalCounts{Traces: 12000, Requests: 30000, Errors: 3400},
		coverage: model.TraceCoverage{FailingTraces: 3400, Shares: map[string]float64{
			"redis": 0.93, "order": 0.9, "postgres": 0.4,
		}},
		resources: map[string]model.ResourceSnapshot{
			"order": {Service: "order", CacheHitRatio: 0.11},
		},
	}

	result := runScenario(t, scenario{store: store})

	if result.RootCause == nil || result.RootCause.Component != "redis" {
		t.Fatalf("root cause is not the cache: %s", describeCandidates(result))
	}
	// The database is slower because the cache stopped absorbing the reads. It
	// is a symptom, and ranking it first sends somebody to tune a query that
	// was never the problem.
	for _, candidate := range result.Candidates {
		if candidate.Component == "postgres" && candidate.Score >= result.RootCause.Score {
			t.Errorf("postgres scored %.1f, at or above the cache's %.1f",
				candidate.Score, result.RootCause.Score)
		}
	}
	if !hasPlaybook(result, playbook.CacheLatency) {
		t.Errorf("no cache playbook was offered: %v", playbookIDs(result))
	}
	// Propagation is the claim, so the chain has to show it.
	if len(result.Graph.ChainLabels) < 2 || result.Graph.ChainLabels[0] != "redis" {
		t.Errorf("the chain does not start at the cache: %v", result.Graph.ChainLabels)
	}
	if result.Blast.ServiceCount < 2 {
		t.Errorf("a propagating failure reached %d service(s): %v",
			result.Blast.ServiceCount, result.Blast.Services)
	}
}

// 13. Everything got slower and nothing failed. A network that added latency
// to every hop must not be diagnosed as a saturated pool or a slow query,
// because neither is measurable and both would send somebody to the wrong
// machine.
func TestScenarioNetworkLatencyIncrease(t *testing.T) {
	store := &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(4), model.EventSpan, "order", "payment", "t1"),
			event(at(6), model.EventSpan, "payment", "postgres", "t1"),
			event(at(8), model.EventSpan, "gateway", "order", "t1"),
		},
		counts: model.SignalCounts{Traces: 9000, Requests: 22000, Errors: 12},
		resources: map[string]model.ResourceSnapshot{
			// Nothing is saturated. That is the discriminator.
			"order":   {Service: "order", CPU: 0.31, PoolUtilisation: 0.4},
			"payment": {Service: "payment", CPU: 0.28, PoolUtilisation: 0.35},
		},
		coverage: model.TraceCoverage{FailingTraces: 12, Shares: map[string]float64{}},
	}

	result := runScenario(t, scenario{store: store})

	for _, unwanted := range []string{playbook.DBPoolExhaustion, playbook.SlowQuery} {
		if hasPlaybook(result, unwanted) {
			t.Errorf("%s was offered with nothing saturated and no slow query: %v",
				unwanted, playbookIDs(result))
		}
	}
	// Latency with no errors is still an incident, and it is still explicable.
	if len(result.Explanation.Reasons) == 0 {
		t.Error("a latency-only incident produced no explanation")
	}
}

// 15. The regression whose evidence is in the source. The deploy is not just
// correlated in time: it has to be attached, with the revision that produced
// the running code, or the next step — read the diff — has nowhere to start.
func TestScenarioCodeRegressionAfterDeployment(t *testing.T) {
	store := &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(90), model.EventTimeout, "payment", "postgres", "t1"),
			event(at(95), model.EventError, "payment", "", "t1"),
			event(at(97), model.EventError, "order", "", "t1"),
		},
		changes: []model.ChangeEvent{{
			ID: 77, Kind: model.ChangeDeploy, Service: "payment", Version: "v4.2.0",
			PreviousVersion: "v4.1.9", CommitSHA: "9f8e7d6c5b4a3210",
			Environment: "production", OccurredAt: at(30),
		}},
		counts:   model.SignalCounts{Traces: 11000, Requests: 26000, Errors: 2400, Timeouts: 2100},
		coverage: model.TraceCoverage{FailingTraces: 2400, Shares: map[string]float64{"payment": 0.96, "postgres": 0.5}},
	}

	result := runScenario(t, scenario{store: store})

	if len(result.Deployments) == 0 {
		t.Fatal("the deploy was not attached to the investigation")
	}
	if !hasPlaybook(result, playbook.DeployRegression) {
		t.Fatalf("no regression playbook was offered: %v", playbookIDs(result))
	}

	// The revision has to reach the commands, or "compare it with the previous
	// version" is an instruction with no arguments.
	var commands string
	for _, book := range result.Playbooks {
		if book.ID != playbook.DeployRegression {
			continue
		}
		for _, c := range book.Commands {
			commands += c.Command + "\n"
		}
	}
	for _, want := range []string{"9f8e7d6c5b4a3210", "v4.1.9"} {
		if !strings.Contains(commands, want) {
			t.Errorf("the generated commands do not mention %q:\n%s", want, commands)
		}
	}

	// And the deploy has to have counted for something in the scoring, or the
	// correlation is decoration.
	var counted bool
	for _, candidate := range result.Candidates {
		for _, term := range candidate.Terms {
			if term.Name == "deployment_correlation" && term.Earned > 0 {
				counted = true
			}
		}
	}
	if !counted {
		t.Error("the deploy correlation earned nothing in any candidate's score")
	}
}

func runScenario(t *testing.T, s scenario) Investigation {
	t.Helper()

	engine, err := New(Options{
		Telemetry:  s.store,
		Signals:    s.store,
		Changes:    s.store,
		Statements: s.store,
		Now:        func() time.Time { return origin.Add(10 * time.Minute) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	result, err := engine.Investigate(context.Background(), Request{
		IncidentID: 1, Range: window(), Environment: "production", Source: SourceManual,
	})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	return result
}

func TestScenarios(t *testing.T) {
	for _, s := range scenarios() {
		t.Run(s.name, func(t *testing.T) {
			result := runScenario(t, s)

			if result.FirstBad == nil {
				t.Fatalf("no first bad event was found")
			}
			if got := result.FirstBad.Event.Component(); got != s.wantFirstBad {
				t.Errorf("first bad event on %q, want %q", got, s.wantFirstBad)
			}

			if result.RootCause == nil {
				t.Fatal("no root cause candidate")
			}
			if got := result.RootCause.Component; got != s.wantRootCause {
				t.Errorf("root cause %q (score %.1f), want %q\ncandidates: %s",
					got, result.RootCause.Score, s.wantRootCause, describeCandidates(result))
			}
			if s.notRootCause != "" {
				for _, candidate := range result.Candidates {
					if candidate.Component == s.notRootCause && candidate.Score >= result.RootCause.Score {
						t.Errorf("%s scored %.1f, at or above the root cause's %.1f",
							s.notRootCause, candidate.Score, result.RootCause.Score)
					}
				}
			}

			for _, want := range s.wantChain {
				if !containsString(result.Graph.ChainLabels, want) {
					t.Errorf("causal chain %v does not contain %q", result.Graph.ChainLabels, want)
				}
			}
			if len(s.wantChain) >= 2 && len(result.Graph.ChainLabels) > 0 {
				if result.Graph.ChainLabels[0] != s.wantChain[0] {
					t.Errorf("chain starts at %q, want %q", result.Graph.ChainLabels[0], s.wantChain[0])
				}
			}

			if s.wantServices > 0 && result.Blast.ServiceCount != s.wantServices {
				t.Errorf("blast radius covers %d services, want %d: %v",
					result.Blast.ServiceCount, s.wantServices, result.Blast.Services)
			}
			if result.Blast.ErrorCount == 0 && s.store.counts.Errors > 0 {
				t.Error("the counted errors did not reach the blast radius")
			}

			if s.wantPlaybook != "" {
				if !hasPlaybook(result, s.wantPlaybook) {
					t.Errorf("playbook %s did not match; got %v", s.wantPlaybook, playbookIDs(result))
				}
			}

			// Whatever else it concluded, the answer has to be explainable.
			if len(result.Explanation.Reasons) == 0 {
				t.Error("no explanation was produced")
			}
			if result.Severity.Level == "" || len(result.Severity.Factors) == 0 {
				t.Error("the incident was not graded")
			}
			for _, term := range result.RootCause.Terms {
				if term.Evaluable && term.Earned > 0 && term.Why == "" {
					t.Errorf("term %q earned points with no explanation", term.Name)
				}
			}
		})
	}
}

// 10. Two unrelated problems at the same moment are two answers, not one
// confident wrong one. This is the scenario the competing-evidence penalty
// exists for.
func TestScenarioMultipleSimultaneousIncidents(t *testing.T) {
	store := &fakeStore{
		topology: model.Topology{
			Nodes: []model.TopologyNode{
				node("checkout", model.NodeService), node("postgres", model.NodeInfrastructure),
				node("search", model.NodeService), node("elastic", model.NodeInfrastructure),
			},
			Edges: []model.TopologyEdge{
				edge("checkout", "postgres", "db"),
				edge("search", "elastic", "http"),
			},
		},
		events: []model.SignalEvent{
			event(at(3), model.EventPoolExhaustion, "checkout", "postgres", "t1"),
			event(at(4), model.EventDependencyFailure, "search", "elastic", "t2"),
			event(at(9), model.EventError, "checkout", "", "t1"),
			event(at(10), model.EventError, "search", "", "t2"),
		},
		counts:   model.SignalCounts{Traces: 5000, Requests: 20000, Errors: 2000},
		coverage: model.TraceCoverage{FailingTraces: 2000, Shares: map[string]float64{"postgres": 0.5, "elastic": 0.5}},
	}

	result := runScenario(t, scenario{store: store})

	// Both roots have to appear: an operator handed one of two concurrent
	// outages will fix half the problem and wonder why it is still broken.
	if !hasCandidate(result, "postgres") || !hasCandidate(result, "elastic") {
		t.Fatalf("both simultaneous roots should be candidates: %s", describeCandidates(result))
	}

	// And the ambiguity has to be visible rather than resolved by rounding.
	var penalised bool
	for _, candidate := range result.Candidates {
		for _, term := range candidate.Terms {
			if term.Name == "competing_evidence" && term.Earned > 0 {
				penalised = true
			}
		}
	}
	if !penalised {
		t.Error("two unrelated simultaneous failures produced no competing-evidence penalty")
	}

	// The grouping rule says the same thing from the other side: these are two
	// incidents, not one.
	if clusters := clustersOf(result); clusters < 2 {
		t.Errorf("the events grouped into %d cluster(s), want two", clusters)
	}
}

func describeCandidates(result Investigation) string {
	var b strings.Builder
	for _, candidate := range result.Candidates {
		fmt.Fprintf(&b, "%s=%.1f ", candidate.Component, candidate.Score)
	}
	return b.String()
}

// clustersOf re-runs the grouping over what the investigation collected, which
// is how "should these have been one incident" is asserted without a store.
func clustersOf(result Investigation) int {
	return len(causal.GroupEvents(result.Timeline, causal.GroupOptions{}))
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func hasCandidate(result Investigation, component string) bool {
	for _, candidate := range result.Candidates {
		if candidate.Component == component {
			return true
		}
	}
	return false
}

func hasPlaybook(result Investigation, id string) bool {
	for _, book := range result.Playbooks {
		if book.ID == id {
			return true
		}
	}
	return false
}

func playbookIDs(result Investigation) []string {
	out := make([]string, 0, len(result.Playbooks))
	for _, book := range result.Playbooks {
		out = append(out, book.ID)
	}
	return out
}
