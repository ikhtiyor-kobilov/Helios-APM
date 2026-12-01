package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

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

type fakeRUMReader struct{ lastFilter rum.Filter }

func (f *fakeRUMReader) Summaries(_ context.Context, apps []string, _, _ time.Time) (map[string]rum.Summary, error) {
	out := map[string]rum.Summary{}
	for _, a := range apps {
		out[a] = rum.Summary{Sessions: 7, PageViews: 21}
	}
	return out, nil
}
func (f *fakeRUMReader) Overview(_ context.Context, flt rum.Filter) (rum.Overview, error) {
	f.lastFilter = flt
	return rum.Overview{Summary: rum.Summary{App: flt.App, Sessions: 7}}, nil
}
func (f *fakeRUMReader) Pages(context.Context, rum.Filter, bool, int) ([]rum.PageRow, error) {
	return []rum.PageRow{{Route: "/orders/{id}", Views: 3}}, nil
}
func (f *fakeRUMReader) Errors(context.Context, rum.Filter, int) ([]rum.ErrorGroup, error) {
	return []rum.ErrorGroup{{Fingerprint: "42", Count: 2}}, nil
}
func (f *fakeRUMReader) ErrorDetail(_ context.Context, _ rum.Filter, fp uint64) (rum.ErrorDetail, bool, error) {
	return rum.ErrorDetail{Group: rum.ErrorGroup{Fingerprint: "42"}}, fp == 42, nil
}
func (f *fakeRUMReader) Requests(context.Context, rum.Filter, int) ([]rum.RequestRow, error) {
	return []rum.RequestRow{}, nil
}
func (f *fakeRUMReader) Sessions(context.Context, rum.Filter, bool, int) ([]rum.SessionRow, error) {
	return []rum.SessionRow{}, nil
}
func (f *fakeRUMReader) Session(_ context.Context, _ rum.Filter, id string) (rum.Session, bool, error) {
	return rum.Session{Session: rum.SessionRow{ID: id}, Timeline: []rum.TimelineItem{}}, id == "s-1", nil
}
func (f *fakeRUMReader) Environments(context.Context, rum.Filter) (rum.Environments, error) {
	return rum.Environments{}, nil
}
func (f *fakeRUMReader) AppStarts(context.Context, rum.Filter) ([]rum.AppStartRow, error) {
	return []rum.AppStartRow{}, nil
}

func TestRUMRead_ResolvesTheAppAndItsSlices(t *testing.T) {
	store := &memoryRUMApps{apps: map[int64]rum.App{
		1: {ID: 1, Name: "shop-web", Platform: rum.PlatformWeb, Enabled: true},
		2: {ID: 2, Name: "shop-android", Platform: rum.PlatformAndroid, Enabled: true},
	}, nextID: 2}
	reader := &fakeRUMReader{}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.RUMApps, o.RUMReader = store, reader })
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	viewer := withSession(token, csrf)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/summary", "", viewer)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"platform":"android"`) ||
		!strings.Contains(rec.Body.String(), `"sessions":7`) {
		t.Fatalf("summary = %d %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/rum/overview?app=shop-web&browser=Firefox&route=%2Fcart&version=2.4.1", "", viewer)
	if rec.Code != http.StatusOK || reader.lastFilter.Browser != "Firefox" || reader.lastFilter.Route != "/cart" ||
		reader.lastFilter.AppVersion != "2.4.1" || !strings.Contains(rec.Body.String(), `"platform":"web"`) {
		t.Fatalf("overview = %d %s, filter %+v", rec.Code, rec.Body, reader.lastFilter)
	}

	for path, want := range map[string]int{
		"/api/v1/rum/overview":                          http.StatusBadRequest,
		"/api/v1/rum/overview?app=nobody":               http.StatusNotFound,
		"/api/v1/rum/errors/42?app=shop-web":            http.StatusOK,
		"/api/v1/rum/errors/7?app=shop-web":             http.StatusNotFound,
		"/api/v1/rum/errors/abc?app=shop-web":           http.StatusBadRequest,
		"/api/v1/rum/sessions/s-1?app=shop-web":         http.StatusOK,
		"/api/v1/rum/sessions/s-9?app=shop-web":         http.StatusNotFound,
		"/api/v1/rum/app-starts?app=shop-web":           http.StatusBadRequest,
		"/api/v1/rum/app-starts?app=shop-android":       http.StatusOK,
		"/api/v1/rum/pages?app=shop-web":                http.StatusOK,
		"/api/v1/rum/requests?app=shop-web":             http.StatusOK,
		"/api/v1/rum/environments?app=shop-web":         http.StatusOK,
		"/api/v1/rum/sessions?app=shop-web&errors=true": http.StatusOK,
	} {
		if rec := request(t, h.handler, http.MethodGet, path, "", viewer); rec.Code != want {
			t.Errorf("%s = %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
	}
}

func TestRUMApps_ScopedViewerSeesOnlyTheirApps(t *testing.T) {
	store := &memoryRUMApps{apps: map[int64]rum.App{
		1: {ID: 1, Name: "shop-web", Platform: rum.PlatformWeb, Enabled: true},
		2: {ID: 2, Name: "payroll-web", Platform: rum.PlatformWeb, Enabled: true},
	}, nextID: 2}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.RUMApps = store })
	token, csrf := h.scopedSession(t, "guest@example.com", "shop-web")
	guest := withSession(token, csrf)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/apps", "", guest)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"shop-web"`) ||
		strings.Contains(rec.Body.String(), "payroll-web") {
		t.Fatalf("scoped list = %d %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/rum/apps/1", "", guest); rec.Code != http.StatusOK {
		t.Errorf("own app = %d, want 200", rec.Code)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/rum/apps/2", "", guest)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "payroll") {
		t.Errorf("foreign app = %d %s, want a bare 404", rec.Code, rec.Body)
	}
}
