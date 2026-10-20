package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/api"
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

// appHarness is the auth harness with the optional stores the list pages read
// from wired in, so each one's filter can be read back.
func appHarness(t *testing.T) (*authHarness, *fakeLogs, *fakeMetrics) {
	t.Helper()
	logs, metrics := &fakeLogs{}, &fakeMetrics{}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.Logs, o.Metrics, o.Databases = logs, metrics, &fakeDatabaseReads{}
	})
	seedApplications(t, h)
	return h, logs, metrics
}

func TestAppScope_ListEndpointsPassTheApplicationToTheStore(t *testing.T) {
	h, logs, metrics := appHarness(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	want := []string{"cart", "checkout"}

	for _, tc := range []struct {
		path string
		got  func() []string
	}{
		{"/api/v1/traces", func() []string { return h.testStore.traceFilter.AllowedServices }},
		{"/api/v1/transactions", func() []string { return h.testStore.transactionFilter.Services }},
		{"/api/v1/errors", func() []string { return h.testStore.errorFilter.AllowedServices }},
		{"/api/v1/backends", func() []string { return h.testStore.backendFilter.AllowedServices }},
		{"/api/v1/databases", func() []string { return h.testStore.backendFilter.AllowedServices }},
		{"/api/v1/logs", func() []string { return logs.filter.AllowedServices }},
		{"/api/v1/logs/patterns", func() []string { return logs.patternFilter.AllowedServices }},
		{"/api/v1/metrics/names", func() []string { return metrics.seriesFilter.AllowedServices }},
		{"/api/v1/metrics/series?name=x", func() []string { return metrics.seriesFilter.AllowedServices }},
		{"/api/v1/metrics/query?name=x", func() []string { return metrics.query.AllowedServices }},
	} {
		t.Run(tc.path, func(t *testing.T) {
			h.testStore.traceFilter, h.testStore.transactionFilter = model.TraceFilter{}, model.TransactionFilter{}
			h.testStore.errorFilter, h.testStore.backendFilter = model.ErrorFilter{}, model.BackendFilter{}
			logs.filter, logs.patternFilter = model.LogFilter{}, model.LogPatternFilter{}
			metrics.seriesFilter, metrics.query = model.MetricSeriesFilter{}, model.MetricQuery{}

			sep := "?"
			if strings.Contains(tc.path, "?") {
				sep = "&"
			}
			rec := request(t, h.handler, http.MethodGet, tc.path+sep+"app=shop", "", withSession(token, csrf))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
			}
			if got := tc.got(); !slices.Equal(got, want) {
				t.Fatalf("the store was asked about %v, want shop's services %v", got, want)
			}
		})
	}
}

func TestAppScope_UnknownAppOnAListIsNotFound(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/traces?app=nope", "", withSession(token, csrf)); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAppScope_DisjointTeamGetsEmptyNotEverything(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.scopedSession(t, "guest@example.com", "ledger")

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/traces?app=shop", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := h.testStore.traceFilter.AllowedServices; got == nil || len(got) != 0 {
		t.Fatalf("AllowedServices = %#v, want an empty non-nil list: nil would mean the whole estate", got)
	}
}

