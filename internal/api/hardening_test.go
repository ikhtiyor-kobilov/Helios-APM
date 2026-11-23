package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// The read API is reachable from anywhere the operator published it, and every
// request it accepts becomes a ClickHouse query. These are the bounds that
// keep one careless URL from reading a week of partitions, plus the headers a
// browser needs whatever the response turns out to be.

func TestTraceLimitIsCapped(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/traces?limit=100000", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "limit") {
		t.Fatalf("the error should name the parameter it rejected: %s", body)
	}
	if store.traceFilter.Limit != 0 {
		t.Fatalf("the store was asked for %d traces anyway", store.traceFilter.Limit)
	}
}

func TestTraceLimitInsideTheCapIsPassedThrough(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/traces?limit=250", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if store.traceFilter.Limit != 250 {
		t.Fatalf("Limit = %d, want 250", store.traceFilter.Limit)
	}
}

func TestTraceAttributeFiltersReachTheStore(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/traces?attr=user.id%3D42&attr=tenant%3Dacme", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if got := store.traceFilter.Attributes; got["user.id"] != "42" || got["tenant"] != "acme" {
		t.Fatalf("Attributes = %v, want both pairs", got)
	}
}

func TestREDRejectsAStepThatWouldReturnTooManyBuckets(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	// A week at one second is 604 800 points: a chart nobody can read and a
	// query nobody meant to run.
	url := "/api/v1/metrics/red?service=checkout&from=1756000000&to=1756604800&step=1s"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "step") {
		t.Fatalf("the error should say which knob to turn: %s", body)
	}
	if store.redFilter.Service != "" {
		t.Fatal("the query reached the store")
	}
}

func TestREDAcceptsAReasonableNumberOfBuckets(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	url := "/api/v1/metrics/red?service=checkout&from=1756000000&to=1756086400&step=1m"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
}

func TestEveryResponseCarriesTheBrowserHeaders(t *testing.T) {
	srv := newServer(t, &fakeStore{})

	for _, path := range []string{"/api/v1/health", "/api/v1/nope", "/api/v1/traces?limit=999999"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got == "" {
			t.Errorf("%s: no Referrer-Policy", path)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", path, got)
		}
	}
}

func TestChangeLimitIsCapped(t *testing.T) {
	srv := newServerWithChanges(t, &fakeChangeLog{})

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/changes?limit=50000", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
}

// The list is the newest traces unless asked for the slowest: with a limit of
// 100 and a busy hour, the newest are the last two minutes, and sorting those
// by duration is not "the slowest traces of the hour".
func TestTraceOrderReachesTheStore(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/traces?order=duration", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if store.traceFilter.Order != model.TraceOrderDuration {
		t.Fatalf("Order = %q, want %q", store.traceFilter.Order, model.TraceOrderDuration)
	}
}

func TestTraceOrderRejectsWhatItDoesNotKnow(t *testing.T) {
	store := &fakeStore{}
	srv := newServer(t, store)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/traces?order=random", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "order") {
		t.Fatalf("the error should name the parameter it rejected: %s", body)
	}
}
