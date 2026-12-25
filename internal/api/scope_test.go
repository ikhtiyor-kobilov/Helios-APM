package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// scopedSession returns a viewer restricted to the named services.
func (h *authHarness) scopedSession(t *testing.T, email string, services ...string) (string, string) {
	t.Helper()
	return h.scopedSessionAs(t, email, auth.RoleViewer, services...)
}

// scopedEditor is a scoped account that may write rules and objectives.
func (h *authHarness) scopedEditor(t *testing.T, email string, services ...string) (string, string) {
	t.Helper()
	return h.scopedSessionAs(t, email, auth.RoleEditor, services...)
}

func (h *authHarness) scopedSessionAs(t *testing.T, email string, role auth.Role, services ...string) (string, string) {
	t.Helper()
	ctx := context.Background()

	owner := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}
	user, err := h.auth.CreateUser(ctx, owner, email, email, role, "a fine passphrase")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	mode := auth.ScopeModeTeams
	if _, err := h.dir.UpdateUser(ctx, user.ID, auth.UserPatch{ScopeMode: &mode}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	h.dir.mu.Lock()
	h.dir.services[user.ID] = services
	h.dir.mu.Unlock()

	res, err := h.auth.Login(ctx, email, "a fine passphrase", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := res.Principal.AllowedServices(); len(got) != len(services) {
		t.Fatalf("the session is not scoped: %v", got)
	}
	return res.Token, res.CSRFToken
}

func TestScope_FilterReachesTheStore(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout", "payment")

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	// The filtering is the store's job; what this asserts is that the handler
	// actually passed the scope down instead of answering from the full set.
	if got := h.testStore.serviceFilter.AllowedServices; len(got) != 2 {
		t.Fatalf("AllowedServices reached the store as %v", got)
	}
}

func TestScope_UnscopedUserSendsNoPredicate(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	if h.testStore.serviceFilter.AllowedServices != nil {
		t.Fatalf("an unscoped caller must add no predicate, got %v", h.testStore.serviceFilter.AllowedServices)
	}
}

func TestScope_AdminIsNeverScoped(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	ctx := context.Background()

	owner := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}
	user, err := h.auth.CreateUser(ctx, owner, "admin@example.com", "Admin", auth.RoleAdmin, "a fine passphrase")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	mode := auth.ScopeModeTeams
	if _, err := h.dir.UpdateUser(ctx, user.ID, auth.UserPatch{ScopeMode: &mode}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	h.dir.mu.Lock()
	h.dir.services[user.ID] = []string{"checkout"}
	h.dir.mu.Unlock()

	res, _ := h.auth.Login(ctx, "admin@example.com", "a fine passphrase", "", "")
	request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(res.Token, res.CSRFToken))

	// An instance operator who cannot see a service cannot debug it.
	if h.testStore.serviceFilter.AllowedServices != nil {
		t.Fatalf("an admin was scoped to %v", h.testStore.serviceFilter.AllowedServices)
	}
}

func TestScope_NamedServiceOutsideTheScopeIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	for _, target := range []string{
		"/api/v1/services/payment",
		"/api/v1/traces?service=payment",
		"/api/v1/metrics/red?service=payment",
		"/api/v1/metrics/red?services=checkout,payment",
	} {
		rec := request(t, h.handler, http.MethodGet, target, "", withSession(token, csrf))
		// 404 rather than 403: telling somebody a service exists but is not
		// theirs is telling them it exists.
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, rec.Code)
		}
	}

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/services/checkout", "",
		withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Errorf("a service inside the scope = %d, want 200", rec.Code)
	}
}

func TestScope_RCAOutsideTheScopeIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/rca",
		`{"service":"payment","metric":"latency_p99"}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d; RCA walks outward from the symptom, so an out-of-scope one hands over a neighbourhood", rec.Code)
	}
}

func TestScope_TraceKeepsOnlyThePermittedSpans(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	h.testStore.trace = model.Trace{
		TraceSummary: model.TraceSummary{
			TraceID: model.TraceID{1}, SpanCount: 3, ErrorCount: 1,
			Services: []string{"checkout", "payment", "auth"},
		},
		Spans: []model.TraceSpan{
			{SpanID: model.SpanID{1}, Service: "checkout", Operation: "POST /checkout", Status: "ok"},
			{SpanID: model.SpanID{2}, Service: "payment", Operation: "POST /charge", Status: "error"},
			{SpanID: model.SpanID{3}, Service: "auth", Operation: "GET /verify", Status: "ok"},
		},
	}
	h.testStore.linkedFrom = []model.LinkedSpan{
		{TraceID: model.TraceID{7}, SpanID: model.SpanID{7}, Service: "checkout", Operation: "orders process"},
		{TraceID: model.TraceID{8}, SpanID: model.SpanID{8}, Service: "payment", Operation: "refunds process"},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/traces/01000000000000000000000000000000", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var got model.Trace
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Spans) != 1 || got.Spans[0].Service != "checkout" {
		t.Fatalf("spans = %+v; only the permitted service's spans may be returned", got.Spans)
	}
	if len(got.LinkedFrom) != 1 || got.LinkedFrom[0].Service != "checkout" {
		t.Errorf("linked from = %+v; a consumer on a service outside the scope must not be shown", got.LinkedFrom)
	}
	// The summary must describe the response, not the trace the caller was not
	// shown.
	if got.SpanCount != 1 || got.ErrorCount != 0 {
		t.Errorf("summary = %d spans / %d errors, want it recomputed from what is left", got.SpanCount, got.ErrorCount)
	}
	if strings.Contains(rec.Body.String(), "payment") {
		t.Errorf("the response names a service outside the scope: %s", rec.Body)
	}
}

func TestScope_TraceWhollyOutsideTheScopeIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	h.testStore.trace = model.Trace{
		TraceSummary: model.TraceSummary{TraceID: model.TraceID{2}, SpanCount: 1, Services: []string{"payment"}},
		Spans:        []model.TraceSpan{{SpanID: model.SpanID{9}, Service: "payment", Status: "ok"}},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/traces/02000000000000000000000000000000", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestScope_TopologyIsScoped(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout", "payment")

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/topology", "",
		withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	// The map is the one screen that names every service at once, so an
	// unscoped topology hands a scoped viewer the whole estate's inventory.
	if got := h.testStore.topologyFilter.AllowedServices; len(got) != 2 {
		t.Fatalf("AllowedServices reached the store as %v", got)
	}
}

func TestScope_TopologyIsUnscopedForAnUnscopedCaller(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	request(t, h.handler, http.MethodGet, "/api/v1/topology", "", withSession(token, csrf))
	if h.testStore.topologyFilter.AllowedServices != nil {
		t.Fatalf("an unscoped caller must add no predicate, got %v", h.testStore.topologyFilter.AllowedServices)
	}
}

func TestScope_ATransactionBreakdownNamesOnlyServicesInScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")
	h.testStore.transactionDetail = model.TransactionDetail{
		Service: "checkout", Name: "POST /checkout", Sampled: 10,
		Hotspots: []model.TransactionHotspot{
			{Service: "checkout", Operation: "POST /checkout", SelfNs: 100},
			{Service: "ledger", Operation: "POST /post", SelfNs: 400},
		},
		Snapshots: []model.TransactionSnapshot{
			{Services: []string{"checkout", "ledger"}, Reason: model.SnapshotSlowest},
		},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/transactions/detail?service=checkout&name=POST+/checkout", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	// The transaction is theirs; the name of the team whose service it spends
	// most of its time in is not. A row saying so would still be naming it.
	if body := rec.Body.String(); strings.Contains(body, "ledger") {
		t.Errorf("the breakdown names a service out of scope: %s", body)
	}
	if body := rec.Body.String(); !strings.Contains(body, "checkout") {
		t.Errorf("the breakdown lost the service the caller may see: %s", body)
	}
}

func TestScope_AnUnscopedCallerSeesTheWholeBreakdown(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	h.testStore.transactionDetail = model.TransactionDetail{
		Hotspots: []model.TransactionHotspot{{Service: "ledger", SelfNs: 400}},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/transactions/detail?service=checkout&name=POST+/checkout", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "ledger") {
		t.Errorf("an unrestricted caller lost a hotspot: %s", rec.Body.String())
	}
}

func TestScope_ATransactionFlowAndErrorsNameOnlyServicesInScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")
	h.testStore.transactionDetail = model.TransactionDetail{
		Service: "checkout", Name: "POST /checkout", Sampled: 10,
		Flow: []model.TransactionEdge{
			{From: "checkout", To: "postgresql", Backend: true, Calls: 40},
			{From: "checkout", To: "ledger", Calls: 10},
			{From: "ledger", To: "redis", Backend: true, Calls: 10},
		},
		Errors: []model.ErrorClass{
			{Service: "checkout", Operation: "POST /checkout", Occurrences: 3},
			{Service: "ledger", Operation: "POST /post", Occurrences: 9},
		},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/transactions/detail?service=checkout&name=POST+/checkout", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	// An edge into ledger names ledger, and an edge out of it says what
	// ledger does; an error in it is ledger's.
	if strings.Contains(body, "ledger") {
		t.Errorf("the flow names a service out of scope: %s", body)
	}
	// A backend is seen through its caller and carries no scope of its own.
	if !strings.Contains(body, "postgresql") {
		t.Errorf("the caller's own backend hop was dropped: %s", body)
	}
}

func TestScope_ATransactionSeriesIsTheEntryPointsToSee(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/transactions/series?service=ledger&name=POST+/post", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a series for a service out of scope = %d, want 404", rec.Code)
	}
}

// A trace usually starts at a gateway, and a team that owns a service behind it
// is shown the trace. The gateway's name and route are not part of what is theirs.
func TestScope_ATraceRootOutsideTheScopeIsNotNamed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, _ := h.scopedSession(t, "scoped@example.com", "payments")
	h.testStore.traces = []model.TraceSummary{
		{RootService: "gateway", RootOperation: "POST /checkout", Services: []string{"gateway", "payments"}},
		{RootService: "payments", RootOperation: "POST /charge", Services: []string{"payments"}},
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/traces", "", withSession(token, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, "gateway") || strings.Contains(body, "/checkout") {
		t.Errorf("the list names a service outside the scope: %s", body)
	} else if !strings.Contains(body, "POST /charge") {
		t.Errorf("a root inside the scope was dropped: %s", body)
	}
}

func TestScope_AnErrorDoesNotNameAnotherTeamsTransaction(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, _ := h.scopedSession(t, "scoped@example.com", "payments")
	h.testStore.errorClasses = []model.ErrorClass{
		{Service: "payments", Type: "Timeout", Transaction: &model.ErrorTransaction{Service: "gateway", Name: "POST /checkout"}},
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/errors", "", withSession(token, ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Timeout") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "gateway") {
		t.Errorf("the error names a service outside the scope: %s", rec.Body)
	}
}
