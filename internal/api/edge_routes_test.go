package api_test

import (
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestEdgeRED_PassesTheEdgeToTheStore(t *testing.T) {
	store := &fakeStore{}
	rec := request(t, newServer(t, store), http.MethodGet,
		"/api/v1/edges/red?client=checkout&server=postgres&connection_type=db&env=prod&step=1m", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	got := store.edgeFilter
	if got.Client != "checkout" || got.Server != "postgres" || got.ConnectionType != "db" || got.Environment != "prod" {
		t.Errorf("filter = %+v", got)
	}
}

func TestEdgeRED_NeedsAServer(t *testing.T) {
	rec := request(t, newServer(t, &fakeStore{}), http.MethodGet, "/api/v1/edges/red?client=checkout", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestEdgeRED_EveryCallerOfADatabase_ScopedToTheReadersCallers(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	rec := request(t, h.handler, http.MethodGet, "/api/v1/edges/red?server=postgres", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	got := h.testStore.edgeFilter
	if got.Client != "" || len(got.AllowedClients) != 1 || got.AllowedClients[0] != "checkout" {
		t.Errorf("a scoped reader's database series must count only their callers, filter = %+v", got)
	}
}

func TestEdgeRED_NeverRevealsAHiddenService(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.testStore.services = []model.ServiceSummary{{Name: "checkout"}, {Name: "payment"}}
	token, csrf := h.scopedSession(t, "guest@example.com", "checkout")

	cases := map[string]int{
		// A database is nobody's service: the edge into it is the caller's.
		"/api/v1/edges/red?client=checkout&server=postgres": http.StatusOK,
		// A service outside the scope, at either end, does not exist.
		"/api/v1/edges/red?client=checkout&server=payment": http.StatusNotFound,
		"/api/v1/edges/red?client=payment&server=checkout": http.StatusNotFound,
	}
	for target, want := range cases {
		if rec := request(t, h.handler, http.MethodGet, target, "", withSession(token, csrf)); rec.Code != want {
			t.Errorf("%s = %d, want %d", target, rec.Code, want)
		}
	}
}
