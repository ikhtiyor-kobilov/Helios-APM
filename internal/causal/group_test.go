package causal

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func clusterWith(clusters []Cluster, component string) (Cluster, bool) {
	for _, c := range clusters {
		for _, name := range c.Components {
			if name == component {
				return c, true
			}
		}
	}
	return Cluster{}, false
}

// The failure this exists to fix: a cascade firing eleven alerts must be one
// incident, not eleven with the cause in none of them.
func TestGroupEventsMergesACascade(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		traced(at(7), model.EventTimeout, "payment", "", "t1"),
		traced(at(8), model.EventError, "order", "", "t1"),
		traced(at(9), model.EventError, "gateway", "", "t1"),
	}
	clusters := GroupEvents(events, GroupOptions{Topology: checkoutTopology()})

	if len(clusters) != 1 {
		t.Fatalf("%d clusters, want one incident: %#v", len(clusters), clusters)
	}
	if len(clusters[0].Events) != 4 {
		t.Fatalf("%d events in the cluster, want all four", len(clusters[0].Events))
	}
	if len(clusters[0].Reasons) == 0 {
		t.Fatal("a merge with no recorded reason cannot be argued with")
	}
}

// One criterion is not enough. Two unrelated problems at the same moment share
// only proximity, and merging on that alone would join everything that happens
// during a busy afternoon.
func TestGroupEventsKeepsConcurrentUnrelatedProblemsApart(t *testing.T) {
	events := []model.SignalEvent{
		(model.SignalEvent{Timestamp: at(3), Type: model.EventError, Service: "billing", Fingerprint: "aaa"}).DeriveID(),
		(model.SignalEvent{Timestamp: at(4), Type: model.EventError, Service: "search", Fingerprint: "bbb"}).DeriveID(),
	}
	clusters := GroupEvents(events, GroupOptions{Topology: checkoutTopology()})
	if len(clusters) != 2 {
		t.Fatalf("%d clusters, want two: %#v", len(clusters), clusters)
	}
}

// A cascade through an uninstrumented middle service still has to come out as
// one incident: A joins B, B joins C, and A and C share nothing directly.
func TestGroupEventsIsTransitive(t *testing.T) {
	events := []model.SignalEvent{
		(model.SignalEvent{Timestamp: at(1), Type: model.EventError, Service: "a", Fingerprint: "same"}).DeriveID(),
		(model.SignalEvent{Timestamp: at(30), Type: model.EventError, Service: "b", Fingerprint: "same"}).DeriveID(),
		(model.SignalEvent{Timestamp: at(59), Type: model.EventError, Service: "c", Fingerprint: "same"}).DeriveID(),
	}
	clusters := GroupEvents(events, GroupOptions{Window: time.Minute})
	if len(clusters) != 1 {
		t.Fatalf("%d clusters, want one chain: %#v", len(clusters), clusters)
	}
}

// Two problems an hour apart are two incidents however similar they look.
func TestGroupEventsSplitsOnTime(t *testing.T) {
	events := []model.SignalEvent{
		(model.SignalEvent{Timestamp: at(1), Type: model.EventError, Service: "order", Fingerprint: "x"}).DeriveID(),
		(model.SignalEvent{Timestamp: at(1).Add(time.Hour), Type: model.EventError, Service: "order", Fingerprint: "x"}).DeriveID(),
	}
	if clusters := GroupEvents(events, GroupOptions{}); len(clusters) != 2 {
		t.Fatalf("%d clusters, want two an hour apart", len(clusters))
	}
}

func TestGroupEventsIgnoresContext(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(1), model.EventRequest, "cart", "", "t1"),
		traced(at(2), model.EventSpan, "cart", "", "t1"),
	}
	if clusters := GroupEvents(events, GroupOptions{}); len(clusters) != 0 {
		t.Fatalf("context events formed %d clusters", len(clusters))
	}
}

func TestClusterDescribe(t *testing.T) {
	events := []model.SignalEvent{
		traced(at(3), model.EventDBSlowQuery, "payment", "postgres", "t1"),
		traced(at(8), model.EventTimeout, "payment", "", "t1"),
	}
	clusters := GroupEvents(events, GroupOptions{Topology: checkoutTopology()})
	if got := clusters[0].Describe(); got == "" {
		t.Fatal("a cluster with no description cannot be a row in a list")
	}
	if _, ok := clusterWith(clusters, "postgres"); !ok {
		t.Fatalf("postgres is not among the cluster's components: %#v", clusters[0].Components)
	}
	if clusters[0].Start.After(clusters[0].End) {
		t.Fatal("the cluster window is inverted")
	}
}
