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

type memoryThresholds struct {
	mu   sync.Mutex
	rows []model.TransactionThresholds
}

func (m *memoryThresholds) TransactionThresholds(context.Context) ([]model.TransactionThresholds, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.TransactionThresholds{}, m.rows...), nil
}

func (m *memoryThresholds) SetTransactionThresholds(_ context.Context, t model.TransactionThresholds) (model.TransactionThresholds, error) {
	t.Normalize()
	if err := t.Validate(); err != nil {
		return model.TransactionThresholds{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].Service == t.Service && m.rows[i].Name == t.Name {
			m.rows[i] = t
			return t, nil
		}
	}
	m.rows = append(m.rows, t)
	return t, nil
}

func (m *memoryThresholds) DeleteTransactionThresholds(_ context.Context, service, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].Service == service && m.rows[i].Name == name {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return model.ErrNotFound
}

func newThresholdServer(t *testing.T) (*authHarness, *memoryThresholds) {
	t.Helper()
	store := &memoryThresholds{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) { opts.TransactionThresholds = store })
	return h, store
}

func TestTransactionThresholds_SetGradeAndDelete(t *testing.T) {
	h, _ := newThresholdServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/transaction-thresholds",
		`{"service":"gateway","name":"POST /checkout","slow_ms":800,"very_slow_ms":2000,"stalled_ms":5000,"updated_by":999}`,
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("set status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.TransactionThresholds
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if saved.UpdatedBy == nil || *saved.UpdatedBy == 999 {
		t.Errorf("the author came from the body: %v", saved.UpdatedBy)
	}

	// The list and one transaction's series are both graded with them.
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/transactions", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("transactions status = %d", rec.Code)
	}
	if got := h.testStore.transactionFilter.Thresholds; len(got) != 1 || got[0].SlowMs != 800 {
		t.Errorf("the thresholds did not reach the list: %+v", got)
	}
	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/transactions/series?service=gateway&name=POST%20%2Fcheckout", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("series status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := h.testStore.transactionSeriesFilter.Thresholds; got == nil || got.StalledMs != 5000 {
		t.Errorf("the thresholds did not reach the series: %+v", got)
	}

	rec = request(t, h.handler, http.MethodDelete,
		"/api/v1/transaction-thresholds?service=gateway&name=POST%20%2Fcheckout", "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestTransactionThresholds_RefusesOutOfOrderThresholds(t *testing.T) {
	h, _ := newThresholdServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodPut, "/api/v1/transaction-thresholds",
		`{"service":"gateway","name":"GET /","slow_ms":900,"very_slow_ms":100,"stalled_ms":5000}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestTransactionThresholds_AScopedEditorIsHeldToTheirServices(t *testing.T) {
	h, _ := newThresholdServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")
	rec := request(t, h.handler, http.MethodPut, "/api/v1/transaction-thresholds",
		`{"service":"payment","name":"POST /charge","slow_ms":100,"very_slow_ms":200,"stalled_ms":300}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("another team's transaction: status = %d, want 404", rec.Code)
	}
}
