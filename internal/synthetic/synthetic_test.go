package synthetic_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/synthetic"
)

func valid() synthetic.Check {
	c := synthetic.Check{Name: "checkout up", URL: "https://shop.example.com/health", Enabled: true}
	c.Normalise()
	return c
}

func TestValidate(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatalf("a plain check is refused: %v", err)
	}
	cases := map[string]func(*synthetic.Check){
		"no name":               func(c *synthetic.Check) { c.Name = "" },
		"ftp":                   func(c *synthetic.Check) { c.URL = "ftp://x/y" },
		"no host":               func(c *synthetic.Check) { c.URL = "http:///path" },
		"credentials in URL":    func(c *synthetic.Check) { c.URL = "https://user:pass@x.example.com/" },
		"a method that changes": func(c *synthetic.Check) { c.Method = "POST" },
		"too often":             func(c *synthetic.Check) { c.IntervalSeconds = 5 },
		"timeout past interval": func(c *synthetic.Check) { c.IntervalSeconds = 30; c.TimeoutMs = 30000 },
		"odd status":            func(c *synthetic.Check) { c.ExpectStatus = 42 },
	}
	for name, mutate := range cases {
		c := valid()
		mutate(&c)
		if err := c.Validate(); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: err = %v, want invalid", name, err)
		}
	}
}

func TestProbeGradesTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"status":"up"}`))
		case "/maintenance":
			_, _ = w.Write([]byte(`down for maintenance`))
		case "/broken":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/slow":
			time.Sleep(300 * time.Millisecond)
		}
	}))
	defer srv.Close()

	check := func(path string, mutate func(*synthetic.Check)) synthetic.Result {
		c := valid()
		c.URL = srv.URL + path
		if mutate != nil {
			mutate(&c)
		}
		return synthetic.Probe(context.Background(), srv.Client(), c, time.Now)
	}

	if r := check("/ok", nil); !r.OK || r.Status != 200 {
		t.Errorf("/ok = %+v", r)
	}
	if r := check("/ok", func(c *synthetic.Check) { c.ExpectBody = `"up"` }); !r.OK {
		t.Errorf("/ok with a body match = %+v", r)
	}
	if r := check("/maintenance", func(c *synthetic.Check) { c.ExpectBody = `"up"` }); r.OK || !strings.Contains(r.Error, "does not contain") {
		t.Errorf("a 200 that says maintenance = %+v, want failed", r)
	}
	if r := check("/broken", nil); r.OK || r.Error != "got 503" {
		t.Errorf("/broken = %+v", r)
	}
	if r := check("/ok", func(c *synthetic.Check) { c.ExpectStatus = 204 }); r.OK || r.Error != "expected 204, got 200" {
		t.Errorf("wrong status = %+v", r)
	}
	if r := check("/slow", func(c *synthetic.Check) { c.TimeoutMs = 100 }); r.OK || !strings.Contains(r.Error, "no answer within") {
		t.Errorf("/slow = %+v, want a timeout", r)
	}
}

func TestSpanIsAServerSpanUnderTheChecksService(t *testing.T) {
	c := valid()
	c.ID = 3
	c.URL = "https://shop.example.com/health?token=secret"
	c.Service = "checkout"
	at := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)

	span := synthetic.Span(c, synthetic.Result{At: at, DurationMs: 120, Status: 503, Error: "got 503"})
	if span.ServiceName != "checkout" || span.Name != "checkout up" || span.Kind != model.KindServer {
		t.Fatalf("span = %+v", span)
	}
	if span.StatusCode != model.StatusError || span.StatusMessage != "got 503" {
		t.Errorf("a failed run is not an error span: %+v", span)
	}
	if strings.Contains(span.HTTPURL, "secret") {
		t.Errorf("the query string reached the span: %s", span.HTTPURL)
	}
	if span.DurationNS != uint64(120*time.Millisecond) || !span.Timestamp.Equal(at) {
		t.Errorf("duration/timestamp = %d/%s", span.DurationNS, span.Timestamp)
	}

	// A sub-millisecond answer keeps its real duration rather than zero.
	fast := synthetic.Span(c, synthetic.Result{At: at, Duration: 420 * time.Microsecond, Status: 200, OK: true})
	if fast.DurationNS != uint64(420*time.Microsecond) {
		t.Errorf("a 420µs run was written as %dns", fast.DurationNS)
	}
	var zero model.TraceID
	if span.TraceID == zero {
		t.Error("the span has no trace id")
	}
}

type memStore struct {
	mu      sync.Mutex
	checks  []synthetic.Check
	results map[int64][]synthetic.Result
}

func (m *memStore) Checks(context.Context) ([]synthetic.Check, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]synthetic.Check(nil), m.checks...), nil
}

func (m *memStore) RecordResult(_ context.Context, id int64, r synthetic.Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.results == nil {
		m.results = map[int64][]synthetic.Result{}
	}
	m.results[id] = append(m.results[id], r)
	for i := range m.checks {
		if m.checks[i].ID == id {
			last := r
			m.checks[i].Last = &last
		}
	}
	return nil
}

type memSpans struct {
	mu    sync.Mutex
	spans []model.Span
}

func (m *memSpans) WriteSpans(_ context.Context, spans []model.Span) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spans = append(m.spans, spans...)
	return nil
}

func TestRunnerRunsWhatIsDueAndNothingElse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()

	now := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	due, disabled := valid(), valid()
	due.ID, due.URL = 1, srv.URL
	disabled.ID, disabled.URL, disabled.Enabled = 2, srv.URL, false

	store := &memStore{checks: []synthetic.Check{due, disabled}}
	spans := &memSpans{}
	runner := synthetic.NewRunner(synthetic.RunnerOptions{
		Store: store, Spans: spans, Client: srv.Client(), Now: func() time.Time { return now },
	})

	runner.Tick(context.Background())
	if len(store.results[1]) != 1 || len(store.results[2]) != 0 {
		t.Fatalf("results = %v, want one run of the enabled check only", store.results)
	}
	if len(spans.spans) != 1 || spans.spans[0].StatusCode != model.StatusOK {
		t.Fatalf("spans = %+v", spans.spans)
	}

	// Ten seconds later the check is not due again.
	now = now.Add(10 * time.Second)
	runner.Tick(context.Background())
	if len(store.results[1]) != 1 {
		t.Fatalf("the check ran again inside its interval: %d runs", len(store.results[1]))
	}

	now = now.Add(time.Minute)
	runner.Tick(context.Background())
	if len(store.results[1]) != 2 {
		t.Fatalf("the check did not run once its interval passed: %d runs", len(store.results[1]))
	}
}
