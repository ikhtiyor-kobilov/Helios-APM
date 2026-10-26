package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/synthetic"
)

type memorySynthetics struct {
	mu      sync.Mutex
	checks  map[int64]synthetic.Check
	results []synthetic.Result
	nextID  int64
}

func (m *memorySynthetics) Checks(context.Context) ([]synthetic.Check, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]synthetic.Check, 0, len(m.checks))
	for _, c := range m.checks {
		out = append(out, c)
	}
	return out, nil
}

func (m *memorySynthetics) Check(_ context.Context, id int64) (synthetic.Check, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.checks[id]
	if !ok {
		return synthetic.Check{}, model.ErrNotFound
	}
	return c, nil
}

func (m *memorySynthetics) SaveCheck(_ context.Context, c synthetic.Check) (synthetic.Check, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.ID == 0 {
		m.nextID++
		c.ID = m.nextID
	}
	m.checks[c.ID] = c
	return c, nil
}

func (m *memorySynthetics) DeleteCheck(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.checks, id)
	return nil
}

func (m *memorySynthetics) RecordResult(_ context.Context, r synthetic.Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append(m.results, r)
	return nil
}

func (m *memorySynthetics) Results(_ context.Context, id int64, _ int) ([]synthetic.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []synthetic.Result
	for _, r := range m.results {
		if r.CheckID == id {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memorySynthetics) Summaries(context.Context, time.Time) (map[int64]synthetic.Summary, error) {
	return map[int64]synthetic.Summary{1: {CheckID: 1, Runs: 10, Failures: 1}}, nil
}

type passingProber struct{}

func (passingProber) Probe(_ context.Context, c synthetic.Check) synthetic.Result {
	return synthetic.Result{CheckID: c.ID, OK: true, Status: 200}
}

func TestSyntheticChecks_CreateValidateListAndRun(t *testing.T) {
	store := &memorySynthetics{checks: map[int64]synthetic.Check{}}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.Synthetics, o.Prober = store, passingProber{}
	})
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	session := withSession(token, csrf)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetic-checks",
		`{"name":"checkout health","url":"https://shop.example/health","contains":"ok","enabled":true}`, session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	saved := store.checks[1]
	if saved.Method != "GET" || saved.IntervalSeconds != 60 || saved.TimeoutMS != 5000 {
		t.Errorf("defaults not filled: %+v", saved)
	}

	for name, body := range map[string]string{
		"no name":      `{"url":"https://a.example"}`,
		"not http":     `{"name":"x","url":"file:///etc/passwd"}`,
		"relative":     `{"name":"x","url":"/health"}`,
		"writes":       `{"name":"x","url":"https://a.example","method":"POST"}`,
		"too often":    `{"name":"x","url":"https://a.example","interval_seconds":1}`,
		"slower than":  `{"name":"x","url":"https://a.example","interval_seconds":10,"timeout_ms":20000}`,
		"no such code": `{"name":"x","url":"https://a.example","expect_status":42}`,
	} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetic-checks", body, session); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/synthetic-checks", "", session)
	if !strings.Contains(rec.Body.String(), `"last_24h":{"check_id":1,"runs":10,"failures":1`) {
		t.Errorf("list does not carry the last day: %s", rec.Body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/synthetic-checks/1/run", "", session)
	if rec.Code != http.StatusOK || len(store.results) != 1 || store.results[0].At.IsZero() {
		t.Fatalf("run now = %d, results = %+v: want one recorded, stamped run", rec.Code, store.results)
	}
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetic-checks/9/run", "", session); rec.Code != http.StatusNotFound {
		t.Errorf("run of a missing check = %d, want 404", rec.Code)
	}
}
