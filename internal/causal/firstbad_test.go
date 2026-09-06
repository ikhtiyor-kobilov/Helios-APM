package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// gateway → order → payment → postgres, the shape every example in the spec
// uses and the shape a request tree actually has.
func checkoutTopology() model.Topology {
	return model.Topology{
		Nodes: []model.TopologyNode{
			{Name: "gateway", Kind: model.NodeService},
			{Name: "order", Kind: model.NodeService},
			{Name: "payment", Kind: model.NodeService},
			{Name: "postgres", Kind: model.NodeInfrastructure},
		},
		Edges: []model.TopologyEdge{
			{Client: "gateway", Server: "order", ConnectionType: "http"},
			{Client: "order", Server: "payment", ConnectionType: "http"},
			{Client: "payment", Server: "postgres", ConnectionType: "db"},
		},
	}
}

func at(second int) time.Time {
	return time.Date(2026, 9, 6, 10, 42, second, 0, time.UTC)
}

func event(ts time.Time, kind model.EventType, service, dependency string, severity model.AnomalySeverity) model.SignalEvent {
	return model.SignalEvent{
		Timestamp: ts, Type: kind, Service: service,
		Dependency: dependency, Severity: severity,
	}.DeriveID()
}

// The canonical cascade. The last error is the gateway's and the loudest
// signal is the gateway's, and neither is the cause.
func TestFirstBadPicksTheDependencyNotTheLoudestSymptom(t *testing.T) {
	events := []model.SignalEvent{
		event(at(3), model.EventDBSlowQuery, "payment", "postgres", model.SeverityHigh),
		event(at(7), model.EventMetricAnomaly, "payment", "", model.SeverityHigh),
		event(at(8), model.EventTimeout, "payment", "", model.SeverityHigh),
		event(at(8), model.EventError, "order", "", model.SeverityHigh),
		event(at(8), model.EventError, "gateway", "", model.SeverityCritical),
	}

	result, ok := FirstBad(events, FirstBadOptions{Topology: checkoutTopology()})
	if !ok {
		t.Fatal("no first bad event was found")
	}
	if got := result.Event.Component(); got != "postgres" {
		t.Fatalf("first bad event is on %q, want postgres", got)
	}
	if !result.Event.FirstBad {
		t.Fatal("the returned event is not flagged")
	}
	if result.Reason == "" {
		t.Fatal("a first bad event with no reason is one nobody will believe")
	}
}

// Clocks differ between hosts and a bucket is a minute wide, so the gateway
// genuinely can stamp its 500 before the timeout that caused it.
func TestFirstBadIgnoresAnEarlierTimestampUpstream(t *testing.T) {
	gateway := model.SignalEvent{
		Timestamp: at(7).Add(980 * time.Millisecond),
		Type:      model.EventError, Service: "gateway", Severity: model.SeverityCritical,
	}.DeriveID()
	payment := event(at(8), model.EventTimeout, "payment", "", model.SeverityHigh)

	result, ok := FirstBad([]model.SignalEvent{gateway, payment}, FirstBadOptions{Topology: checkoutTopology()})
	if !ok {
		t.Fatal("no first bad event was found")
	}
	if got := result.Event.Component(); got != "payment" {
		t.Fatalf("first bad event is on %q, want payment: the gateway calls it", got)
	}
}

// A single detector's opinion must not be able to name the cause of an
// incident. That is the whole point of confirmation.
func TestFirstBadSkipsUnconfirmedAnomalies(t *testing.T) {
	noisy := event(at(1), model.EventMetricAnomaly, "cart", "", model.SeverityLow)
	real := event(at(8), model.EventTimeout, "payment", "", model.SeverityHigh)

	result, ok := FirstBad([]model.SignalEvent{noisy, real}, FirstBadOptions{Topology: checkoutTopology()})
	if !ok {
		t.Fatal("no first bad event was found")
	}
	if result.Event.Component() != "payment" {
		t.Fatalf("an unconfirmed anomaly on %q won", result.Event.Component())
	}
}

