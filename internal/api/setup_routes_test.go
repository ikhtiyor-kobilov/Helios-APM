package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/setup"
)

func TestSetup_TargetsAreListedToAnyReader(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/setup/targets", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Targets []setup.Target `json:"targets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Targets) < 12 {
		t.Errorf("got %d targets, want the twelve the roadmap names", len(body.Targets))
	}
}

func TestSetup_SnippetCarriesTheInstanceEndpoint(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/setup/snippet",
		`{"target":"python","service":"checkout","api_key":"hlsk_0011aabb_secret"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "https://helios.example.com:4318") {
		t.Errorf("the snippet does not carry this instance's endpoint: %s", body)
	}
	if !strings.Contains(body, "hlsk_0011aabb_secret") {
		t.Errorf("the snippet does not carry the key it was given: %s", body)
	}
}

func TestSetup_SnippetRefusesAnUnknownTarget(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/setup/snippet",
		`{"target":"cobol","service":"checkout"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSetup_MintingAKeyNeedsTheKeyPermission(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/setup/keys",
		`{"service":"checkout","target":"go"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: the wizard must not be a way around apikeys:write", rec.Code)
	}
}

func TestSetup_MintedKeyIsIngestOnlyAndArrivesInsideTheSnippet(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/setup/keys",
		`{"service":"checkout","target":"docker-compose"}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		APIKey struct {
			Scopes  []string `json:"scopes"`
			Service string   `json:"service"`
			Prefix  string   `json:"prefix"`
		} `json:"api_key"`
		Plaintext    string `json:"key_shown_once"`
		KeyPrefix    string `json:"key_prefix"`
		Instructions struct {
			Snippets []setup.Snippet `json:"snippets"`
		} `json:"instructions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.APIKey.Scopes) != 1 || body.APIKey.Scopes[0] != string(auth.ScopeIngest) {
		t.Errorf("scopes = %v; a key pasted into a manifest must write telemetry and read nothing", body.APIKey.Scopes)
	}
	if body.APIKey.Service != "checkout" {
		t.Errorf("service = %q, want the key tied to what it was minted for", body.APIKey.Service)
	}
	if body.Plaintext == "" || body.KeyPrefix == "" {
		t.Fatal("the response must carry the plaintext once and the prefix to watch it by")
	}

	var joined strings.Builder
	for _, s := range body.Instructions.Snippets {
		joined.WriteString(s.Body)
	}
	if !strings.Contains(joined.String(), body.Plaintext) {
		t.Error("the instructions do not carry the key that was just minted")
	}

	// And the service is in the registry immediately, before any telemetry.
	entries, _ := h.registry.Registry(t.Context(), "")
	if len(entries) != 1 || entries[0].Service != "checkout" {
		t.Errorf("registry = %+v, want the service present while it is still being deployed", entries)
	}
}

func TestSetup_StatusReportsWaitingWhenNothingHasArrived(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/setup/status?service=checkout", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var status setup.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.State != setup.StateWaiting {
		t.Errorf("state = %q, want waiting", status.State)
	}
	if status.Hint == "" {
		t.Error("waiting with no hint is the spinner this endpoint replaces")
	}
}

func TestSetup_StatusExplainsARejectedKey(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.ingest.set(ingest.Summary{
		KeyPrefix: "0011aabb", Outcome: ingest.OutcomeAuthRejected, Events: 4,
		Detail: "the key is unknown, revoked or expired", LastAt: time.Now().UTC(),
	})

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/setup/status?service=checkout&key_prefix=0011aabb", "", withSession(token, csrf))
	var status setup.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.State != setup.StateKeyRejected {
		t.Fatalf("state = %q, want key_rejected", status.State)
	}
	if status.Detail == "" {
		t.Error("the collector's own reason is what makes the answer actionable")
	}
	if h.ingest.filter.KeyPrefix != "0011aabb" {
		t.Errorf("counters were read for %q, want the key being watched", h.ingest.filter.KeyPrefix)
	}
}

func TestSetup_StatusReportsConnectedFromTheSpanStore(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.testStore.services = []model.ServiceSummary{{
		Name: "checkout", LastSeen: time.Now().UTC(),
		RED: model.RED{Calls: 42},
	}}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/setup/status?service=checkout", "", withSession(token, csrf))
	var status setup.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.State != setup.StateConnected {
		t.Fatalf("state = %q, want connected", status.State)
	}
	if status.Spans != 42 {
		t.Errorf("spans = %d, want what the store reported", status.Spans)
	}
}

func TestSetup_StatusIsScopedLikeEveryOtherRead(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "scoped@example.com", auth.RoleEditor)

	// Put the account in teams mode with a team that grants one other service.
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

	rec := request(t, h.handler, http.MethodGet, "/api/v1/setup/status?service=checkout", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: a service outside the caller's scope is not theirs to watch", rec.Code)
	}
}
