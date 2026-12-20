package model

import (
	"slices"
	"testing"
	"time"
)

func TestBuildApplications_OverrideWinsAndRetiredServicesLeave(t *testing.T) {
	retired := time.Now()
	entries := []ServiceRegistryEntry{
		{Service: "checkout", Namespace: "shop"},
		{Service: "cart", Namespace: "legacy", Application: "shop"},
		{Service: "old", Namespace: "shop", RetiredAt: &retired},
		{Service: "cron"},
	}
	apps, unassigned := BuildApplications(entries, nil, nil)
	if len(apps) != 1 || apps[0].Name != "shop" || len(apps[0].Services) != 2 {
		t.Fatalf("apps = %+v", apps)
	}
	if apps[0].Services[0] != "cart" || apps[0].Services[1] != "checkout" {
		t.Errorf("services = %v, want sorted", apps[0].Services)
	}
	if len(unassigned) != 1 || unassigned[0] != "cron" {
		t.Errorf("unassigned = %v", unassigned)
	}
	// No traffic: no verdict, rather than a healthy one.
	if apps[0].Status.Level != TransactionUnknown {
		t.Errorf("level = %s, want unknown", apps[0].Status.Level)
	}
}

func TestBuildApplications_ItsOwnErrorRateIsJudgedToo(t *testing.T) {
	entries := []ServiceRegistryEntry{{Service: "worker", Namespace: "jobs"}}
	services := []ServiceSummary{{Name: "worker", RED: RED{Calls: 1000, Errors: 200}}}
	apps, _ := BuildApplications(entries, services, nil)
	if apps[0].Status.Level != TransactionCritical {
		t.Errorf("an application failing a fifth of its calls with no traced transaction = %s", apps[0].Status.Level)
	}
}

func TestValidateApplicationName(t *testing.T) {
	for name, ok := range map[string]bool{"": true, "shop": true, "Billing Platform": true, "a/b": false, " shop": false} {
		if err := ValidateApplicationName(name); (err == nil) != ok {
			t.Errorf("%q: err = %v", name, err)
		}
	}
}

func TestApplicationTopology_KeepsEdgesTouchingTheApplication(t *testing.T) {
	topology := Topology{
		Nodes: []TopologyNode{{Name: "a"}, {Name: "b"}, {Name: "x"}, {Name: "db"}},
		Edges: []TopologyEdge{{Client: "x", Server: "a"}, {Client: "a", Server: "db"}, {Client: "x", Server: "b"}},
	}
	nodes, edges := ApplicationTopology(topology, []string{"a"})
	if len(edges) != 2 || len(nodes) != 3 {
		t.Errorf("nodes = %d, edges = %d", len(nodes), len(edges))
	}
}

func TestApplicationMembers(t *testing.T) {
	retired := time.Now()
	entries := []ServiceRegistryEntry{
		{Service: "checkout", Namespace: "shop"},
		{Service: "cart", Application: "shop"},
		{Service: "ledger", Namespace: "billing"},
		{Service: "batch"},
		{Service: "old", Namespace: "shop", RetiredAt: &retired},
	}
	if got, ok := ApplicationMembers(entries, "shop"); !ok || !slices.Equal(got, []string{"cart", "checkout"}) {
		t.Fatalf("shop = %v, %v", got, ok)
	}
	if got, ok := ApplicationMembers(entries, UnassignedApplication); !ok || !slices.Equal(got, []string{"batch"}) {
		t.Fatalf("unassigned = %v, %v", got, ok)
	}
	if _, ok := ApplicationMembers(entries, "nope"); ok {
		t.Fatal("unknown application reported ok")
	}
}

func TestIntersectServices(t *testing.T) {
	if got := IntersectServices(nil, []string{"a", "b"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("unscoped = %v", got)
	}
	got := IntersectServices([]string{"x"}, []string{"a", "b"})
	if got == nil || len(got) != 0 {
		t.Fatalf("disjoint must be empty and non-nil, got %#v", got)
	}
	if got := IntersectServices([]string{"b", "z"}, []string{"a", "b"}); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("overlap = %v", got)
	}
}

func TestApplicationMembers_AgreesWithBuildApplicationsAcrossEnvironments(t *testing.T) {
	// The registry keeps a row per (service, environment). The picker and the
	// overview come from BuildApplications, which files a service once, under
	// the first application any of its rows names; membership has to match it.
	entries := []ServiceRegistryEntry{
		{Service: "checkout", Environment: "production", Namespace: "shop"},
		{Service: "checkout", Environment: "staging"},
		{Service: "cart", Environment: "production", Namespace: "shop"},
		{Service: "cart", Environment: "staging", Namespace: "shop"},
		{Service: "batch", Environment: "production"},
	}
	if got, _ := ApplicationMembers(entries, "shop"); !slices.Equal(got, []string{"cart", "checkout"}) {
		t.Fatalf("shop = %v, want each service once", got)
	}
	if got, _ := ApplicationMembers(entries, UnassignedApplication); !slices.Equal(got, []string{"batch"}) {
		t.Fatalf("unassigned = %v, want only what no row files anywhere", got)
	}
	apps, unassigned := BuildApplications(entries, nil, nil)
	if len(apps) != 1 || !slices.Equal(apps[0].Services, []string{"cart", "checkout"}) || !slices.Equal(unassigned, []string{"batch"}) {
		t.Fatalf("BuildApplications = %+v, %v; the two must agree", apps, unassigned)
	}
}

func TestMarkRetiredSending_NamesRetiredServicesThatStillSend(t *testing.T) {
	now := time.Now()
	retiredAt := now.Add(-48 * time.Hour)
	entries := []ServiceRegistryEntry{
		{Service: "checkout", Namespace: "shop", LastSeenAt: now},
		// Retired, and still sending inside the window: named.
		{Service: "storefront", Environment: "prod", Namespace: "shop", LastSeenAt: now.Add(-time.Minute), RetiredAt: &retiredAt},
		// Retired and quiet since: retiring did what it was for.
		{Service: "old", Namespace: "shop", LastSeenAt: retiredAt.Add(-time.Hour), RetiredAt: &retiredAt},
		// Sent after it was retired, but not in this window.
		{Service: "batch", Namespace: "shop", LastSeenAt: now.Add(-2 * time.Hour), RetiredAt: &retiredAt},
	}
	apps, _ := BuildApplications(entries, nil, nil)
	MarkRetiredSending(apps, entries, now.Add(-15*time.Minute))

	want := []RetiredService{{Service: "storefront", Environment: "prod"}}
	if !slices.Equal(apps[0].RetiredSending, want) {
		t.Errorf("retired sending = %+v, want %+v", apps[0].RetiredSending, want)
	}
}