func TestAppScope_TraceDetailIgnoresTheApp(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	h.testStore.trace = model.Trace{
		TraceSummary: model.TraceSummary{TraceID: model.TraceID{1}, SpanCount: 2, Services: []string{"checkout", "ledger"}},
		Spans: []model.TraceSpan{
			{SpanID: model.SpanID{1}, Service: "checkout", Operation: "POST /checkout", Status: "ok"},
			{SpanID: model.SpanID{2}, Service: "ledger", Operation: "POST /post", Status: "ok"},
		},
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/traces/01000000000000000000000000000000?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"ledger"`) {
		t.Fatalf("a trace opened inside shop lost billing's span: %s", rec.Body)
	}
}

func TestAppScope_AdminKeepsServicelessRules(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	for _, body := range []string{`{
		"name":"every tier","kind":"health",
		"definition":{"scope":"service","min_calls":10,
			"critical":{"match":"any","conditions":[{"metric":"error_rate","comparator":">","threshold":0.1}]}},
		"channel_ids":[1]
	}`, `{
		"name":"ledger p99","kind":"threshold","service":"ledger","environment":"production",
		"severity":"critical","for_seconds":300,
		"definition":{"metric":"latency_p99","comparator":">","threshold":500000000},
		"channel_ids":[1]
	}`} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", body, withSession(token, csrf)); rec.Code != http.StatusCreated {
			t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body)
		}
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/alert-rules?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "every tier") {
		t.Errorf("a rule that watches everything vanished inside an application: %s", body)
	}
	if strings.Contains(body, "ledger p99") {
		t.Errorf("billing's rule is listed inside shop: %s", body)
	}
}

func TestAppScope_ChangesKeepServiceless(t *testing.T) {
	changes := &fakeChangeLog{}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.Changes = changes })
	seedApplications(t, h)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/changes?app=shop", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !slices.Equal(changes.filter.Services, []string{"cart", "checkout"}) || !changes.filter.KeepServiceless {
		t.Fatalf("filter = %+v, want shop's services and the service-less changes", changes.filter)
	}

	request(t, h.handler, http.MethodGet, "/api/v1/changes", "", withSession(token, csrf))
	if changes.filter.Services != nil || changes.filter.KeepServiceless {
		t.Fatalf("without an application the change log must be asked exactly as before, got %+v", changes.filter)
	}
}

func TestTopology_AppNamesItsDatabases(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)
	h.testStore.databaseNames = map[string][]string{"postgres": {"orders", "users"}}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := decodeTopology(t, rec.Body.Bytes())["postgres"].Databases; !slices.Equal(got, []string{"orders", "users"}) {
		t.Fatalf("postgres databases = %v, want the names shop calls", got)
	}
	if got := h.testStore.databaseNamesFilter.Services; !slices.Equal(got, []string{"cart", "checkout"}) {
		t.Fatalf("names were read for %v, want shop's services", got)
	}

	// The estate-wide map does not pay for the extra read.
	h.testStore.databaseNamesFilter = model.DatabaseNamesFilter{}
	request(t, h.handler, http.MethodGet, "/api/v1/topology", "", withSession(token, csrf))
	if h.testStore.databaseNamesFilter.Services != nil {
		t.Fatal("database names were read for a map drawn without an application")
	}
}

func TestAppScope_TransactionPathsAreRedactedByTheTeamOnly(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/transactions?app=shop", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	// AllowedServices also redacts each transaction's path. A transaction that
	// crosses into billing must keep billing's services for a viewer who may
	// see them: the application chooses rows, it does not hide.
	if got := h.testStore.transactionFilter.AllowedServices; got != nil {
		t.Fatalf("AllowedServices = %v, want the unscoped viewer's nil", got)
	}
}

func TestAppScope_AnExplicitServiceIsAskedAboutWhole(t *testing.T) {
	h, _, _ := appHarness(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	// A service page reached from inside shop can be about billing's ledger;
	// naming it is the question, and the selection must not empty the answer.
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/traces?app=shop&service=ledger", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := h.testStore.traceFilter.AllowedServices; got != nil {
		t.Fatalf("AllowedServices = %v, want the team scope (nil) once a service is named", got)
	}
}

func TestTopology_DatabaseNamesAreBestEffort(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seedApplications(t, h)
	h.testStore.databaseNamesErr = errors.New("spans scan timed out")

	// The names are labels. A slow scan over a week of spans must cost the
	// map its labels, not the map itself.
	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology?app=shop", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if nodes := decodeTopology(t, rec.Body.Bytes()); len(nodes) == 0 {
		t.Fatal("the map came back empty")
	}
}

// The detectors analyse the busiest few services when none is named. Without
// the application, a quiet application's services are never among them, and
// its performance page would say "no deviation" about services nobody looked
// at. With it, the candidates are the application's.
func TestAnomaliesAndPredictions_AnalyseTheApplicationsServices(t *testing.T) {
	for _, path := range []string{"/api/v1/anomalies?app=shop", "/api/v1/predictions?app=shop"} {
		h := newAuthServer(t, authTestConfig())
		token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
		seedApplications(t, h)

		rec := request(t, h.handler, http.MethodGet, path, "", withSession(token, csrf))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", path, rec.Code, rec.Body)
		}
		got := slices.Clone(h.investigator.scope())
		slices.Sort(got)
		if !slices.Equal(got, []string{"cart", "checkout"}) {
			t.Errorf("%s: analysed %v, want shop's services", path, got)
		}
	}
}
