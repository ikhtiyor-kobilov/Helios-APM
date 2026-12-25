package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/api"
	"github.com/sirius-io/sirius/internal/model"
)

var now = time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)

// fakeStore records what the handlers asked for and returns what a test told
// it to. Handlers are HTTP logic; they are tested without a database.
type fakeStore struct {
	cacheWriters   []model.CacheWriter
	requestFilter  model.RequestFilter
	requestSummary model.RequestSummary
	requests       []model.RequestSample
	serviceFilter  model.ServiceFilter
	topologyFilter model.TopologyFilter

	databaseNames       map[string][]string
	databaseNamesFilter model.DatabaseNamesFilter
	databaseNamesErr    error
	traceFilter         model.TraceFilter
	redFilter           model.REDFilter
	edgeFilter          model.EdgeREDFilter
	tierFilter          model.TierNodesFilter
	tiers               map[string]model.TierNodes
	transactionFilter   model.TransactionFilter
	requestedTrace      model.TraceID
	linkedWindow        model.TimeRange
	linkedFrom          []model.LinkedSpan
	linkedFromErr       error
	requestedName       string

	services     []model.ServiceSummary
	trendFilter  model.ServiceTrendFilter
	trends       []model.ServiceTrend
	heapFilter   model.HeapFilter
	heap         []model.HeapSeries
	detail       model.ServiceDetail
	topology     model.Topology
	traces       []model.TraceSummary
	trace        model.Trace
	series       model.REDSeries
	transactions []model.BusinessTransaction

	transactionDetailFilter model.TransactionDetailFilter
	transactionDetail       model.TransactionDetail
	slowTracesFilter        model.TransactionDetailFilter
	slowTraces              []model.Trace

	transactionSeriesFilter model.TransactionSeriesFilter
	transactionSeries       model.TransactionSeries

	instanceFilter model.InstanceFilter
	instances      []model.ServiceInstance

	errorFilter     model.ErrorFilter
	errorClasses    []model.ErrorClass
	exceptionGroups []model.ExceptionGroup

	backendFilter model.BackendFilter
	backends      []model.Backend
	backendDetail model.BackendDetail

	releaseFilter model.ReleaseFilter
	releases      []model.Release

	err error
}

func (f *fakeStore) TierNodes(_ context.Context, filter model.TierNodesFilter) (map[string]model.TierNodes, error) {
	f.tierFilter = filter
	return f.tiers, f.err
}

func (f *fakeStore) EdgeRED(_ context.Context, filter model.EdgeREDFilter) (model.REDSeries, error) {
	f.edgeFilter = filter
	return f.series, f.err
}

func (f *fakeStore) Services(_ context.Context, filter model.ServiceFilter) ([]model.ServiceSummary, error) {
	f.serviceFilter = filter
	return f.services, f.err
}

func (f *fakeStore) ServiceTrends(_ context.Context, filter model.ServiceTrendFilter) ([]model.ServiceTrend, error) {
	f.trendFilter = filter
	return f.trends, f.err
}

// HeapFloors makes the fake a heapReader, the optional reader of the memory route.
func (f *fakeStore) HeapFloors(_ context.Context, filter model.HeapFilter) ([]model.HeapSeries, error) {
	f.heapFilter = filter
	return f.heap, f.err
}

func (f *fakeStore) Service(_ context.Context, name string, filter model.ServiceFilter) (model.ServiceDetail, error) {
	f.requestedName, f.serviceFilter = name, filter
	return f.detail, f.err
}