// A deploy is a cause, not a symptom. Calling it the first bad event would
// make every deploy an incident.
func TestFirstBadIgnoresDeployments(t *testing.T) {
	deploy := event(at(0), model.EventDeployment, "order", "", model.SeverityCritical)
	timeout := event(at(8), model.EventTimeout, "payment", "", model.SeverityHigh)

	result, ok := FirstBad([]model.SignalEvent{deploy, timeout}, FirstBadOptions{Topology: checkoutTopology()})
	if !ok || result.Event.Type == model.EventDeployment {
		t.Fatalf("the deploy was selected as the first bad event: %#v", result.Event)
	}
}

func TestFirstBadWithNothingToChooseFrom(t *testing.T) {
	quiet := []model.SignalEvent{
		event(at(1), model.EventRequest, "order", "", ""),
		event(at(2), model.EventMetricAnomaly, "order", "", model.SeverityLow),
	}
	if _, ok := FirstBad(quiet, FirstBadOptions{Topology: checkoutTopology()}); ok {
		t.Fatal("a window with no confirmed failure produced a first bad event")
	}
}

// Two unrelated services, no path either way: the earlier one wins, because
// there is no structure to overrule the clock with.
func TestFirstBadFallsBackToTimeWhenUnrelated(t *testing.T) {
	events := []model.SignalEvent{
		event(at(8), model.EventError, "search", "", model.SeverityHigh),
		event(at(3), model.EventError, "billing", "", model.SeverityHigh),
	}
	result, ok := FirstBad(events, FirstBadOptions{Topology: checkoutTopology()})
	if !ok {
		t.Fatal("no first bad event was found")
	}
	if result.Event.Service != "billing" {
		t.Fatalf("chose %q, want the earlier of two unrelated failures", result.Event.Service)
	}
}

func TestMarkFirstBadFlagsExactlyOne(t *testing.T) {
	events := []model.SignalEvent{
		event(at(3), model.EventDBSlowQuery, "payment", "postgres", model.SeverityHigh),
		event(at(8), model.EventTimeout, "payment", "", model.SeverityHigh),
		event(at(8), model.EventError, "gateway", "", model.SeverityCritical),
	}
	marked := MarkFirstBad(events, FirstBadOptions{Topology: checkoutTopology()})

	var flagged int
	for i, e := range marked {
		if e.ID != events[i].ID {
			t.Fatal("MarkFirstBad reordered the timeline")
		}
		if e.FirstBad {
			flagged++
			if e.Component() != "postgres" {
				t.Fatalf("flagged %q", e.Component())
			}
		}
	}
	if flagged != 1 {
		t.Fatalf("%d events flagged, want exactly one", flagged)
	}
}

func TestDependencyDepthOrdersTheCallGraph(t *testing.T) {
	depth := dependencyDepth(checkoutTopology())
	if !(depth["gateway"] < depth["order"] && depth["order"] < depth["payment"] && depth["payment"] < depth["postgres"]) {
		t.Fatalf("depths are not ordered by the call graph: %#v", depth)
	}
}

// A retry loop between two services is a real topology, and refusing to rank
// it would leave every tie in it unbroken.
func TestDependencyDepthTerminatesOnACycle(t *testing.T) {
	cyclic := model.Topology{Edges: []model.TopologyEdge{
		{Client: "a", Server: "b"},
		{Client: "b", Server: "a"},
		{Client: "b", Server: "c"},
	}}
	depth := dependencyDepth(cyclic)
	if len(depth) != 3 {
		t.Fatalf("depths = %#v, want one per node", depth)
	}
}

func TestCallReachIsTransitive(t *testing.T) {
	reach := callReach(checkoutTopology())
	if _, ok := reach["gateway"]["postgres"]; !ok {
		t.Fatal("gateway should reach postgres three calls away")
	}
	if _, ok := reach["postgres"]["gateway"]; ok {
		t.Fatal("reachability must be directed: postgres calls nothing")
	}
}
