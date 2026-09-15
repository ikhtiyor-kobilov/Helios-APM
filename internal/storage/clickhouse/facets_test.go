package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildFacetsQuery_HasNoTimePredicate(t *testing.T) {
	sql, args := buildFacetsQuery("helios", model.TopologyFilter{Range: window})
	assertBindable(t, sql, args)

	// The language a service is written in is not a measurement over the map's
	// window. Filtering by one would blank every icon on a five-minute map of
	// a service that last deployed yesterday.
	if strings.Contains(sql, "ts >=") || strings.Contains(sql, "timestamp") {
		t.Errorf("facets are filtered by time:\n%s", sql)
	}

	scoped, args := buildFacetsQuery("helios", model.TopologyFilter{Range: window, Environment: "production"})
	assertBindable(t, scoped, args)
	if !strings.Contains(scoped, "deployment_env = ?") {
		t.Errorf("environment is not applied:\n%s", scoped)
	}
}

func TestAttachFacets_LeavesAnUnknownNodeWithout(t *testing.T) {
	nodes := []model.TopologyNode{
		{Name: "checkout"},
		{Name: "postgresql"},
		{Name: "unseen"},
	}
	attachFacets(nodes, map[string]model.EntityFacet{
		"checkout":   {Language: "go", SDK: "opentelemetry"},
		"postgresql": {Technology: "postgresql"},
		// A row that exists but says nothing is the same as no row: the
		// console has to be able to tell "nothing reported" from "reported
		// blank", and an empty facet on the node would erase the difference.
		"unseen": {},
	})

	if nodes[0].Facet == nil || nodes[0].Facet.Language != "go" {
		t.Errorf("checkout facet = %+v, want language go", nodes[0].Facet)
	}
	if nodes[1].Facet == nil || nodes[1].Facet.Technology != "postgresql" {
		t.Errorf("postgresql facet = %+v", nodes[1].Facet)
	}
	if nodes[2].Facet != nil {
		t.Errorf("unseen facet = %+v, want none", nodes[2].Facet)
	}
}

func TestDominantConnectionType_IsTheBusiestEdge(t *testing.T) {
	edges := []model.TopologyEdge{
		{Client: "admin", Server: "redis", ConnectionType: "http", RED: model.RED{Calls: 3}},
		{Client: "checkout", Server: "redis", ConnectionType: "db", RED: model.RED{Calls: 900}},
		{Client: "cart", Server: "payment", ConnectionType: "grpc", RED: model.RED{Calls: 40}},
	}

	if got := dominantConnectionType(edges, "redis"); got != "db" {
		t.Errorf("redis = %q, want db — the busiest edge decides", got)
	}
	if got := dominantConnectionType(edges, "nobody"); got != "" {
		t.Errorf("unknown node = %q, want empty", got)
	}
}
