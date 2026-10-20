package api_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

func readyServer(t *testing.T, checks ...api.ReadinessCheck) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:     &fakeStore{},
		Logger:    slog.New(slog.DiscardHandler),
		Version:   "test",
		Now:       func() time.Time { return now },
		Readiness: checks,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

type readyBody struct {
	Status string `json:"status"`
	Checks []struct {
		Name  string `json:"name"`
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	} `json:"checks"`
}

// Liveness and readiness are two questions. /health is "is the process up",
// and a load balancer that restarts on it must not restart an API whose
// ClickHouse is briefly away; /ready is "can it serve", and says which
// dependency is why not.
func TestReady_SaysWhichDependencyIsDown(t *testing.T) {
	h := readyServer(t,
		api.ReadinessCheck{Name: "postgres", Check: func(context.Context) error { return nil }},
		api.ReadinessCheck{Name: "clickhouse", Check: func(context.Context) error {
			return errors.New("dial tcp 10.0.0.7:9000: secret-host refused")
		}},
	)

	rec := get(t, h, "/api/v1/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 while a dependency is down", rec.Code)
	}
	body := decode[readyBody](t, rec)
	if body.Status != "unavailable" || len(body.Checks) != 2 {
		t.Fatalf("body = %+v", body)
	}
	if body.Checks[1].Name != "clickhouse" || body.Checks[1].OK {
		t.Fatalf("clickhouse check = %+v, want failed", body.Checks[1])
	}
	// The driver's sentence names hosts and ports; a public route says only
	// that the dependency did not answer.
	if strings.Contains(rec.Body.String(), "10.0.0.7") || strings.Contains(rec.Body.String(), "secret-host") {
		t.Fatalf("readiness leaked the driver error: %s", rec.Body)
	}

	// Liveness is unaffected.
	if live := get(t, h, "/api/v1/health"); live.Code != http.StatusOK {
		t.Fatalf("health = %d, want 200 whatever the dependencies say", live.Code)
	}
}

func TestReady_OKWhenEveryCheckPasses(t *testing.T) {
	h := readyServer(t, api.ReadinessCheck{Name: "postgres", Check: func(context.Context) error { return nil }})
	if rec := get(t, h, "/api/v1/ready"); rec.Code != http.StatusOK || decode[readyBody](t, rec).Status != "ok" {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

// A check that hangs is a dependency that is down, not a readiness probe that
// never answers.
func TestReady_AHungCheckTimesOut(t *testing.T) {
	h := readyServer(t, api.ReadinessCheck{Name: "clickhouse", Check: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}})
	started := time.Now()
	rec := get(t, h, "/api/v1/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("readiness took %s; a hung check must be cut short", elapsed)
	}
}

// Every response carries a request id, and an error carries the same one in
// its body, so a message a user pastes can be found in the server's log.
func TestRequestID_OnEveryResponseAndInErrors(t *testing.T) {
	h := newServer(t, &fakeStore{})

	rec := get(t, h, "/api/v1/nope")
	id := rec.Header().Get("X-Request-ID")
	if len(id) < 16 {
		t.Fatalf("X-Request-ID = %q, want a generated id", id)
	}
	if !strings.Contains(rec.Body.String(), `"request_id":"`+id+`"`) {
		t.Fatalf("error body %s does not carry the request id %s", rec.Body, id)
	}

	// A caller's own id is kept when it is a plain token, so a trace across a
	// proxy reads as one request; anything else is replaced, never echoed.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("X-Request-ID", "gw-1234.abc_DEF")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); got != "gw-1234.abc_DEF" {
		t.Fatalf("X-Request-ID = %q, want the caller's", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("X-Request-ID", "<script>"+strings.Repeat("x", 100))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); strings.Contains(got, "<") || len(got) > 64 {
		t.Fatalf("X-Request-ID = %q, an unsafe id must be replaced", got)
	}
}

// The console reads the sampling setting from /health to say, beside a
// count of traces or graded requests, that it is a count of kept traces.
func TestHealth_ReportsSampling(t *testing.T) {
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Logger: slog.New(slog.DiscardHandler), Version: "test", Now: func() time.Time { return now },
		Sampling: api.Sampling{Enabled: true, Probability: 0.1},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := decode[struct {
		Sampling api.Sampling `json:"sampling"`
	}](t, get(t, srv, "/api/v1/health"))
	if !body.Sampling.Enabled || body.Sampling.Probability != 0.1 {
		t.Fatalf("sampling = %+v", body.Sampling)
	}
}

// A read over the store's budget is the caller's question being too wide,
// said as such; a read stopped at the time limit is load, and may pass later.
func TestStoreBudgetsAreAnsweredAsBudgets(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("query: %w: code 158", model.ErrQueryBudget), http.StatusUnprocessableEntity, "query_budget"},
		{fmt.Errorf("query: %w: code 159", model.ErrQueryTimeout), http.StatusServiceUnavailable, "query_timeout"},
	} {
		rec := get(t, newServer(t, &fakeStore{err: tc.err}), "/api/v1/services")
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Errorf("%v: %d %s, want %d %s", tc.err, rec.Code, rec.Body, tc.status, tc.code)
		}
		if strings.Contains(rec.Body.String(), "code 15") {
			t.Errorf("the store's words reached the caller: %s", rec.Body)
		}
	}
}
