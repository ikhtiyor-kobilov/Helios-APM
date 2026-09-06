package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func traced(ts time.Time, kind model.EventType, service, dependency, trace string) model.SignalEvent {
	return model.SignalEvent{
		Timestamp: ts, Type: kind, Service: service,
		Dependency: dependency, TraceID: trace, Severity: model.SeverityHigh,
	}.DeriveID()
}

func edgeBetween(graph model.CausalGraph, from, to string) (model.CausalEdge, bool) {
	for _, e := range graph.Edges {
		if e.SourceComponent == from && e.TargetComponent == to {
			return e, true
		}
	}
	return model.CausalEdge{}, false
}

// All four facts: order, a dependency path, a shared failing request, and a
// gap inside the propagation window. Nothing less earns the word.
func TestBuildGraphEarnsCausedOnlyWithEveryFact(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		traced(at(8), model.EventTimeout, "payment", "", "t1"),
	}
	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})

	edge, ok := edgeBetween(graph, "postgres", "payment")
	if !ok {
		t.Fatalf("no edge from postgres to payment: %#v", graph.Edges)
	}
	if edge.Type != model.RelCaused {
		t.Fatalf("relationship = %s, want caused", edge.Type)
	}
	if edge.EvidenceCount != 4 {
		t.Fatalf("evidence count = %d, want all four facts", edge.EvidenceCount)
	}
	if edge.Explanation == "" {
		t.Fatal("an edge with no explanation is one nobody can check")
	}
}

// The same pair with no shared request: the failure propagated, but which
// request carried it is unknown, and the label says so.
func TestBuildGraphDowngradesWithoutATrace(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", ""),
		traced(at(8), model.EventTimeout, "payment", "", ""),
	}
	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})

	edge, ok := edgeBetween(graph, "postgres", "payment")
	if !ok {
		t.Fatal("no edge from postgres to payment")
	}
	if edge.Type != model.RelPropagatedTo {
		t.Fatalf("relationship = %s, want propagated_to", edge.Type)
	}
}

// The distinction the whole design turns on: two things that moved together
// with no path between them are correlated, and correlation earns nothing.
func TestBuildGraphLabelsUnrelatedMovementCorrelated(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventError, "billing", "", ""),
		traced(at(8), model.EventError, "search", "", ""),
	}
	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})

	edge, ok := edgeBetween(graph, "billing", "search")
	if !ok {
		t.Fatalf("no edge between two unrelated failures: %#v", graph.Edges)
	}
	if edge.Type != model.RelCorrelated {
		t.Fatalf("relationship = %s, want correlated_with", edge.Type)
	}
	if edge.Type.Causal() {
		t.Fatal("a correlation must never assert causation")
	}
}

// Causation runs from the callee upward. An edge in the other direction is a
// mis-classification, not a discovery.
func TestBuildGraphDoesNotPointCausationDownstream(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventError, "gateway", "", "t1"),
		traced(at(8), model.EventTimeout, "payment", "", "t1"),
	}
	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})

	if edge, ok := edgeBetween(graph, "gateway", "payment"); ok && edge.Type.Causal() {
		t.Fatalf("the gateway was said to have caused its own dependency's failure: %s", edge.Type)
	}
}

// Two events far apart in time are two problems on one dependency, not one
// failure that took an hour to arrive.
func TestBuildGraphRespectsThePropagationWindow(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		{Timestamp: at(3).Add(time.Hour), Type: model.EventTimeout, Service: "payment"},
	}
	events[1] = events[1].DeriveID()

	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology(), Propagation: time.Minute})
	for _, edge := range graph.Edges {
		if edge.Type.Causal() {
			t.Fatalf("an hour-wide gap produced a causal edge: %#v", edge)
		}
	}
}

func TestBuildGraphChainRunsFromTheFirstBadEvent(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		traced(at(8), model.EventTimeout, "payment", "", "t1"),
		traced(at(9), model.EventError, "order", "", "t1"),
		traced(at(10), model.EventError, "gateway", "", "t1"),
	}
	events[0].FirstBad = true

	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology()})
	if len(graph.ChainLabels) < 3 {
		t.Fatalf("chain = %#v, want it to run from postgres outwards", graph.ChainLabels)
	}
	if graph.ChainLabels[0] != "postgres" {
		t.Fatalf("chain starts at %q, want the first bad event's component", graph.ChainLabels[0])
	}
	last := graph.ChainLabels[len(graph.ChainLabels)-1]
	if last != "gateway" {
		t.Fatalf("chain ends at %q, want the outermost symptom", last)
	}
}

func TestBuildGraphIsBounded(t *testing.T) {
	var events []model.SignalEvent
	for i := 0; i < 200; i++ {
		events = append(events, traced(at(0).Add(time.Duration(i)*time.Millisecond),
			model.EventError, "order", "", "t1"))
	}
	graph := BuildGraph(events, GraphOptions{Topology: checkoutTopology(), MaxEdges: 50})
	if len(graph.Edges) > 50 {
		t.Fatalf("%d edges, want the cap of 50", len(graph.Edges))
	}
}

// With no topology every edge degrades to correlation, which is the correct
// answer rather than a broken one.
func TestBuildGraphWithoutTopology(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventError, "a", "", ""),
		traced(at(4), model.EventError, "b", "", ""),
	}
	graph := BuildGraph(events, GraphOptions{})
	for _, edge := range graph.Edges {
		if edge.Type == model.RelCaused {
			t.Fatalf("causation was claimed with no call graph: %#v", edge)
		}
	}
}
