package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

var now = time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)

// fakeStore records what the handlers asked for and returns what a test told
// it to. Handlers are HTTP logic; they are tested without a database.
type fakeStore struct {
	serviceFilter  model.ServiceFilter
	topologyFilter model.TopologyFilter
	traceFilter    model.TraceFilter
	redFilter      model.REDFilter
	requestedTrace model.TraceID
	requestedName  string

	services []model.ServiceSummary
	detail   model.ServiceDetail
	topology model.Topology
	traces   []model.TraceSummary
	trace    model.Trace
	series   model.REDSeries

	err error
}

func (f *fakeStore) Services(_ context.Context, filter model.ServiceFilter) ([]model.ServiceSummary, error) {
	f.serviceFilter = filter
	return f.services, f.err
}

func (f *fakeStore) Service(_ context.Context, name string, filter model.ServiceFilter) (model.ServiceDetail, error) {
	f.requestedName, f.serviceFilter = name, filter
	return f.detail, f.err
}

func (f *fakeStore) Topology(_ context.Context, filter model.TopologyFilter) (model.Topology, error) {
	f.topologyFilter = filter
	return f.topology, f.err
}

func (f *fakeStore) Traces(_ context.Context, filter model.TraceFilter) ([]model.TraceSummary, error) {
	f.traceFilter = filter
	return f.traces, f.err
}

func (f *fakeStore) Trace(_ context.Context, id model.TraceID) (model.Trace, error) {
	f.requestedTrace = id
	return f.trace, f.err
}

func (f *fakeStore) RED(_ context.Context, filter model.REDFilter) (model.REDSeries, error) {
	f.redFilter = filter
	return f.series, f.err
}

func newServer(t *testing.T, store *fakeStore) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:       store,
		Logger:      slog.New(slog.DiscardHandler),
		CORSOrigins: []string{"http://localhost:5173"},
		Version:     "test",
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, want, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
}

func TestServices_ReturnsTheRollup(t *testing.T) {
	store := &fakeStore{services: []model.ServiceSummary{
		{Name: "checkout", RED: model.NewRED(100, 5, model.Quantiles{P99: 42}, time.Minute)},
	}}

	rec := get(t, newServer(t, store), "/api/v1/services")
	assertStatus(t, rec, http.StatusOK)

	body := decode[struct {
		Range    model.TimeRange        `json:"range"`
		Services []model.ServiceSummary `json:"services"`
	}](t, rec)

	if len(body.Services) != 1 || body.Services[0].Name != "checkout" {
		t.Fatalf("services = %+v", body.Services)
	}
	if body.Services[0].Latency.P99 != 42 {
		t.Errorf("P99 = %d, want 42", body.Services[0].Latency.P99)
	}
}

// An empty result is an empty list, never null: a console that has to guard
// every array against null is a console with a bug waiting in it.
func TestServices_EmptyResultIsAnEmptyArray(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/services")
	assertStatus(t, rec, http.StatusOK)

	if got := rec.Body.String(); !contains(got, `"services":[]`) {
		t.Errorf("body = %s, want an empty array", got)
	}
}

func TestServices_DefaultsToTheLastFifteenMinutes(t *testing.T) {
	store := &fakeStore{}
	get(t, newServer(t, store), "/api/v1/services")

	if got := store.serviceFilter.Range.Duration(); got != 15*time.Minute {
		t.Errorf("default window = %v, want 15m", got)
	}
	if !store.serviceFilter.Range.To.Equal(now) {
		t.Errorf("window ends at %s, want now %s", store.serviceFilter.Range.To, now)
	}
}

func TestServices_AcceptsAnExplicitRangeAndEnvironment(t *testing.T) {
	store := &fakeStore{}
	from := now.Add(-2 * time.Hour)

	rec := get(t, newServer(t, store), fmt.Sprintf("/api/v1/services?from=%s&to=%s&env=production",
		from.Format(time.RFC3339), now.Format(time.RFC3339)))
	assertStatus(t, rec, http.StatusOK)

	if !store.serviceFilter.Range.From.Equal(from) {
		t.Errorf("From = %s, want %s", store.serviceFilter.Range.From, from)
	}
	if store.serviceFilter.Environment != "production" {
		t.Errorf("Environment = %q", store.serviceFilter.Environment)
	}
}

