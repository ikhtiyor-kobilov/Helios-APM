package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// The application in ?app= is a view, not a boundary: these tests pin that it
// narrows what a page lists, keeps the map's neighbours, and never widens or
// replaces the caller's team scope.

func decodeTopology(t *testing.T, body []byte) map[string]model.TopologyNode {
	t.Helper()
	var topo model.Topology
	if err := json.Unmarshal(body, &topo); err != nil {
		t.Fatalf("decode: %v", err)
	}
	nodes := make(map[string]model.TopologyNode, len(topo.Nodes))
	for _, node := range topo.Nodes {
		nodes[node.Name] = node
	}
	return nodes
}

func TestTopology_AppKeepsTheNeighbourhoodAndMarksTheBoundary(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)
	h.testStore.topology.Edges = append(h.testStore.topology.Edges, model.TopologyEdge{Client: "checkout", Server: "ledger"})

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	nodes := decodeTopology(t, rec.Body.Bytes())

	names := make([]string, 0, len(nodes))
	for name := range nodes {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"cart", "checkout", "ledger", "postgres"}) {
		t.Fatalf("nodes = %v, want shop's services and their neighbours", names)
	}
	if ledger := nodes["ledger"]; !ledger.Boundary || ledger.Application != "billing" {
		t.Errorf("ledger = %+v, want a billing boundary node", ledger)
	}
	if checkout := nodes["checkout"]; checkout.Boundary || checkout.Application != "shop" {
		t.Errorf("checkout = %+v, want a shop member", checkout)
	}
	if postgres := nodes["postgres"]; postgres.Boundary || postgres.Application != "" {
		t.Errorf("postgres = %+v, infrastructure belongs to no application", postgres)
	}

	var topo model.Topology
	_ = json.Unmarshal(rec.Body.Bytes(), &topo)
	for _, edge := range topo.Edges {
		if edge.Client == "ledger" {
			t.Errorf("edge %s→%s is billing's own call and has no place on shop's map", edge.Client, edge.Server)
		}
	}
}

func TestTopology_UnknownAppIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app=nope", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an application nobody reports", rec.Code)
	}
}

func TestTopology_AppStillRespectsTeamScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")
	seedApplications(t, h)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	// The store applies the team scope; the application is applied after it,
	// so the store must see the team's list and never the application's.
	if got := h.testStore.topologyFilter.AllowedServices; !slices.Equal(got, []string{"checkout"}) {
		t.Fatalf("AllowedServices reached the store as %v, want the team scope only", got)
	}
}

func TestTopology_UnassignedApp(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)
	h.testStore.topology.Nodes = append(h.testStore.topology.Nodes, model.TopologyNode{Name: "batch", Kind: model.NodeService})
	h.testStore.topology.Edges = append(h.testStore.topology.Edges, model.TopologyEdge{Client: "batch", Server: "postgres"})

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app="+model.UnassignedApplication, "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	nodes := decodeTopology(t, rec.Body.Bytes())
	if len(nodes) != 2 {
		t.Fatalf("nodes = %v, want batch and its database", nodes)
	}
	if batch := nodes["batch"]; batch.Boundary || batch.Application != model.UnassignedApplication {
		t.Errorf("batch = %+v, want an unassigned member", batch)
	}
}

func TestTopology_WithoutAppIsUnchanged(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, `"boundary"`) || strings.Contains(body, `"application"`) {
		t.Fatalf("an estate-wide map must not carry application fields: %s", body)
	}
	if nodes := decodeTopology(t, rec.Body.Bytes()); len(nodes) != 4 {
		t.Fatalf("nodes = %d, want the whole seeded map", len(nodes))
	}
}

func TestApplication_MapMarksItsBoundary(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)
	h.testStore.topology.Edges = append(h.testStore.topology.Edges, model.TopologyEdge{Client: "checkout", Server: "ledger"})

	rec := request(t, h.handler, http.MethodGet, "/api/v1/applications/shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var detail model.ApplicationDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, node := range detail.Nodes {
		if node.Name == "ledger" && (!node.Boundary || node.Application != "billing") {
			t.Fatalf("ledger = %+v, want the overview map to mark billing's service as the boundary", node)
		}
	}
}
