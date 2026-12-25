package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/api"
	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/synthetic"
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

// A check naming no service is everybody's to read, so its rows must not be a
// scoped caller's to take; and a rule must not report on a check they cannot see.
func TestSyntheticChecks_AScopedCallerChangesOnlyTheirOwn(t *testing.T) {
	store := &memorySynthetics{nextID: 3, checks: map[int64]synthetic.Check{
		1: {ID: 1, Name: "cart health", URL: "https://cart.example/health", Service: "cart"},
		2: {ID: 2, Name: "checkout health", URL: "https://checkout.example/health", Service: "checkout"},
		3: {ID: 3, Name: "front page", URL: "https://shop.example/"},
	}}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.Synthetics, o.Prober = store, passingProber{}
	})
	token, csrf := h.scopedEditor(t, "cart@example.com", "cart")
	scoped := withSession(token, csrf)

	rule := func(service, check string) string {
		return `{"name":"probe","kind":"synthetic","service":"` + service + `","severity":"warning",` +
			`"definition":{"check_id":` + check + `,"threshold":1},"channel_ids":[1]}`
	}
	for _, tc := range []struct {
		name, service, check string
		want                 int
	}{
		{"their check", "cart", "1", http.StatusCreated},
		{"everybody's check", "cart", "3", http.StatusCreated},
		{"another service's check", "cart", "2", http.StatusNotFound},
		{"a check that does not exist", "cart", "9", http.StatusNotFound},
		{"no service", "", "1", http.StatusBadRequest},
		{"another service", "checkout", "1", http.StatusNotFound},
	} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", rule(tc.service, tc.check), scoped); rec.Code != tc.want {
			t.Errorf("a rule on %s = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body)
		}
	}

	const taken = `{"name":"mine now","url":"https://elsewhere.example/","service":"cart"}`
	for id, want := range map[string]int{"2": http.StatusNotFound, "3": http.StatusForbidden} {
		if rec := request(t, h.handler, http.MethodPut, "/api/v1/synthetic-checks/"+id, taken, scoped); rec.Code != want {
			t.Errorf("rewriting check %s = %d, want %d", id, rec.Code, want)
		}
		if rec := request(t, h.handler, http.MethodDelete, "/api/v1/synthetic-checks/"+id, "", scoped); rec.Code != want {
			t.Errorf("deleting check %s = %d, want %d", id, rec.Code, want)
		}
	}
	if store.checks[3].URL != "https://shop.example/" || len(store.checks) != 3 {
		t.Errorf("checks = %+v, want them as they were", store.checks)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/synthetic-checks/3/results", "", scoped); rec.Code != http.StatusOK {
		t.Errorf("reading everybody's check = %d, want 200", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPut, "/api/v1/synthetic-checks/1", taken, scoped); rec.Code != http.StatusOK {
		t.Errorf("changing their own check = %d: %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodDelete, "/api/v1/synthetic-checks/1", "", scoped); rec.Code != http.StatusNoContent {
		t.Errorf("deleting their own check = %d", rec.Code)
	}

	// Somebody who sees every service keeps the instance-wide rule.
	admin, adminCSRF := h.seed(t, "editor@example.com", auth.RoleEditor)
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", rule("", "3"), withSession(admin, adminCSRF)); rec.Code != http.StatusCreated {
		t.Errorf("an unscoped editor's rule over no service = %d: %s", rec.Code, rec.Body)
	}
}
