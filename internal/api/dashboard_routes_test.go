package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sirius-io/sirius/internal/api"
	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

type memoryDashboards struct {
	mu   sync.Mutex
	next int64
	rows map[int64]model.Dashboard
}

func (m *memoryDashboards) Dashboards(_ context.Context, viewer int64) ([]model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Dashboard{}
	for id := int64(1); id <= m.next; id++ {
		if d, ok := m.rows[id]; ok && (d.OwnerID == viewer || d.Shared) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memoryDashboards) Dashboard(_ context.Context, id int64) (model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.rows[id]
	if !ok {
		return model.Dashboard{}, model.ErrNotFound
	}
	return d, nil
}

func (m *memoryDashboards) CreateDashboard(_ context.Context, d model.Dashboard) (model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	d.ID = m.next
	m.rows[d.ID] = d
	return d, nil
}

func (m *memoryDashboards) UpdateDashboard(_ context.Context, d model.Dashboard) (model.Dashboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[d.ID] = d
	return d, nil
}

func (m *memoryDashboards) DeleteDashboard(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, id)
	return nil
}

func TestDashboards_OwnerBuildsSharesAndOthersOnlyRead(t *testing.T) {
	store := &memoryDashboards{rows: map[int64]model.Dashboard{}}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.Dashboards = store })
	owner, ownerCSRF := h.seed(t, "viewer@example.com", auth.RoleViewer)
	other, otherCSRF := h.seed(t, "other@example.com", auth.RoleEditor)
	admin, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)

	// Even a viewer builds their own: a dashboard grants nothing.
	rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards",
		`{"name":" checkout ","owner_id":999,"panels":[{"kind":"red","service":"checkout","signal":"latency"}]}`, withSession(owner, ownerCSRF))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var created model.Dashboard
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Name != "checkout" || created.OwnerID == 999 || created.OwnerID == 0 {
		t.Fatalf("created = %+v, want a trimmed name and the session's owner", created)
	}
	path := "/api/v1/dashboards/" + strconv.FormatInt(created.ID, 10)

	// Private: somebody else is told it does not exist.
	if rec := request(t, h.handler, http.MethodGet, path, "", withSession(other, otherCSRF)); rec.Code != http.StatusNotFound {
		t.Errorf("another's private dashboard = %d, want 404", rec.Code)
	}

	rec = request(t, h.handler, http.MethodPut, path, `{"name":"checkout","shared":true,"panels":[]}`, withSession(owner, ownerCSRF))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"shared":true`) {
		t.Fatalf("share = %d %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/dashboards", "", withSession(other, otherCSRF)); !strings.Contains(rec.Body.String(), `"checkout"`) {
		t.Errorf("a shared dashboard is not listed for others: %s", rec.Body)
	}
	if rec := request(t, h.handler, http.MethodPut, path, `{"name":"mine now","panels":[]}`, withSession(other, otherCSRF)); rec.Code != http.StatusForbidden {
		t.Errorf("another changing it = %d, want 403", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodDelete, path, "", withSession(other, otherCSRF)); rec.Code != http.StatusForbidden {
		t.Errorf("an editor deleting it = %d, want 403", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards", `{"name":"x","panels":[{"kind":"pie"}]}`, withSession(owner, ownerCSRF)); rec.Code != http.StatusBadRequest {
		t.Errorf("a panel it cannot draw = %d, want 400", rec.Code)
	}
	// An administrator clears one left behind.
	if rec := request(t, h.handler, http.MethodDelete, path, "", withSession(admin, adminCSRF)); rec.Code != http.StatusNoContent {
		t.Errorf("an admin deleting a shared one = %d, want 204", rec.Code)
	}
}
