package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

type memorySessions struct {
	mu     sync.Mutex
	rows   []model.DiagnosticSession
	nextID int64
}

func (m *memorySessions) DiagnosticSessions(context.Context, time.Time) ([]model.DiagnosticSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.DiagnosticSession{}, m.rows...), nil
}

func (m *memorySessions) StartDiagnosticSession(_ context.Context, s model.DiagnosticSession) (model.DiagnosticSession, error) {
	if err := s.Validate(); err != nil {
		return model.DiagnosticSession{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	s.ID = m.nextID
	s.StartsAt = time.Now()
	s.EndsAt = s.StartsAt.Add(time.Duration(s.Minutes) * time.Minute)
	m.rows = append(m.rows, s)
	return s, nil
}

func (m *memorySessions) StopDiagnosticSession(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id && m.rows[i].EndsAt.After(time.Now()) {
			m.rows[i].EndsAt = time.Now()
			return nil
		}
	}
	return model.ErrNotFound
}

func newSessionsServer(t *testing.T) (*authHarness, *memorySessions) {
	t.Helper()
	sessions := &memorySessions{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) {
		opts.DiagnosticSessions = sessions
		opts.SamplingEnabled = true
	})
	return h, sessions
}

func TestDiagnosticSessions_StartListStop(t *testing.T) {
	h, sessions := newSessionsServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/diagnostic-sessions",
		`{"service":"checkout","transaction":"POST /checkout","minutes":15,"ends_at":"2099-01-01T00:00:00Z"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("start status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.DiagnosticSession
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.EndsAt.Year() == 2099 || saved.CreatedBy == nil {
		t.Errorf("the body chose the window or no author was recorded: %+v", saved)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/diagnostic-sessions", "", withSession(token, csrf))
	var list struct {
		Sessions []model.DiagnosticSession `json:"sessions"`
		Sampling bool                      `json:"sampling"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Sessions) != 1 || !list.Sampling {
		t.Fatalf("list = %s (%v)", rec.Body, err)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/diagnostic-sessions/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("stop status = %d, body = %s", rec.Code, rec.Body)
	}
	if sessions.rows[0].EndsAt.After(time.Now()) {
		t.Error("a stopped session still runs")
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/diagnostic-sessions/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("second stop status = %d, want 404", rec.Code)
	}
}

func TestDiagnosticSessions_RefusesOneThatWouldNotEnd(t *testing.T) {
	h, _ := newSessionsServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	for _, body := range []string{
		`{"service":"checkout","transaction":"POST /checkout","minutes":0}`,
		`{"service":"checkout","transaction":"POST /checkout","minutes":600}`,
		`{"service":"checkout","minutes":15}`,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/diagnostic-sessions", body, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestDiagnosticSessions_AViewerCannotStartOne(t *testing.T) {
	h, _ := newSessionsServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/diagnostic-sessions",
		`{"service":"checkout","transaction":"POST /checkout","minutes":15}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

func TestDiagnosticSessions_AScopedEditorIsHeldToTheirServices(t *testing.T) {
	h, sessions := newSessionsServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/diagnostic-sessions",
		`{"service":"payment","transaction":"POST /charge","minutes":15}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("another team's service: status = %d, want 404", rec.Code)
	}

	other, _ := sessions.StartDiagnosticSession(context.Background(),
		model.DiagnosticSession{Service: "payment", Transaction: "POST /charge", Minutes: 5})
	rec = request(t, h.handler, http.MethodGet, "/api/v1/diagnostic-sessions", "", withSession(token, csrf))
	var list struct {
		Sessions []model.DiagnosticSession `json:"sessions"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Sessions) != 0 {
		t.Errorf("a scoped caller sees another team's session: %+v", list.Sessions)
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/diagnostic-sessions/"+itoa(other.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("stopping another team's session: status = %d, want 404", rec.Code)
	}
}
