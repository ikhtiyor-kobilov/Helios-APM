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
	mu     sync.Mutex
	next   int64
	checks map[int64]synthetic.Check
}

func newMemorySynthetics() *memorySynthetics {
	return &memorySynthetics{checks: map[int64]synthetic.Check{}}
}

func (m *memorySynthetics) Checks(context.Context) ([]synthetic.Check, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []synthetic.Check{}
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

func (m *memorySynthetics) CreateCheck(_ context.Context, c synthetic.Check) (synthetic.Check, error) {
	c.Normalise()
	if err := c.Validate(); err != nil {
		return synthetic.Check{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	c.ID = m.next
	m.checks[c.ID] = c
	return c, nil
}

func (m *memorySynthetics) UpdateCheck(_ context.Context, c synthetic.Check) (synthetic.Check, error) {
	c.Normalise()
	if err := c.Validate(); err != nil {
		return synthetic.Check{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.checks[c.ID]; !ok {
		return synthetic.Check{}, model.ErrNotFound
	}
	m.checks[c.ID] = c
	return c, nil
}

func (m *memorySynthetics) DeleteCheck(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.checks[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.checks, id)
	return nil
}

type stubRunner struct{ ran []int64 }

func (s *stubRunner) RunOne(_ context.Context, c synthetic.Check) synthetic.Result {
	s.ran = append(s.ran, c.ID)
	return synthetic.Result{At: time.Now(), OK: true, Status: 200, DurationMs: 12}
}

func syntheticHarness(t *testing.T) (*authHarness, *memorySynthetics, *stubRunner) {
	t.Helper()
	store, runner := newMemorySynthetics(), &stubRunner{}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.Synthetics = store
		o.SyntheticRunner = runner
	})
	return h, store, runner
}

const checkBody = `{"name":"shop up","url":"https://shop.example.com/health","interval_seconds":60,"enabled":true}`

func TestSynthetics_AdminCreatesRunsAndDeletes(t *testing.T) {
	h, store, runner := syntheticHarness(t)
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetics", checkBody, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(store.checks) != 1 || store.checks[1].Service != synthetic.DefaultService {
		t.Fatalf("stored = %+v", store.checks)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/synthetics/1/run", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) || len(runner.ran) != 1 {
		t.Fatalf("run: status = %d, body = %s, ran = %v", rec.Code, rec.Body, runner.ran)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/synthetics", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "shop up") {
		t.Fatalf("list: status = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/synthetics/1", "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent || len(store.checks) != 0 {
		t.Fatalf("delete: status = %d, left = %d", rec.Code, len(store.checks))
	}
}

func TestSynthetics_AnEditorMayReadButNotPointTheServerAnywhere(t *testing.T) {
	h, store, _ := syntheticHarness(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/synthetics", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("list: status = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetics", checkBody, withSession(token, csrf)); rec.Code != http.StatusForbidden {
		t.Fatalf("create by an editor: status = %d, want 403", rec.Code)
	}
	if len(store.checks) != 0 {
		t.Fatal("an editor's check was stored")
	}
}

func TestSynthetics_RefusesAnInvalidCheck(t *testing.T) {
	h, _, _ := syntheticHarness(t)
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/synthetics",
		`{"name":"x","url":"https://x.example.com","method":"POST","interval_seconds":60}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a POST check: status = %d, want 400 (%s)", rec.Code, rec.Body)
	}
}
