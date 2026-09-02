package telemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProfilingHandler_ServesTheProfiles(t *testing.T) {
	h := ProfilingHandler()

	for _, path := range []string{"/debug/pprof/", "/debug/pprof/cmdline", "/debug/pprof/heap"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s returned nothing", path)
		}
	}
}

func TestProfilingHandler_ServesNothingElse(t *testing.T) {
	h := ProfilingHandler()

	// The profiling listener is not a second API. Anything that is not a
	// profile is a request that reached the wrong port.
	for _, path := range []string{"/", "/api/v1/health", "/metrics"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestProfilingServer_HasNoWriteDeadline(t *testing.T) {
	// A CPU profile is a response held open for the length of the sample.
	if srv := ProfilingServer(":6060", nil); srv.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout = %s, want none", srv.WriteTimeout)
	}
}
