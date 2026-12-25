package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

func TestSettings_ReadAndWrite(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/settings", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("get = %d, body = %s", rec.Code, rec.Body)
	}
	// The defaults travel with the settings, so the console can say which
	// values were changed and put one back without a copy of its own.
	if !strings.Contains(rec.Body.String(), `"defaults":{"instance_name":"SIRIUS"`) {
		t.Fatalf("defaults missing: %s", rec.Body)
	}

	rec = request(t, h.handler, http.MethodPut, "/api/v1/admin/settings", `{
		"instance_name": "Acme production",
		"otlp_http_endpoint": "https://otlp.acme.example:4318",
		"otlp_grpc_endpoint": "otlp.acme.example:4317",
		"default_environment": "production",
		"retention": {"raw_days": 14, "rollup_days": 90}
	}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Settings  model.InstanceSettings `json:"settings"`
		AppliedTo []string               `json:"applied_to"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Settings.InstanceName != "Acme production" {
		t.Errorf("name = %q", body.Settings.InstanceName)
	}
	// The point of the endpoint: retention must reach storage, not just a row.
	if len(h.retention.applied) != 1 || h.retention.applied[0].RawDays != 14 {
		t.Fatalf("applied = %+v, want the new policy pushed into the TTLs", h.retention.applied)
	}
	if len(body.AppliedTo) == 0 {
		t.Error("the response must name what it changed rather than ask to be trusted")
	}
}

func TestSettings_RetentionIsOnlyAppliedWhenItChanges(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	body := `{"instance_name":"Renamed","retention":{"raw_days":7,"rollup_days":30}}`
	if rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings", body, withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("put = %d, body = %s", rec.Code, rec.Body)
	}
	if len(h.retention.applied) != 0 {
		t.Errorf("applied = %+v; renaming the instance must not rewrite every table's TTL", h.retention.applied)
	}
}

