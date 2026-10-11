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

type memoryTransactionRules struct {
	mu     sync.Mutex
	rows   []model.TransactionRule
	nextID int64
}

func (m *memoryTransactionRules) TransactionRules(context.Context) ([]model.TransactionRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.TransactionRule{}, m.rows...), nil
}

func (m *memoryTransactionRules) CreateTransactionRule(_ context.Context, rule model.TransactionRule) (model.TransactionRule, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return model.TransactionRule{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, row := range m.rows {
		if row.Service == rule.Service && row.Pattern == rule.Pattern {
			return row, nil
		}
	}
	m.nextID++
	rule.ID = m.nextID
	m.rows = append(m.rows, rule)
	return rule, nil
}

func (m *memoryTransactionRules) DeleteTransactionRule(_ context.Context, id int64) error {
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

func newRulesServer(t *testing.T) (*authHarness, *memoryTransactionRules) {
	t.Helper()
	rules := &memoryTransactionRules{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) { opts.TransactionRules = rules })
	return h, rules
}

func TestTransactionRules_CreateListDeleteAndTheListObeysThem(t *testing.T) {
	h, _ := newRulesServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/transaction-rules",
		`{"service":"webshop","pattern":"GET /api/health","note":"load balancer probe","created_by":999}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.TransactionRule
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if saved.CreatedBy == nil || *saved.CreatedBy == 999 {
		t.Errorf("the author came from the body: %v", saved.CreatedBy)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/transactions", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("transactions status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := h.testStore.transactionFilter.Exclude; len(got) != 1 || got[0].Pattern != "GET /api/health" {
		t.Errorf("the rules did not reach the store: %+v", got)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/transaction-rules", "", withSession(token, csrf))
	var list struct {
		Rules []model.TransactionRule `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Rules) != 1 {
		t.Fatalf("rules = %s (%v)", rec.Body, err)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/transaction-rules/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/transaction-rules/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("second delete status = %d, want 404", rec.Code)
	}
}

func TestTransactionRules_AnEveryTransactionPatternIsRefused(t *testing.T) {
	h, _ := newRulesServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/transaction-rules", `{"pattern":"**"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400; body = %s", rec.Code, rec.Body)
	}
}

func TestTransactionRules_AViewerCannotWriteThem(t *testing.T) {
	h, _ := newRulesServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/transaction-rules", `{"pattern":"GET /x"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// A scoped editor may exclude their own service's transactions and nobody
// else's, and may not write a rule that reaches every team's list.
func TestTransactionRules_AScopedEditorIsHeldToTheirServices(t *testing.T) {
	h, rules := newRulesServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")

	for body, want := range map[string]int{
		`{"service":"checkout","pattern":"GET /health"}`: http.StatusCreated,
		`{"service":"payment","pattern":"GET /health"}`:  http.StatusNotFound,
		`{"pattern":"GET /health"}`:                      http.StatusBadRequest,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/transaction-rules", body, withSession(token, csrf))
		if rec.Code != want {
			t.Errorf("%s: status = %d, want %d; body = %s", body, rec.Code, want, rec.Body)
		}
	}

	other, _ := rules.CreateTransactionRule(context.Background(), model.TransactionRule{Service: "payment", Pattern: "GET /x"})
	rec := request(t, h.handler, http.MethodGet, "/api/v1/transaction-rules", "", withSession(token, csrf))
	var list struct {
		Rules []model.TransactionRule `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, rule := range list.Rules {
		if rule.Service == "payment" {
			t.Errorf("a scoped caller sees another team's rule: %+v", rule)
		}
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/transaction-rules/"+itoa(other.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("deleting another team's rule: status = %d, want 404", rec.Code)
	}
}