func TestRangeParsing_RejectsBadInput(t *testing.T) {
	tests := map[string]string{
		"unparseable from":   "/api/v1/services?from=yesterday",
		"unparseable to":     "/api/v1/services?to=soon",
		"backwards range":    "/api/v1/services?from=2026-08-30T12:00:00Z&to=2026-08-30T11:00:00Z",
		"empty range":        "/api/v1/services?from=2026-08-30T12:00:00Z&to=2026-08-30T12:00:00Z",
		"wider than the ttl": "/api/v1/services?from=2020-01-01T00:00:00Z&to=2026-08-30T12:00:00Z",
	}
	for name, target := range tests {
		t.Run(name, func(t *testing.T) {
			rec := get(t, newServer(t, &fakeStore{}), target)
			assertStatus(t, rec, http.StatusBadRequest)
		})
	}
}

func TestServiceDetail_PassesTheNameFromThePath(t *testing.T) {
	store := &fakeStore{detail: model.ServiceDetail{
		ServiceSummary: model.ServiceSummary{Name: "payment"},
	}}

	rec := get(t, newServer(t, store), "/api/v1/services/payment")
	assertStatus(t, rec, http.StatusOK)

	if store.requestedName != "payment" {
		t.Errorf("requested %q, want payment", store.requestedName)
	}
}

func TestServiceDetail_UnknownServiceIs404(t *testing.T) {
	store := &fakeStore{err: fmt.Errorf("service %q: %w", "ghost", model.ErrNotFound)}

	rec := get(t, newServer(t, store), "/api/v1/services/ghost")
	assertStatus(t, rec, http.StatusNotFound)

	body := decode[struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}](t, rec)
	if body.Error.Code != "not_found" {
		t.Errorf("error code = %q, want not_found", body.Error.Code)
	}
}

func TestTopology_ReturnsNodesAndEdges(t *testing.T) {
	store := &fakeStore{topology: model.Topology{
		Nodes: []model.TopologyNode{{Name: "checkout", Kind: model.NodeService}},
		Edges: []model.TopologyEdge{{Client: "checkout", Server: "payment"}},
	}}

	rec := get(t, newServer(t, store), "/api/v1/topology?env=production")
	assertStatus(t, rec, http.StatusOK)

	if store.topologyFilter.Environment != "production" {
		t.Errorf("Environment = %q", store.topologyFilter.Environment)
	}
	body := decode[model.Topology](t, rec)
	if len(body.Nodes) != 1 || len(body.Edges) != 1 {
		t.Errorf("topology = %+v", body)
	}
}

func TestTraces_ParsesEveryFilter(t *testing.T) {
	store := &fakeStore{}

	rec := get(t, newServer(t, store),
		"/api/v1/traces?service=checkout&operation=POST+%2Fcheckout&status=error&min_duration_ns=500000000&limit=25&env=production")
	assertStatus(t, rec, http.StatusOK)

	f := store.traceFilter
	if f.Service != "checkout" {
		t.Errorf("Service = %q", f.Service)
	}
	if f.Operation != "POST /checkout" {
		t.Errorf("Operation = %q", f.Operation)
	}
	if f.Status != model.StatusFilterError {
		t.Errorf("Status = %q", f.Status)
	}
	if f.MinDurationNS != 500_000_000 {
		t.Errorf("MinDurationNS = %d", f.MinDurationNS)
	}
	if f.Limit != 25 {
		t.Errorf("Limit = %d", f.Limit)
	}
	if f.Environment != "production" {
		t.Errorf("Environment = %q", f.Environment)
	}
}

func TestTraces_RejectsInvalidFilters(t *testing.T) {
	tests := map[string]string{
		"unknown status":       "/api/v1/traces?status=broken",
		"negative duration":    "/api/v1/traces?min_duration_ns=-1",
		"non-numeric duration": "/api/v1/traces?min_duration_ns=slow",
		"non-numeric limit":    "/api/v1/traces?limit=all",
	}
	for name, target := range tests {
		t.Run(name, func(t *testing.T) {
			assertStatus(t, get(t, newServer(t, &fakeStore{}), target), http.StatusBadRequest)
		})
	}
}