func TestSettings_RefusesValuesThatWouldProduceAnUnusableSnippet(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	for _, c := range []struct{ name, body string }{
		{"no name", `{"instance_name":"  ","retention":{"raw_days":7,"rollup_days":30}}`},
		{"endpoint without a scheme", `{"instance_name":"X","otlp_http_endpoint":"otlp.acme.example:4318","retention":{"raw_days":7,"rollup_days":30}}`},
		{"grpc endpoint with a scheme", `{"instance_name":"X","otlp_grpc_endpoint":"https://otlp.acme.example:4317","retention":{"raw_days":7,"rollup_days":30}}`},
		{"retention of zero days", `{"instance_name":"X","retention":{"raw_days":0,"rollup_days":30}}`},
		{"retention of a decade and a half", `{"instance_name":"X","retention":{"raw_days":7,"rollup_days":5000}}`},
		{"a language there is no catalogue for", `{"instance_name":"X","notification_language":"de","retention":{"raw_days":7,"rollup_days":30}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings", c.body, withSession(token, csrf))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestSettings_DataCollectorsReachTheRequestList(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings",
		`{"instance_name":"X","retention":{"raw_days":7,"rollup_days":30},"data_collectors":[" user.id ","tenant","user.id",""]}`,
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/requests?attr=tenant%3Dacme", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("requests = %d, body = %s", rec.Code, rec.Body)
	}
	f := h.testStore.requestFilter
	// Trimmed and deduplicated on the way in, so the list is the one saved.
	if len(f.Collect) != 2 || f.Collect[0] != "user.id" || f.Collect[1] != "tenant" {
		t.Errorf("collect = %q", f.Collect)
	}
	if f.Attributes["tenant"] != "acme" {
		t.Errorf("attributes = %v", f.Attributes)
	}
}

func TestSettings_RefusesADataCollectorThatIsNotAnAttributeKey(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings",
		`{"instance_name":"X","retention":{"raw_days":7,"rollup_days":30},"data_collectors":["user id'"]}`,
		withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
}

func TestSettings_StorageRefusingRetentionIsReported(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.retention.err = errors.New("clickhouse is unreachable")

	rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings",
		`{"instance_name":"X","retention":{"raw_days":30,"rollup_days":90}}`, withSession(token, csrf))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: an operator must not believe a retention that is not in force", rec.Code)
	}
}

func TestSettings_EditorIsRefused(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings",
		`{"instance_name":"X","retention":{"raw_days":7,"rollup_days":30}}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestRegistry_EnrichAndList(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/registry/checkout", `{
		"display_name":"Checkout","team":"Payments","tier":1,
		"repository_url":"https://git.example.com/checkout",
		"runbook_url":"https://runbooks.example.com/checkout"
	}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d, body = %s", rec.Code, rec.Body)
	}

	var entry model.ServiceRegistryEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entry); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if entry.Tier != 1 || entry.Team != "Payments" {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Environment != "production" {
		t.Errorf("environment = %q, want the default the schema uses", entry.Environment)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/registry", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Services []model.ServiceRegistryEntry `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Services) != 1 {
		t.Fatalf("services = %+v, want the one just described", list.Services)
	}
}

func TestRegistry_RefusesATierOutsideTheSchemasRange(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/registry/checkout", `{"tier":9}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestRegistry_IsScopedToWhatTheCallerMaySee(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "scoped@example.com", auth.RoleEditor)

	if _, err := h.registry.UpdateRegistryEntry(t.Context(), "checkout", "", model.RegistryPatch{}); err != nil {
		t.Fatalf("seed registry: %v", err)
	}
	if _, err := h.registry.UpdateRegistryEntry(t.Context(), "cart", "", model.RegistryPatch{}); err != nil {
		t.Fatalf("seed registry: %v", err)
	}

	user, err := h.dir.UserByEmail(t.Context(), "scoped@example.com")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	mode := auth.ScopeModeTeams
	if _, err := h.dir.UpdateUser(t.Context(), user.ID, auth.UserPatch{ScopeMode: &mode}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	team, err := h.dir.CreateTeam(t.Context(), "Cart", "")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if _, err := h.dir.SetTeamServices(t.Context(), team.ID, []auth.ServiceRef{{Name: "cart"}}); err != nil {
		t.Fatalf("SetTeamServices: %v", err)
	}
	if _, err := h.dir.SetTeamMembers(t.Context(), team.ID, []int64{user.ID}); err != nil {
		t.Fatalf("SetTeamMembers: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/registry", "", withSession(token, csrf))
	var list struct {
		Services []model.ServiceRegistryEntry `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Services) != 1 || list.Services[0].Service != "cart" {
		t.Fatalf("services = %+v, want only what this account's team may see", list.Services)
	}

	// And writing the one they cannot see is a 404, not a 403: naming it would
	// confirm that it exists.
	rec = request(t, h.handler, http.MethodPut, "/api/v1/registry/checkout", `{"team":"Theirs"}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

/*
 * The service lifecycle: retire, restore, purge.
 *
 * Retiring is reversible and an editor may do it. Purging is not and an editor
 * may not — these tests are as much about the second half of each sentence as
 * the first.
 */

func retire(t *testing.T, h *authHarness, token, csrf, name string) *httptest.ResponseRecorder {
	t.Helper()
	return request(t, h.handler, http.MethodDelete, "/api/v1/registry/"+name, "", withSession(token, csrf))
}

// seedRegistry puts a service in the registry the way telemetry would.
func seedRegistry(t *testing.T, h *authHarness, token, csrf, name string) {
	t.Helper()
	rec := request(t, h.handler, http.MethodPut, "/api/v1/registry/"+name,
		`{"team":"Payments"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("seed %s = %d, body = %s", name, rec.Code, rec.Body)
	}
}

func listRegistry(t *testing.T, h *authHarness, token, csrf, query string) []model.ServiceRegistryEntry {
	t.Helper()
	rec := request(t, h.handler, http.MethodGet, "/api/v1/registry"+query, "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Services []model.ServiceRegistryEntry `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return list.Services
}

func TestRegistry_RetireHidesTheServiceAndRestoreBringsItBack(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	seedRegistry(t, h, token, csrf, "checkout")

	rec := retire(t, h, token, csrf, "checkout")
	if rec.Code != http.StatusOK {
		t.Fatalf("retire = %d, body = %s", rec.Code, rec.Body)
	}
	var entry model.ServiceRegistryEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entry); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if entry.RetiredAt == nil {
		t.Fatal("the response does not say when the service was retired")
	}

	if services := listRegistry(t, h, token, csrf, ""); len(services) != 0 {
		t.Fatalf("a retired service is still listed: %+v", services)
	}
	// It is hidden, not gone: the screen that manages retirement has to be able
	// to see what it has retired.
	retired := listRegistry(t, h, token, csrf, "?include_retired=1")
	if len(retired) != 1 || retired[0].RetiredAt == nil {
		t.Fatalf("include_retired = %+v", retired)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/registry/checkout/restore", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("restore = %d, body = %s", rec.Code, rec.Body)
	}
	back := listRegistry(t, h, token, csrf, "")
	if len(back) != 1 || back[0].RetiredAt != nil {
		t.Fatalf("restore left %+v", back)
	}
}

func TestRegistry_RetiringSomethingUnknownIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	// Not an upsert: retiring a name nobody has seen must not create the row it
	// claims to be removing.
	if rec := retire(t, h, token, csrf, "ghost"); rec.Code != http.StatusNotFound {
		t.Fatalf("retire = %d, want 404, body = %s", rec.Code, rec.Body)
	}
}

func TestRegistry_ViewerMayNotRetire(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	editor, editorCSRF := h.seed(t, "editor@example.com", auth.RoleEditor)
	seedRegistry(t, h, editor, editorCSRF, "checkout")

	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	if rec := retire(t, h, token, csrf, "checkout"); rec.Code != http.StatusForbidden {
		t.Fatalf("retire = %d, want 403", rec.Code)
	}
}

func TestRegistry_PurgeNeedsAnAdminARetirementAndTheName(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	editor, editorCSRF := h.seed(t, "editor@example.com", auth.RoleEditor)
	seedRegistry(t, h, editor, editorCSRF, "checkout")

	purge := func(token, csrf, body string) *httptest.ResponseRecorder {
		return request(t, h.handler, http.MethodPost, "/api/v1/registry/checkout/purge", body,
			withSession(token, csrf))
	}

	// An editor may retire but not purge: one is reversible and one deletes
	// every span the service ever sent.
	if rec := purge(editor, editorCSRF, `{"confirm":"checkout"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("editor purge = %d, want 403, body = %s", rec.Code, rec.Body)
	}

	admin, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)

	// Retirement first. The two-step is the interlock: nothing is deleted by
	// the same click that decided to delete it.
	if rec := purge(admin, adminCSRF, `{"confirm":"checkout"}`); rec.Code != http.StatusConflict {
		t.Fatalf("purge before retire = %d, want 409, body = %s", rec.Code, rec.Body)
	}
	if rec := retire(t, h, admin, adminCSRF, "checkout"); rec.Code != http.StatusOK {
		t.Fatalf("retire = %d, body = %s", rec.Code, rec.Body)
	}

	// And the name typed back, so a purge cannot be a misclick on the wrong row.
	if rec := purge(admin, adminCSRF, `{"confirm":"chekout"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("purge with the wrong name = %d, want 400, body = %s", rec.Code, rec.Body)
	}

	rec := purge(admin, adminCSRF, `{"confirm":"checkout"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("purge = %d, body = %s", rec.Code, rec.Body)
	}
	var result struct {
		Service      string   `json:"service"`
		Purged       []string `json:"purged"`
		RemovedRules int      `json:"removed_rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if result.Service != "checkout" || len(result.Purged) == 0 {
		t.Fatalf("purge reported %+v, want the tables it cleared", result)
	}

	// What SIRIUS wrote for this service goes with it. A rule watching a name
	// nothing can ever report under again is the registry disagreeing with
	// itself, and the operator never asked for the rule in the first place.
	if got := h.provisioned.calls; len(got) != 1 || got[0] != "checkout|production" {
		t.Fatalf("automatic rules were removed for %v, want [checkout|production]", got)
	}
	if result.RemovedRules != 3 {
		t.Errorf("purge reported %d rules removed, want 3", result.RemovedRules)
	}

	// The row itself is gone, not flagged: a purged service is a service this
	// instance has never heard of until it sends again.
	if services := listRegistry(t, h, admin, adminCSRF, "?include_retired=1"); len(services) != 0 {
		t.Fatalf("purge left %+v", services)
	}
}

func TestServices_RetiredOnesAreNotListed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	seedRegistry(t, h, token, csrf, "checkout")

	// The services list is built from the span store, which knows nothing about
	// a decision recorded in the registry. Retiring has to reach it, or the one
	// screen everybody opens keeps showing what was retired.
	h.testStore.services = []model.ServiceSummary{{Name: "checkout"}, {Name: "cart"}}

	before := len(serviceNames(t, h, token, csrf))
	if rec := retire(t, h, token, csrf, "checkout"); rec.Code != http.StatusOK {
		t.Fatalf("retire = %d, body = %s", rec.Code, rec.Body)
	}
	after := serviceNames(t, h, token, csrf)
	if len(after) != before-1 {
		t.Fatalf("services = %v, want checkout gone", after)
	}
	for _, name := range after {
		if name == "checkout" {
			t.Fatalf("services = %v, still carries the retired one", after)
		}
	}
}

func TestTransactions_RetiredEntryPointsLeaveTheEstateList(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	seedRegistry(t, h, token, csrf, "storefront")
	h.testStore.transactions = []model.BusinessTransaction{{Service: "storefront", Name: "GET /"}, {Service: "cart", Name: "POST /add"}}
	if rec := retire(t, h, token, csrf, "storefront"); rec.Code != http.StatusOK {
		t.Fatalf("retire = %d, body = %s", rec.Code, rec.Body)
	}

	// The estate's list agrees with an application's, which already leaves a
	// retired member out; one named outright is still answered.
	for query, want := range map[string]int{"": 1, "?service=storefront": 2} {
		rec := request(t, h.handler, http.MethodGet, "/api/v1/transactions"+query, "", withSession(token, csrf))
		var list struct {
			Transactions []model.BusinessTransaction `json:"transactions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%q = %d %v, body = %s", query, rec.Code, err, rec.Body)
		}
		if len(list.Transactions) != want {
			t.Errorf("%q: transactions = %+v, want %d", query, list.Transactions, want)
		}
	}
}

func serviceNames(t *testing.T, h *authHarness, token, csrf string) []string {
	t.Helper()
	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("services = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Services []model.ServiceSummary `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	names := make([]string, 0, len(list.Services))
	for _, s := range list.Services {
		names = append(names, s.Name)
	}
	return names
}
