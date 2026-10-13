package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRequestSummary_PassesTheFilterAndNeverAnswersNull(t *testing.T) {
	store := &fakeStore{}
	rec := get(t, newServer(t, store),
		"/api/v1/requests/summary?services=gateway,+orders&env=demo&entry=1&step=1m&operation=GET+/")
	assertStatus(t, rec, http.StatusOK)

	f := store.requestFilter
	if len(f.Services) != 2 || f.Services[0] != "gateway" || f.Services[1] != "orders" {
		t.Errorf("services = %v", f.Services)
	}
	if f.Environment != "demo" || !f.Entry || f.Step != time.Minute || f.Operation != "GET /" {
		t.Errorf("filter = %+v", f)
	}
	// A chart handed null has to guess whether it is empty or broken.
	body := rec.Body.String()
	if !strings.Contains(body, `"series":[]`) || !strings.Contains(body, `"problems":[]`) {
		t.Errorf("body = %s", body)
	}
}

func TestRequestSummary_WithoutAStepAsksForTotalsOnly(t *testing.T) {
	store := &fakeStore{}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/requests/summary"), http.StatusOK)
	if store.requestFilter.Step != 0 || store.requestFilter.Entry {
		t.Errorf("filter = %+v", store.requestFilter)
	}
}

func TestRequestSummary_RefusesASeriesTooFine(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}),
		"/api/v1/requests/summary?from=2026-01-01T00:00:00Z&to=2026-01-07T00:00:00Z&step=1s"), http.StatusBadRequest)
}

func TestRequests_ValidatesTheCategory(t *testing.T) {
	server := newServer(t, &fakeStore{})
	assertStatus(t, get(t, server, "/api/v1/requests?category=bogus"), http.StatusBadRequest)

	store := &fakeStore{}
	rec := get(t, newServer(t, store), "/api/v1/requests?category=5xx&limit=20")
	assertStatus(t, rec, http.StatusOK)
	if store.requestFilter.Category != "5xx" || store.requestFilter.Limit != 20 {
		t.Errorf("filter = %+v", store.requestFilter)
	}
	if !strings.Contains(rec.Body.String(), `"requests":[]`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestRequestSummary_TakesTheComparisonOffset(t *testing.T) {
	store := &fakeStore{}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/requests/summary?compare=86400"), http.StatusOK)
	if store.requestFilter.CompareOffset != 24*time.Hour {
		t.Errorf("offset = %s", store.requestFilter.CompareOffset)
	}
	assertStatus(t, get(t, newServer(t, store), "/api/v1/requests/summary?compare=0"), http.StatusOK)
	if store.requestFilter.CompareOffset >= 0 {
		t.Errorf("compare=0 did not turn the comparison off: %s", store.requestFilter.CompareOffset)
	}
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/requests/summary?compare=soon"), http.StatusBadRequest)
}
