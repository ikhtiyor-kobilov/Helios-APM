package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

type memoryErrorRules struct {
	mu     sync.Mutex
	rows   []model.ErrorRule
	nextID int64
}

func (m *memoryErrorRules) ErrorRules(context.Context) ([]model.ErrorRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.ErrorRule{}, m.rows...), nil
}

func (m *memoryErrorRules) CreateErrorRule(_ context.Context, rule model.ErrorRule) (model.ErrorRule, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return model.ErrorRule{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	rule.ID = m.nextID
	m.rows = append(m.rows, rule)
	return rule, nil
}

func (m *memoryErrorRules) DeleteErrorRule(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, row := range m.rows {
		if row.ID == id {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return model.ErrNotFound
}

func newErrorRulesServer(t *testing.T) (*authHarness, *memoryErrorRules) {
	t.Helper()
	rules := &memoryErrorRules{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) { opts.ErrorRules = rules })
	return h, rules
}

func TestErrorRules_CreateListDelete(t *testing.T) {
	h, _ := newErrorRulesServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/error-rules",
		`{"kind":"http_status","match":"404","note":"a lookup that finds no one","created_by":999}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.ErrorRule
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if saved.CreatedBy == nil || *saved.CreatedBy == 999 {
		t.Errorf("the author came from the body: %v", saved.CreatedBy)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/error-rules", "", withSession(token, csrf))
	var list struct {
		Rules []model.ErrorRule `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Rules) != 1 {
		t.Fatalf("rules = %s (%v)", rec.Body, err)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/error-rules/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/error-rules/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("second delete status = %d, want 404", rec.Code)
	}
}

func TestErrorRules_RefusesWhatIsNotARule(t *testing.T) {
	h, _ := newErrorRulesServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	for _, body := range []string{
		`{"kind":"http_status","match":"teapot"}`,
		`{"kind":"exception","match":"*"}`,
		`{"kind":"log","match":"x"}`,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/error-rules", body, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestErrorRules_AViewerCannotWriteThem(t *testing.T) {
	h, _ := newErrorRulesServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/error-rules", `{"kind":"http_status","match":"404"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// A rule for every service changes every team's error rate, so a scoped
// editor may only write rules for their own services, and sees only those.
func TestErrorRules_AScopedEditorIsHeldToTheirServices(t *testing.T) {
	h, rules := newErrorRulesServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")

	for body, want := range map[string]int{
		`{"service":"checkout","kind":"http_status","match":"404"}`: http.StatusCreated,
		`{"service":"payment","kind":"http_status","match":"404"}`:  http.StatusNotFound,
		`{"kind":"http_status","match":"404"}`:                      http.StatusBadRequest,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/error-rules", body, withSession(token, csrf))
		if rec.Code != want {
			t.Errorf("%s: status = %d, want %d; body = %s", body, rec.Code, want, rec.Body)
		}
	}

	other, _ := rules.CreateErrorRule(context.Background(), model.ErrorRule{Service: "payment", Kind: model.ErrorRuleHTTPStatus, Match: "409"})
	rec := request(t, h.handler, http.MethodGet, "/api/v1/error-rules", "", withSession(token, csrf))
	var list struct {
		Rules []model.ErrorRule `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, rule := range list.Rules {
		if rule.Service == "payment" {
			t.Errorf("a scoped caller sees another team's rule: %+v", rule)
		}
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/error-rules/"+itoa(other.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("deleting another team's rule: status = %d, want 404", rec.Code)
	}
}
