package model

import (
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
