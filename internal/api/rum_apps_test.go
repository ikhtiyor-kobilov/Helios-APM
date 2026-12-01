package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/rum"
)

type memoryRUMApps struct {
	mu     sync.Mutex
	apps   map[int64]rum.App
	nextID int64
}

func (m *memoryRUMApps) RUMApps(context.Context) ([]rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []rum.App{}
	for id := int64(1); id <= m.nextID; id++ {
		if a, ok := m.apps[id]; ok {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *memoryRUMApps) RUMApp(_ context.Context, id int64) (rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[id]
	if !ok {
		return rum.App{}, model.ErrNotFound
	}
	return a, nil
}

func (m *memoryRUMApps) ConsoleRUMApp(context.Context) (rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.apps {
		if a.Console {
			return a, nil
		}
	}
	return rum.App{}, model.ErrNotFound
}

func (m *memoryRUMApps) save(a rum.App) (rum.App, error) {
	for _, other := range m.apps {
		if other.ID != a.ID && other.Name == a.Name {
			return rum.App{}, model.ErrConflict
		}
	}
	if a.Console {
		for id, other := range m.apps {
			other.Console = false
			m.apps[id] = other
		}
	}
	m.apps[a.ID] = a
	return a, nil
}

func (m *memoryRUMApps) CreateRUMApp(_ context.Context, a rum.App) (rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	a.ID = m.nextID
	saved, err := m.save(a)
	if err != nil {
		m.nextID--
	}
	return saved, err
}

func (m *memoryRUMApps) UpdateRUMApp(_ context.Context, a rum.App) (rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.save(a)
}

func (m *memoryRUMApps) RotateRUMKey(_ context.Context, id int64, key string) (rum.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[id]
	if !ok {
		return rum.App{}, model.ErrNotFound
	}
	a.PublicKey = key
	m.apps[id] = a
	return a, nil
}

func (m *memoryRUMApps) DeleteRUMApp(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.apps[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.apps, id)
	return nil
}

func TestRUMApps_CreateValidateRotateAndConsole(t *testing.T) {
	store := &memoryRUMApps{apps: map[int64]rum.App{}}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.RUMApps = store })
	adminToken, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)
	admin := withSession(adminToken, adminCSRF)
	viewerToken, viewerCSRF := h.seed(t, "viewer@example.com", auth.RoleViewer)
	viewer := withSession(viewerToken, viewerCSRF)

	// Nothing claims the console yet: the agent stays off.
	rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/console", "", viewer)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false}` {
		t.Fatalf("console with no app = %d %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/rum/apps",
		`{"name":"helios-console","platform":"web","allowed_origins":["https://APM.example.com/"],"sample_rate":0.5,"console":true}`, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	var created rum.App
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !rum.LooksLikeKey(created.PublicKey) || !created.Enabled || created.CreatedBy == "" ||
		len(created.AllowedOrigins) != 1 || created.AllowedOrigins[0] != "https://apm.example.com" {
		t.Fatalf("created = %+v", created)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/rum/console", "", viewer)
	var console struct {
		Enabled    bool    `json:"enabled"`
		App        string  `json:"app"`
		Key        string  `json:"key"`
		SampleRate float64 `json:"sample_rate"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &console); err != nil {
		t.Fatal(err)
	}
	if !console.Enabled || console.App != "helios-console" || console.Key != created.PublicKey || console.SampleRate != 0.5 {
		t.Fatalf("console = %+v", console)
	}

	for name, body := range map[string]string{
		"no name":          `{"platform":"web"}`,
		"bad platform":     `{"name":"x","platform":"tv"}`,
		"origin with path": `{"name":"x","platform":"web","allowed_origins":["https://a.example/app"]}`,
		"rate above one":   `{"name":"x","platform":"web","sample_rate":2}`,
		"console on phone": `{"name":"x","platform":"android","console":true}`,
	} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/rum/apps", body, admin); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/rum/apps",
		`{"name":"helios-console","platform":"web"}`, admin); rec.Code != http.StatusConflict {
		t.Errorf("a taken name = %d, want 409", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/rum/apps",
		`{"name":"shop","platform":"web"}`, viewer); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer created an app: %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/apps", "", viewer); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"helios-console"`) {
		t.Errorf("viewer list = %d %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodPatch, "/api/v1/rum/apps/1", `{"enabled":false}`, admin)
	if rec.Code != http.StatusOK || store.apps[1].Enabled || store.apps[1].SampleRate != 0.5 {
		t.Fatalf("patch = %d %s; stored %+v", rec.Code, rec.Body, store.apps[1])
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/console", "", viewer); !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Errorf("a disabled console app still started the agent: %s", rec.Body)
	}
	if rec := request(t, h.handler, http.MethodPatch, "/api/v1/rum/apps/1", `{"sample_rate":0}`, admin); rec.Code != http.StatusBadRequest {
		t.Errorf("sample_rate 0 = %d, want 400", rec.Code)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/rum/apps/1/rotate-key", "", admin)
	if rec.Code != http.StatusOK || store.apps[1].PublicKey == created.PublicKey || !rum.LooksLikeKey(store.apps[1].PublicKey) {
		t.Fatalf("rotate = %d; key %q", rec.Code, store.apps[1].PublicKey)
	}

	if rec := request(t, h.handler, http.MethodDelete, "/api/v1/rum/apps/1", "", admin); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/apps/1", "", admin); rec.Code != http.StatusNotFound {
		t.Errorf("deleted app read = %d, want 404", rec.Code)
	}
}