func TestTrace_ParsesTheIDFromThePath(t *testing.T) {
	const hexID = "4bf92f3577b34da6a3ce929d0e0e4736"
	want, err := model.ParseTraceID(hexID)
	if err != nil {
		t.Fatalf("ParseTraceID: %v", err)
	}
	store := &fakeStore{trace: model.Trace{
		TraceSummary: model.TraceSummary{TraceID: want},
		Spans:        []model.TraceSpan{{Operation: "POST /checkout"}},
	}}

	rec := get(t, newServer(t, store), "/api/v1/traces/"+hexID)
	assertStatus(t, rec, http.StatusOK)

	if store.requestedTrace != want {
		t.Errorf("requested %s, want %s", store.requestedTrace, want)
	}
	if !contains(rec.Body.String(), `"trace_id":"`+hexID+`"`) {
		t.Errorf("trace id is not hex in the response: %s", rec.Body.String())
	}
}

func TestTrace_MalformedIDIs400(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/traces/not-a-trace"), http.StatusBadRequest)
}

func TestTrace_UnknownIDIs404(t *testing.T) {
	store := &fakeStore{err: fmt.Errorf("trace: %w", model.ErrNotFound)}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736"), http.StatusNotFound)
}

func TestRED_RequiresAService(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/metrics/red"), http.StatusBadRequest)
}

func TestRED_ParsesStepAndOperation(t *testing.T) {
	store := &fakeStore{}

	rec := get(t, newServer(t, store), "/api/v1/metrics/red?service=checkout&operation=POST+%2Fcheckout&step=5m&kind=client")
	assertStatus(t, rec, http.StatusOK)

	if store.redFilter.Service != "checkout" || store.redFilter.Operation != "POST /checkout" {
		t.Errorf("filter = %+v", store.redFilter)
	}
	if store.redFilter.Step != 5*time.Minute {
		t.Errorf("Step = %v, want 5m", store.redFilter.Step)
	}
	if store.redFilter.Kind != "client" {
		t.Errorf("Kind = %q, want client", store.redFilter.Kind)
	}
}

func TestRED_RejectsAMalformedStep(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/metrics/red?service=checkout&step=often"), http.StatusBadRequest)
}

func TestHealth_ReportsTheVersion(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/health")
	assertStatus(t, rec, http.StatusOK)

	body := decode[struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}](t, rec)
	if body.Status != "ok" || body.Version != "test" {
		t.Errorf("health = %+v", body)
	}
}

// A store failure is the operator's problem, not the caller's. The response
// says something broke; the detail goes to the log, where it cannot leak a
// table name or a hostname to whoever is holding the console open.
func TestStoreFailure_Is500AndDoesNotEchoTheCause(t *testing.T) {
	store := &fakeStore{err: errors.New("dial tcp 10.0.0.7:9000: connection refused")}

	rec := get(t, newServer(t, store), "/api/v1/services")
	assertStatus(t, rec, http.StatusInternalServerError)

	if contains(rec.Body.String(), "10.0.0.7") {
		t.Errorf("internal detail leaked into the response: %s", rec.Body.String())
	}
}

func TestUnknownRouteIsJSON404(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/nonsense")
	assertStatus(t, rec, http.StatusNotFound)
}

func TestWrongMethodIs405(t *testing.T) {
	rec := httptest.NewRecorder()
	newServer(t, &fakeStore{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/services", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestCORS_AllowsTheConfiguredOriginOnly(t *testing.T) {
	h := newServer(t, &fakeStore{})

	allowed := httptest.NewRequest(http.MethodGet, "/api/v1/services", nil)
	allowed.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, allowed)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Allow-Origin = %q, want the configured origin", got)
	}

	denied := httptest.NewRequest(http.MethodGet, "/api/v1/services", nil)
	denied.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, denied)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Allow-Origin = %q for an unlisted origin, want none", got)
	}
}

func TestCORS_AnswersPreflight(t *testing.T) {
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/services", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)

	rec := httptest.NewRecorder()
	newServer(t, &fakeStore{}).ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Errorf("preflight status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Error("preflight did not advertise the allowed methods")
	}
}

func TestNewServer_RequiresAStore(t *testing.T) {
	if _, err := api.NewServer(api.Options{}); err == nil {
		t.Error("NewServer without a Store returned no error")
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
