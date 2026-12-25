package synthetic

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDueRunsANeverRunCheckAndWaitsOutItsInterval(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	check := Check{IntervalSeconds: 60}

	if !Due(check, time.Time{}, now) {
		t.Error("a check that has never run is not due")
	}
	if Due(check, now.Add(-59*time.Second), now) {
		t.Error("due a second early")
	}
	if !Due(check, now.Add(-60*time.Second), now) {
		t.Error("not due at its interval")
	}
	// No interval falls back to the default rather than running every tick.
	if Due(Check{}, now.Add(-30*time.Second), now) {
		t.Error("an unset interval ran every tick")
	}
}

func probeOn(t *testing.T, handler http.HandlerFunc) (*Prober, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	// The test server is on loopback, which the real prober allows; only the
	// link-local metadata range is refused.
	return NewProber(), server.URL
}

func TestProbePassesOnTheExpectedStatusAndBody(t *testing.T) {
	prober, url := probeOn(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})

	result := prober.Probe(context.Background(), Check{ID: 3, URL: url, Contains: `"ok"`})
	if !result.OK || result.Status != 200 || result.CheckID != 3 || result.Error != "" {
		t.Fatalf("result = %+v, want a pass", result)
	}
}

// The duration is the check's latency series: an endpoint that slows from
// 20 ms to 900 ms before it starts timing out is the warning, and a duration
// that always reads zero hides it.
func TestProbeMeasuresHowLongTheCheckTook(t *testing.T) {
	prober, url := probeOn(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(30 * time.Millisecond)
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})

	passed := prober.Probe(context.Background(), Check{URL: url})
	if passed.DurationMS < 30 {
		t.Errorf("a passing check that took 30ms reads %.3fms", passed.DurationMS)
	}

	timedOut := prober.Probe(context.Background(), Check{URL: url, TimeoutMS: 10})
	// Asserting the error too: a check that failed early for another reason
	// would read under 10ms for a different cause than the clock.
	if timedOut.OK || timedOut.Error != "timeout" || timedOut.DurationMS < 10 {
		t.Errorf("a check that timed out after 10ms reads ok=%v error=%q %.3fms",
			timedOut.OK, timedOut.Error, timedOut.DurationMS)
	}
}

func TestProbeFailsAndSaysWhy(t *testing.T) {
	prober, url := probeOn(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(300 * time.Millisecond)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "down")
	})

	cases := map[string]struct {
		check Check
		want  string
	}{
		"bad status":      {Check{URL: url}, "503"},
		"wrong expected":  {Check{URL: url, ExpectStatus: 200}, "503"},
		"missing body":    {Check{URL: url, ExpectStatus: 503, Contains: "up"}, `"up"`},
		"too slow":        {Check{URL: url + "/slow", TimeoutMS: 50}, "timeout"},
		"nothing listens": {Check{URL: "http://127.0.0.1:1"}, "refused"},
	}
	for name, c := range cases {
		result := prober.Probe(context.Background(), c.check)
		if result.OK || !strings.Contains(strings.ToLower(result.Error), c.want) {
			t.Errorf("%s: result = %+v, want a failure mentioning %q", name, result, c.want)
		}
	}
}

func TestProbeExpectingAnErrorStatusPassesOnIt(t *testing.T) {
	prober, url := probeOn(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if result := prober.Probe(context.Background(), Check{URL: url, ExpectStatus: 404}); !result.OK {
		t.Fatalf("result = %+v, want a pass when 404 is what was asked for", result)
	}
}

func TestProbeRefusesTheCloudMetadataAddress(t *testing.T) {
	// A check is a URL an editor typed, fetched from inside the deployment:
	// the instance metadata endpoint would hand its credentials to whoever
	// can read the result.
	for _, host := range []string{"169.254.169.254", "100.100.100.200"} {
		result := NewProber().Probe(context.Background(), Check{URL: "http://" + host + "/latest/meta-data/"})
		if result.OK || !strings.Contains(result.Error, "address refused") {
			t.Errorf("%s: result = %+v, want it refused before connecting", host, result)
		}
	}
}

type memoryStore struct {
	mu      sync.Mutex
	checks  []Check
	last    map[int64]time.Time
	results []Result
	trimmed time.Time
}

func (m *memoryStore) EnabledChecks(context.Context) ([]Check, error) { return m.checks, nil }
func (m *memoryStore) LastRuns(context.Context) (map[int64]time.Time, error) {
	return m.last, nil
}
func (m *memoryStore) RecordResult(_ context.Context, r Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append(m.results, r)
	return nil
}
func (m *memoryStore) TrimResults(_ context.Context, before time.Time) error {
	m.trimmed = before
	return nil
}

type stubProber struct{}

func (stubProber) Probe(_ context.Context, c Check) Result { return Result{CheckID: c.ID, OK: true} }

func TestTickRunsOnlyWhatIsDueAndTrimsOldResults(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	store := &memoryStore{
		checks: []Check{{ID: 1, IntervalSeconds: 60}, {ID: 2, IntervalSeconds: 60}},
		last:   map[int64]time.Time{2: now.Add(-10 * time.Second)},
	}
	runner := NewRunner(Options{
		Store: store, Prober: stubProber{}, Now: func() time.Time { return now },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	if err := runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.results) != 1 || store.results[0].CheckID != 1 || !store.results[0].At.Equal(now) {
		t.Fatalf("results = %+v, want check 1 only, stamped now", store.results)
	}
	if want := now.Add(-DefaultRetention); !store.trimmed.Equal(want) {
		t.Errorf("trimmed before %v, want %v", store.trimmed, want)
	}
}

// A certificate has an end date months before it breaks anything, so the date
// is read on the runs that pass and on the one that is refused for it.
func TestProbeReadsWhenTheCertificateExpires(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	// The refused handshake below is the point of the test, not news.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	t.Cleanup(server.Close)
	want := server.Certificate().NotAfter

	trusting := &Prober{client: server.Client()}
	if got := trusting.Probe(context.Background(), Check{URL: server.URL}); !got.OK || got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(want) {
		t.Errorf("passing run = %+v, want the certificate's end %v", got, want)
	}
	// The real prober does not trust the test server's certificate.
	if got := NewProber().Probe(context.Background(), Check{URL: server.URL}); got.OK || got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(want) {
		t.Errorf("refused run = %+v, want a failure that still knows the end %v", got, want)
	}

	prober, url := probeOn(t, func(http.ResponseWriter, *http.Request) {})
	if got := prober.Probe(context.Background(), Check{URL: url}); got.CertExpiresAt != nil {
		t.Errorf("plain http reported a certificate: %v", got.CertExpiresAt)
	}
}
