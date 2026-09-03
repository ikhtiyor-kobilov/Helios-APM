package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

func TestSettings_ReadAndWrite(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/settings", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("get = %d, body = %s", rec.Code, rec.Body)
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
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/settings", c.body, withSession(token, csrf))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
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