// DatabaseNames makes the fake a databaseNamer, the optional reader of the
// names an application's map labels its databases with.
func (f *fakeStore) DatabaseNames(_ context.Context, filter model.DatabaseNamesFilter) (map[string][]string, error) {
	f.databaseNamesFilter = filter
	return f.databaseNames, f.databaseNamesErr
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

func (f *fakeStore) LinkedFrom(_ context.Context, _ model.TraceID, window model.TimeRange) ([]model.LinkedSpan, error) {
	f.linkedWindow = window
	return f.linkedFrom, f.linkedFromErr
}

func (f *fakeStore) RED(_ context.Context, filter model.REDFilter) (model.REDSeries, error) {
	f.redFilter = filter
	return f.series, f.err
}

func (f *fakeStore) Transactions(_ context.Context, filter model.TransactionFilter) ([]model.BusinessTransaction, error) {
	f.transactionFilter = filter
	return f.transactions, f.err
}

func (f *fakeStore) TransactionDetail(_ context.Context, filter model.TransactionDetailFilter) (model.TransactionDetail, error) {
	f.transactionDetailFilter = filter
	return f.transactionDetail, f.err
}

func (f *fakeStore) SlowTraces(_ context.Context, filter model.TransactionDetailFilter) ([]model.Trace, error) {
	f.slowTracesFilter = filter
	return f.slowTraces, f.err
}

func (f *fakeStore) TransactionSeries(_ context.Context, filter model.TransactionSeriesFilter) (model.TransactionSeries, error) {
	f.transactionSeriesFilter = filter
	return f.transactionSeries, f.err
}

func (f *fakeStore) Errors(_ context.Context, filter model.ErrorFilter) ([]model.ErrorClass, error) {
	f.errorFilter = filter
	return f.errorClasses, f.err
}

func (f *fakeStore) Exceptions(_ context.Context, filter model.ErrorFilter) ([]model.ExceptionGroup, error) {
	f.errorFilter = filter
	return f.exceptionGroups, f.err
}

func (f *fakeStore) Instances(_ context.Context, filter model.InstanceFilter) ([]model.ServiceInstance, error) {
	f.instanceFilter = filter
	return f.instances, f.err
}

func (f *fakeStore) Backends(_ context.Context, filter model.BackendFilter) ([]model.Backend, error) {
	f.backendFilter = filter
	return f.backends, f.err
}

func (f *fakeStore) BackendDetail(_ context.Context, filter model.BackendFilter) (model.BackendDetail, error) {
	f.backendFilter = filter
	return f.backendDetail, f.err
}

func (f *fakeStore) RequestSummary(_ context.Context, filter model.RequestFilter) (model.RequestSummary, error) {
	f.requestFilter = filter
	return f.requestSummary, f.err
}

func (f *fakeStore) Requests(_ context.Context, filter model.RequestFilter) ([]model.RequestSample, error) {
	f.requestFilter = filter
	return f.requests, f.err
}

func (f *fakeStore) Releases(_ context.Context, filter model.ReleaseFilter) ([]model.Release, error) {
	f.releaseFilter = filter
	return f.releases, f.err
}

func (f *fakeStore) CacheWriters(_ context.Context, _ model.CacheWriterFilter) ([]model.CacheWriter, error) {
	return f.cacheWriters, f.err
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

// The consumers of what a trace published are in traces of their own, found
// from the trace's start to an hour past its end.
func TestTrace_CarriesTheSpansThatLinkToIt(t *testing.T) {
	const hexID = "4bf92f3577b34da6a3ce929d0e0e4736"
	start := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{
		trace: model.Trace{
			TraceSummary: model.TraceSummary{Start: start, End: start.Add(time.Second)},
			Spans:        []model.TraceSpan{{Operation: "orders publish"}},
		},
		linkedFrom: []model.LinkedSpan{{
			TraceID: model.TraceID{7}, SpanID: model.SpanID{7}, Target: model.SpanID{1},
			Service: "billing", Operation: "orders process",
		}},
	}

	rec := get(t, newServer(t, store), "/api/v1/traces/"+hexID)
	assertStatus(t, rec, http.StatusOK)

	if want := (model.TimeRange{From: start, To: start.Add(time.Second + model.LinkedFromWindow)}); store.linkedWindow != want {
		t.Errorf("searched %v..%v, want %v..%v", store.linkedWindow.From, store.linkedWindow.To, want.From, want.To)
	}
	var got model.Trace
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.LinkedFrom) != 1 || got.LinkedFrom[0].Operation != "orders process" {
		t.Fatalf("linked_from = %+v, want the consumer", got.LinkedFrom)
	}
	if got.LinkedFrom[0].Target != (model.SpanID{1}) || got.LinkedFromUnavailable {
		t.Errorf("linked = %+v, unavailable = %v", got.LinkedFrom[0], got.LinkedFromUnavailable)
	}
}

// A failed search for consumers must not cost the reader the trace, and must
// not read as "nothing links here" either.
func TestTrace_AFailedLinkSearchStillServesTheTrace(t *testing.T) {
	store := &fakeStore{
		trace:         model.Trace{Spans: []model.TraceSpan{{Operation: "orders publish"}}},
		linkedFromErr: errors.New("clickhouse: timeout"),
	}

	rec := get(t, newServer(t, store), "/api/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736")
	assertStatus(t, rec, http.StatusOK)

	body := rec.Body.String()
	if !contains(body, `"linked_from":[]`) || !contains(body, `"linked_from_unavailable":true`) {
		t.Errorf("want an empty list marked unavailable: %s", body)
	}
}

func TestTrace_MalformedIDIs400(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/traces/not-a-trace"), http.StatusBadRequest)
}

func TestTrace_UnknownIDIs404(t *testing.T) {
	store := &fakeStore{err: fmt.Errorf("trace: %w", model.ErrNotFound)}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736"), http.StatusNotFound)
}

func TestRED_WithoutAServiceIsEveryServiceAtOnce(t *testing.T) {
	store := &fakeStore{}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/metrics/red"), http.StatusOK)

	if store.redFilter.Service != "" {
		t.Errorf("Service = %q, want empty — no service named is all of them", store.redFilter.Service)
	}
}

// A list of services is one application's tiers summed: the line under the
// application's own numbers, which are the same sum.
func TestRED_AListOfServicesIsThoseServicesSummed(t *testing.T) {
	store := &fakeStore{}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/metrics/red?services=checkout,cart"), http.StatusOK)

	if store.redFilter.Service != "" {
		t.Errorf("Service = %q, want empty", store.redFilter.Service)
	}
	if got := store.redFilter.AllowedServices; len(got) != 2 || got[0] != "checkout" || got[1] != "cart" {
		t.Errorf("AllowedServices = %v, want [checkout cart]", got)
	}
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

// Left to reach the database these were a 500: a client's mistake counted as
// the server's, on the error rate and in the log.
func TestAnAddressThatIsNotTextIsABadRequest(t *testing.T) {
	for _, target := range []string{"/api/v1/services?env=%00", "/api/v1/services?env=%ff", "/api/v1/services/%00", "/api/v1/services?env=%zz"} {
		rec := httptest.NewRecorder()
		newServer(t, &fakeStore{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", target, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	newServer(t, &fakeStore{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/services?env=%D0%B8%26x", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("a name in another alphabet: status = %d, want 200", rec.Code)
	}
	log := &fakeChangeLog{}
	assertStatus(t, post(t, newServerWithChanges(t, log), "/api/v1/ingest/changes", `{"service":"a\u0000b"}`), http.StatusBadRequest)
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

func TestCORS_WildcardEchoesAnyOrigin(t *testing.T) {
	srv, err := api.NewServer(api.Options{
		Store:       &fakeStore{},
		Logger:      slog.New(slog.DiscardHandler),
		CORSOrigins: []string{"*"},
		Version:     "test",
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// The address the console is published on is not known when the allow-list
	// is written, so an origin nobody listed still has to be answered.
	for _, origin := range []string{"http://192.0.2.15:8081", "https://sirius.example:9000"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/services", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
			t.Errorf("Allow-Origin = %q for %s, want the origin echoed back", got, origin)
		}
		if got := rec.Header().Get("Vary"); !strings.Contains(got, "Origin") {
			t.Errorf("Vary = %q, want it to include Origin", got)
		}
		// With credentials, any page a signed-in person opens could read
		// SIRIUS as them.
		if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
			t.Errorf("Allow-Credentials = %q for an origin nobody named, want none", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
	}

	// A request with no Origin is not a browser request, and gets no header.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/services", nil))
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Allow-Origin = %q without an Origin header, want none", got)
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

// --- root cause analysis ----------------------------------------------------

type fakeAnalyzer struct {
	request model.RCARequest
	result  model.RCAResult
	err     error
}

func (f *fakeAnalyzer) Analyze(_ context.Context, req model.RCARequest) (model.RCAResult, error) {
	f.request = req
	return f.result, f.err
}

func newServerWithRCA(t *testing.T, analyzer api.Analyzer) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{},
		RCA:     analyzer,
		Logger:  slog.New(slog.DiscardHandler),
		Version: "test",
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func post(t *testing.T, h http.Handler, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRCA_PassesTheRequestThrough(t *testing.T) {
	analyzer := &fakeAnalyzer{result: model.RCAResult{Narrative: "payment did it"}}
	body := `{"service":"checkout","operation":"POST /checkout","metric":"error_rate",
		"from":"2026-08-30T11:00:00Z","to":"2026-08-30T12:00:00Z","env":"production",
		"max_hops":2,"max_causes":4,"step_seconds":300}`

	rec := post(t, newServerWithRCA(t, analyzer), "/api/v1/rca", body)
	assertStatus(t, rec, http.StatusOK)

	got := analyzer.request
	if got.Symptom.Service != "checkout" || got.Symptom.Operation != "POST /checkout" {
		t.Errorf("symptom = %+v", got.Symptom)
	}
	if got.Symptom.Metric != model.MetricErrorRate {
		t.Errorf("metric = %q, want error_rate", got.Symptom.Metric)
	}
	if got.Range.Duration() != time.Hour {
		t.Errorf("range = %v, want an hour", got.Range.Duration())
	}
	if got.Environment != "production" || got.MaxHops != 2 || got.MaxCauses != 4 {
		t.Errorf("request = %+v", got)
	}
	if got.Step != 5*time.Minute {
		t.Errorf("step = %v, want 5m", got.Step)
	}
	if decode[model.RCAResult](t, rec).Narrative != "payment did it" {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestRCA_AcceptsAQueryStringWithNoBody(t *testing.T) {
	// During an incident the fastest thing anyone can type is a curl without a
	// body, and the endpoint should not make that harder than it has to be.
	analyzer := &fakeAnalyzer{}
	rec := post(t, newServerWithRCA(t, analyzer), "/api/v1/rca?service=checkout&metric=latency_p50", "")
	assertStatus(t, rec, http.StatusOK)

	if analyzer.request.Symptom.Service != "checkout" {
		t.Errorf("service = %q", analyzer.request.Symptom.Service)
	}
	if analyzer.request.Symptom.Metric != model.MetricLatencyP50 {
		t.Errorf("metric = %q", analyzer.request.Symptom.Metric)
	}
	// The window defaults the same way every other endpoint's does.
	if analyzer.request.Range.To != now {
		t.Errorf("range ends at %s, want %s", analyzer.request.Range.To, now)
	}
}

func TestRCA_DefaultsTheMetricToP99Latency(t *testing.T) {
	analyzer := &fakeAnalyzer{}
	rec := post(t, newServerWithRCA(t, analyzer), "/api/v1/rca", `{"service":"checkout"}`)
	assertStatus(t, rec, http.StatusOK)

	if analyzer.request.Symptom.Metric != model.MetricLatencyP99 {
		t.Errorf("metric = %q, want latency_p99", analyzer.request.Symptom.Metric)
	}
}

func TestRCA_RejectsWhatItCannotAnswer(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"no service", `{"metric":"latency_p99"}`},
		{"unknown metric", `{"service":"checkout","metric":"saturation"}`},
		// A misspelled field would otherwise be answered about the wrong thing.
		{"unknown field", `{"service":"checkout","metrics":"latency_p99"}`},
		{"malformed json", `{"service":`},
		{"inverted window", `{"service":"checkout","from":"2026-08-30T12:00:00Z","to":"2026-08-30T11:00:00Z"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := post(t, newServerWithRCA(t, &fakeAnalyzer{}), "/api/v1/rca", c.body)
			assertStatus(t, rec, http.StatusBadRequest)
		})
	}
}

func TestRCA_WithoutTelemetryIsAnAnswerNotA404(t *testing.T) {
	analyzer := &fakeAnalyzer{err: fmt.Errorf("%w: checkout has no data", model.ErrNotFound)}
	rec := post(t, newServerWithRCA(t, analyzer), "/api/v1/rca", `{"service":"checkout"}`)
	assertStatus(t, rec, http.StatusOK)
	var result model.RCAResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if result.Status != model.RCAInsufficient || result.Symptom.Service != "checkout" {
		t.Errorf("result = %+v, want an insufficient answer about checkout", result)
	}
}

func TestRCA_WithoutAnAnalyzerSaysSo(t *testing.T) {
	// The API serves the span store even when the control plane is down. The
	// endpoint has to say it is unavailable rather than pretend it found
	// nothing.
	rec := post(t, newServer(t, &fakeStore{}), "/api/v1/rca", `{"service":"checkout"}`)
	assertStatus(t, rec, http.StatusServiceUnavailable)

	body := decode[struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}](t, rec)
	if body.Error.Code != "unavailable" {
		t.Errorf("code = %q, want unavailable", body.Error.Code)
	}
}

func TestRCA_RejectsAGet(t *testing.T) {
	rec := get(t, newServerWithRCA(t, &fakeAnalyzer{}), "/api/v1/rca?service=checkout")
	assertStatus(t, rec, http.StatusMethodNotAllowed)
}

// --- change intelligence ----------------------------------------------------

type fakeChangeLog struct {
	filter   model.ChangeFilter
	inserted model.ChangeEvent
	changes  []model.ChangeEvent
	err      error
}

func (f *fakeChangeLog) Changes(_ context.Context, filter model.ChangeFilter) ([]model.ChangeEvent, error) {
	f.filter = filter
	return f.changes, f.err
}

func (f *fakeChangeLog) Insert(_ context.Context, event model.ChangeEvent) (model.ChangeEvent, error) {
	f.inserted = event
	if f.err != nil {
		return model.ChangeEvent{}, f.err
	}
	event.ID = 42
	event.CreatedAt = now
	return event, nil
}

func newServerWithChanges(t *testing.T, log api.ChangeLog) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{},
		Changes: log,
		Logger:  slog.New(slog.DiscardHandler),
		Version: "test",
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestChanges_ReturnsTheTimeline(t *testing.T) {
	log := &fakeChangeLog{changes: []model.ChangeEvent{
		{ID: 7, Kind: "deploy", Service: "payment", Version: "v2.4.1", OccurredAt: now},
	}}

	rec := get(t, newServerWithChanges(t, log), "/api/v1/changes?service=payment&kind=deploy,rollback&env=production&limit=10")
	assertStatus(t, rec, http.StatusOK)

	body := decode[struct {
		Range   model.TimeRange     `json:"range"`
		Changes []model.ChangeEvent `json:"changes"`
	}](t, rec)
	if len(body.Changes) != 1 || body.Changes[0].Version != "v2.4.1" {
		t.Fatalf("changes = %+v", body.Changes)
	}
	if len(log.filter.Services) != 1 || log.filter.Services[0] != "payment" {
		t.Errorf("services filter = %v", log.filter.Services)
	}
	if len(log.filter.Kinds) != 2 {
		t.Errorf("kinds filter = %v", log.filter.Kinds)
	}
	if log.filter.Environment != "production" || log.filter.Limit != 10 {
		t.Errorf("filter = %+v", log.filter)
	}
	if log.filter.Range.To != now {
		t.Errorf("window ends at %s, want %s", log.filter.Range.To, now)
	}
}

func TestChanges_RejectsAKindThatCouldNeverMatch(t *testing.T) {
	rec := get(t, newServerWithChanges(t, &fakeChangeLog{}), "/api/v1/changes?kind=redeploy")
	assertStatus(t, rec, http.StatusBadRequest)
}

func TestChanges_WithoutAControlPlaneSaysSo(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/changes")
	assertStatus(t, rec, http.StatusServiceUnavailable)
}

func TestIngestChange_RefusesALinkThatIsNotAWebAddress(t *testing.T) {
	for _, link := range []string{"javascript:alert(document.cookie)", "data:text/html,x", "//evil.example", "/relative"} {
		log := &fakeChangeLog{}
		rec := post(t, newServerWithChanges(t, log), "/api/v1/ingest/changes",
			`{"service":"checkout","links":{"pr":"`+link+`"}}`)
		assertStatus(t, rec, http.StatusBadRequest)
		if log.inserted.Service != "" {
			t.Errorf("%s was stored", link)
		}
	}
}

func TestIngestChange_StoresWhatThePipelineSent(t *testing.T) {
	log := &fakeChangeLog{}
	body := `{"kind":"deploy","service":"payment","env":"production","version":"v2.4.1",
		"previous_version":"v2.4.0","author":"release-bot","commit_sha":"abc123",
		"links":{"pr":"https://example/1"},"occurred_at":"2026-08-30T11:59:37Z"}`

	rec := post(t, newServerWithChanges(t, log), "/api/v1/ingest/changes", body)
	assertStatus(t, rec, http.StatusCreated)

	if log.inserted.Service != "payment" || log.inserted.Version != "v2.4.1" {
		t.Errorf("inserted = %+v", log.inserted)
	}
	if want := time.Date(2026, 8, 30, 11, 59, 37, 0, time.UTC); !log.inserted.OccurredAt.Equal(want) {
		t.Errorf("occurred_at = %s, want %s", log.inserted.OccurredAt, want)
	}
	if log.inserted.Links["pr"] != "https://example/1" {
		t.Errorf("links = %v", log.inserted.Links)
	}
	if stored := decode[model.ChangeEvent](t, rec); stored.ID != 42 {
		t.Errorf("stored id = %d, want the one the store assigned", stored.ID)
	}
}

func TestIngestChange_DefaultsWhatAPipelineWillNotSend(t *testing.T) {
	// A deploy job posts the service and the version. Everything else it can
	// leave out, and "now" is the honest reading of a missing timestamp.
	log := &fakeChangeLog{}

	rec := post(t, newServerWithChanges(t, log), "/api/v1/ingest/changes", `{"service":"payment"}`)
	assertStatus(t, rec, http.StatusCreated)

	if log.inserted.Kind != model.ChangeDeploy {
		t.Errorf("kind = %q, want deploy", log.inserted.Kind)
	}
	if !log.inserted.OccurredAt.Equal(now) {
		t.Errorf("occurred_at = %s, want the server clock %s", log.inserted.OccurredAt, now)
	}
}

func TestIngestChange_RejectsWhatCannotBeStored(t *testing.T) {
	cases := []struct{ name, body string }{
		{"no service", `{"kind":"deploy"}`},
		{"blank service", `{"service":"   "}`},
		{"unknown kind", `{"service":"payment","kind":"redeploy"}`},
		{"bad timestamp", `{"service":"payment","occurred_at":"yesterday"}`},
		{"unknown field", `{"service":"payment","versions":"v1"}`},
		{"empty body", ``},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := post(t, newServerWithChanges(t, &fakeChangeLog{}), "/api/v1/ingest/changes", c.body)
			assertStatus(t, rec, http.StatusBadRequest)
		})
	}
}

func TestIngestChange_WithoutAControlPlaneSaysSo(t *testing.T) {
	rec := post(t, newServer(t, &fakeStore{}), "/api/v1/ingest/changes", `{"service":"payment"}`)
	assertStatus(t, rec, http.StatusServiceUnavailable)
}

func TestTransactions_PassesTheWindowAndScope(t *testing.T) {
	store := &fakeStore{transactions: []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /checkout", RED: model.RED{Calls: 12}},
	}}

	rec := get(t, newServer(t, store), "/api/v1/transactions?range=1h&env=production&service=checkout&limit=5")
	assertStatus(t, rec, http.StatusOK)

	if store.transactionFilter.Environment != "production" || store.transactionFilter.Service != "checkout" {
		t.Errorf("filter = %+v", store.transactionFilter)
	}
	if store.transactionFilter.Limit != 5 {
		t.Errorf("Limit = %d, want 5", store.transactionFilter.Limit)
	}
	if !strings.Contains(rec.Body.String(), `"transactions"`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestTransactionDetail_NeedsBothHalvesOfTheName(t *testing.T) {
	// Two services can both have a `GET /health`, so a transaction is named by
	// its entry point and its operation together. Half a name would take the
	// breakdown of whichever one the query happened to match.
	server := newServer(t, &fakeStore{})
	assertStatus(t, get(t, server, "/api/v1/transactions/detail?service=checkout"), http.StatusBadRequest)
	assertStatus(t, get(t, server, "/api/v1/transactions/detail?name=POST+/checkout"), http.StatusBadRequest)
}

func TestTransactionDetail_PassesTheSampleThrough(t *testing.T) {
	store := &fakeStore{transactionDetail: model.TransactionDetail{
		Service: "checkout", Name: "POST /checkout", Sampled: 200,
	}}

	rec := get(t, newServer(t, store),
		"/api/v1/transactions/detail?service=checkout&name=POST+/checkout&env=production&sample=50")
	assertStatus(t, rec, http.StatusOK)

	filter := store.transactionDetailFilter
	if filter.Service != "checkout" || filter.Name != "POST /checkout" || filter.Environment != "production" {
		t.Errorf("filter = %+v", filter)
	}
	if filter.Sample != 50 {
		t.Errorf("sample = %d, want 50", filter.Sample)
	}
	// The sample size is part of the answer: a breakdown over two hundred
	// traces is a different claim from one over two.
	if !strings.Contains(rec.Body.String(), `"sampled":200`) {
		t.Errorf("body does not say how much was read: %s", rec.Body.String())
	}
}

func TestBackends_ScopesTheCallerAndPassesTheWindow(t *testing.T) {
	store := &fakeStore{backends: []model.Backend{
		{Name: "orders-db", Technology: "postgresql", RED: model.RED{Calls: 40_000}, TotalNs: 900},
	}}

	rec := get(t, newServer(t, store), "/api/v1/backends?range=1h&env=production&limit=10")
	assertStatus(t, rec, http.StatusOK)

	if store.backendFilter.Environment != "production" || store.backendFilter.Limit != 10 {
		t.Errorf("filter = %+v", store.backendFilter)
	}
	if !strings.Contains(rec.Body.String(), `"orders-db"`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestBackend_SaysNotFoundRatherThanShowingAnEmptyPanel(t *testing.T) {
	// Nothing called it in this window, or the name belongs to a service that
	// has a page of its own. An empty panel looks like a broken one.
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/backends/orders-db?range=1h")
	assertStatus(t, rec, http.StatusNotFound)
}

func TestBackend_CarriesTheStatementsAndWhereTheyStart(t *testing.T) {
	store := &fakeStore{backendDetail: model.BackendDetail{
		Backend:        model.Backend{Name: "orders-db", RED: model.RED{Calls: 10}},
		StatementsFrom: time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC),
		Statements: []model.BackendStatement{
			{Statement: "SELECT * FROM orders WHERE id = ?", Calls: 10, TotalNs: 100},
		},
	}}

	rec := get(t, newServer(t, store), "/api/v1/backends/orders-db?range=30d")
	assertStatus(t, rec, http.StatusOK)

	body := rec.Body.String()
	// A month-long window over a week of spans is honest only if it says where
	// the statements actually start.
	if !strings.Contains(body, "statements_from") {
		t.Errorf("the statements do not say how far back they go: %s", body)
	}
	if !strings.Contains(body, "WHERE id = ?") {
		t.Errorf("body = %s", body)
	}
}

func TestErrors_GroupsFailuresAndPassesTheScope(t *testing.T) {
	store := &fakeStore{errorClasses: []model.ErrorClass{
		{Service: "checkout", Operation: "POST /checkout", Type: "TimeoutError",
			Message: "orders-db timed out", Occurrences: 412},
	}}

	rec := get(t, newServer(t, store), "/api/v1/errors?range=1h&service=checkout&limit=10")
	assertStatus(t, rec, http.StatusOK)

	if store.errorFilter.Service != "checkout" || store.errorFilter.Limit != 10 {
		t.Errorf("filter = %+v", store.errorFilter)
	}
	// The type and the message are the answer: an error rate is the question.
	if body := rec.Body.String(); !strings.Contains(body, "TimeoutError") {
		t.Errorf("body = %s", body)
	}
}

// WRONGTYPE is a read of one type finding a key of another, so a write that
// stores the type the failing read needs is not a candidate and is not listed.
func TestCacheWriters_KeepOnlyWritesOfAnotherType(t *testing.T) {
	store := &fakeStore{cacheWriters: []model.CacheWriter{
		{Command: "SET", Operation: "POST /checkout", Type: "string", Calls: 3999},
		{Command: "HSET", Operation: "GET /products/<int:pid>", Type: "hash", Calls: 12},
	}}

	rec := get(t, newServer(t, store), "/api/v1/errors/cache-writers?range=1h&service=orders&read=HGETALL")
	assertStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Writers  []model.CacheWriter `json:"writers"`
		ReadType string              `json:"read_type"`
	}](t, rec)
	if got.ReadType != "hash" || len(got.Writers) != 1 || got.Writers[0].Command != "SET" {
		t.Fatalf("got %+v, want only the string write against a hash read", got)
	}

	// An unknown read keeps every write: nothing is ruled out without a fact.
	rec = get(t, newServer(t, store), "/api/v1/errors/cache-writers?range=1h&service=orders&read=EVAL")
	if got := decode[struct {
		Writers []model.CacheWriter `json:"writers"`
	}](t, rec); len(got.Writers) != 2 {
		t.Fatalf("writers = %+v, want both when the read's type is unknown", got.Writers)
	}
}

func TestServiceInstances_AreReachedThroughTheirService(t *testing.T) {
	store := &fakeStore{instances: []model.ServiceInstance{
		{ID: "checkout-7d9f", Version: "v2.4.1", RED: model.RED{Calls: 900, Errors: 90}},
	}}

	rec := get(t, newServer(t, store), "/api/v1/services/checkout/instances?range=1h&env=production")
	assertStatus(t, rec, http.StatusOK)

	if store.instanceFilter.Service != "checkout" || store.instanceFilter.Environment != "production" {
		t.Errorf("filter = %+v", store.instanceFilter)
	}
	if !strings.Contains(rec.Body.String(), "checkout-7d9f") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func releaseWith(version string, calls, errors uint64) model.Release {
	return model.Release{Version: version, Operations: []model.ReleaseOperation{{
		Name: "POST /checkout",
		RED:  model.RED{Calls: calls, Errors: errors, ErrorRate: model.ErrorRatio(errors, calls)},
	}}}
}

func TestServiceReleases_CompareTheNewestWithTheOneBefore(t *testing.T) {
	store := &fakeStore{releases: []model.Release{
		releaseWith("v2", 500, 50),
		releaseWith("v1", 500, 0),
	}}

	rec := get(t, newServer(t, store), "/api/v1/services/checkout/releases?range=24h&env=production")
	assertStatus(t, rec, http.StatusOK)

	if store.releaseFilter.Service != "checkout" || store.releaseFilter.Environment != "production" {
		t.Errorf("filter = %+v", store.releaseFilter)
	}
	body := rec.Body.String()
	for _, want := range []string{`"base":"v1"`, `"target":"v2"`, `"verdict":"regressed"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body is missing %s: %s", want, body)
		}
	}
}

func TestServiceReleases_NamedVersions(t *testing.T) {
	store := &fakeStore{releases: []model.Release{releaseWith("v3", 500, 0), releaseWith("v2", 500, 50), releaseWith("v1", 500, 0)}}
	h := newServer(t, store)

	rec := get(t, h, "/api/v1/services/checkout/releases?range=24h&base=v2&target=v3")
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"verdict":"improved"`) {
		t.Errorf("v2 → v3 should read as improved: %s", rec.Body.String())
	}

	assertStatus(t, get(t, h, "/api/v1/services/checkout/releases?range=24h&base=v2"), http.StatusBadRequest)
	assertStatus(t, get(t, h, "/api/v1/services/checkout/releases?range=24h&base=v2&target=v9"), http.StatusNotFound)
}

func TestServiceReleases_OneBuildHasNothingToCompare(t *testing.T) {
	store := &fakeStore{releases: []model.Release{releaseWith("v1", 500, 0)}}
	rec := get(t, newServer(t, store), "/api/v1/services/checkout/releases?range=24h")
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"comparison":null`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestTransactionSeries_NeedsBothHalvesOfTheName(t *testing.T) {
	server := newServer(t, &fakeStore{})
	assertStatus(t, get(t, server, "/api/v1/transactions/series?service=checkout"), http.StatusBadRequest)
	assertStatus(t, get(t, server, "/api/v1/transactions/series?name=POST+/checkout"), http.StatusBadRequest)
}

func TestTransactionSeries_PassesTheFilterAndNeverAnswersNull(t *testing.T) {
	store := &fakeStore{}
	rec := get(t, newServer(t, store),
		"/api/v1/transactions/series?service=checkout&name=POST+/checkout&env=production&step=5m")
	assertStatus(t, rec, http.StatusOK)

	filter := store.transactionSeriesFilter
	if filter.Service != "checkout" || filter.Name != "POST /checkout" ||
		filter.Environment != "production" || filter.Step != 5*time.Minute {
		t.Errorf("filter = %+v", filter)
	}
	// An empty window is an empty array: a chart handed null has to guess.
	if !strings.Contains(rec.Body.String(), `"points":[]`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestTransactions_PassesTheNameThrough(t *testing.T) {
	store := &fakeStore{}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/transactions?service=checkout&name=POST+/checkout"), http.StatusOK)
	if store.transactionFilter.Name != "POST /checkout" {
		t.Errorf("name = %q", store.transactionFilter.Name)
	}
}

func TestTransactionDetail_AnswersEmptyListsRatherThanNull(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/transactions/detail?service=checkout&name=POST+/checkout")
	assertStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, `"flow":[]`) || !strings.Contains(body, `"errors":[]`) {
		t.Errorf("body = %s", body)
	}
}
