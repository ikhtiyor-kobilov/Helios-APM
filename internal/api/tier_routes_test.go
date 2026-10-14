package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestTierNodes_ServesEveryServicesRing(t *testing.T) {
	store := &fakeStore{tiers: map[string]model.TierNodes{"checkout": {Total: 3, OK: 2, Critical: 1}}}
	rec := request(t, newServer(t, store), http.MethodGet, "/api/v1/topology/nodes?env=prod", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if store.tierFilter.Environment != "prod" {
		t.Errorf("filter = %+v", store.tierFilter)
	}
	var body struct {
		Services map[string]model.TierNodes `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if got := body.Services["checkout"]; got.Total != 3 || got.Critical != 1 {
		t.Errorf("checkout = %+v", got)
	}
}

func TestTierNodes_EmptyIsAnObjectNotNull(t *testing.T) {
	rec := request(t, newServer(t, &fakeStore{}), http.MethodGet, "/api/v1/topology/nodes", "")
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if string(body["services"]) != "{}" {
		t.Errorf("services = %s, want {}", body["services"])
	}
}

func TestTierNodes_ScopedToTheReadersServices(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")
	rec := request(t, h.handler, http.MethodGet, "/api/v1/topology/nodes", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	got := h.testStore.tierFilter.AllowedServices
	if len(got) != 1 || got[0] != "checkout" {
		t.Errorf("a scoped reader's rings must count only their services, scope = %v", got)
	}
}
