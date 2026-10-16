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

type memoryJourneys struct {
	mu     sync.Mutex
	rows   []model.Journey
	nextID int64
	asked  model.JourneyFilter
}

func (m *memoryJourneys) Journeys(context.Context) ([]model.Journey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.Journey{}, m.rows...), nil
}

func (m *memoryJourneys) Journey(_ context.Context, id int64) (model.Journey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.rows {
		if j.ID == id {
			return j, nil
		}
	}
	return model.Journey{}, model.ErrNotFound
}

func (m *memoryJourneys) CreateJourney(_ context.Context, j model.Journey) (model.Journey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	j.ID = m.nextID
	m.rows = append(m.rows, j)
	return j, nil
}

func (m *memoryJourneys) DeleteJourney(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, j := range m.rows {
		if j.ID == id {
			m.rows = append(m.rows[:i], m.rows[i+1:]...)
			return nil
		}
	}
	return model.ErrNotFound
}

func (m *memoryJourneys) JourneyFunnel(_ context.Context, j model.Journey, f model.JourneyFilter) (model.Funnel, error) {
	m.asked = f
	return model.Funnel{Journey: j, Range: f.Range, Steps: model.FunnelFromLevels(j.Steps, map[int]uint64{1: 3, 2: 1})}, nil
}

func newJourneysServer(t *testing.T) (*authHarness, *memoryJourneys) {
	t.Helper()
	journeys := &memoryJourneys{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) {
		opts.Journeys = journeys
		opts.JourneyFunnels = journeys
	})
	return h, journeys
}

const buyJourney = `{"name":"Buy","steps":[{"service":"checkout","transaction":"GET /cart"},{"service":"checkout","transaction":"POST /pay"}]}`

func TestJourneys_CreateReadTheFunnelDelete(t *testing.T) {
	h, journeys := newJourneysServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/journeys", buyJourney, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.Journey
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.WindowMinutes != model.DefaultJourneyWindow || saved.CreatedBy == nil {
		t.Errorf("saved = %+v", saved)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/journeys/"+itoa(saved.ID)+"/funnel?range=6h&env=production", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("funnel status = %d, body = %s", rec.Code, rec.Body)
	}
	var funnel model.Funnel
	_ = json.Unmarshal(rec.Body.Bytes(), &funnel)
	if len(funnel.Steps) != 2 || funnel.Steps[0].Users != 4 || funnel.Steps[1].Users != 1 {
		t.Errorf("funnel = %+v", funnel)
	}
	if journeys.asked.Environment != "production" || len(journeys.asked.UserAttributes) == 0 {
		t.Errorf("the funnel was asked %+v", journeys.asked)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/journeys/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/journeys/"+itoa(saved.ID)+"/funnel", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a deleted journey's funnel: status = %d, want 404", rec.Code)
	}
}

func TestJourneys_RefusesWhatIsNotAFunnel(t *testing.T) {
	h, _ := newJourneysServer(t)
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/journeys",
		`{"name":"x","steps":[{"service":"checkout","transaction":"GET /cart"}]}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("one step: status = %d, want 400", rec.Code)
	}
}

func TestJourneys_AViewerCannotDefineOne(t *testing.T) {
	h, _ := newJourneysServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/journeys", buyJourney, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// A journey through another team's service is another team's customers.
func TestJourneys_AScopedCallerSeesOnlyJourneysWhollyTheirs(t *testing.T) {
	h, journeys := newJourneysServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/journeys",
		`{"name":"Cross","steps":[{"service":"checkout","transaction":"GET /cart"},{"service":"payment","transaction":"POST /charge"}]}`,
		withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a journey through another team's service: status = %d, want 404", rec.Code)
	}

	cross, _ := journeys.CreateJourney(context.Background(), model.Journey{Name: "Cross", Steps: []model.JourneyStep{
		{Service: "checkout", Transaction: "GET /cart"}, {Service: "payment", Transaction: "POST /charge"},
	}})
	rec = request(t, h.handler, http.MethodGet, "/api/v1/journeys", "", withSession(token, csrf))
	var list struct {
		Journeys []model.Journey `json:"journeys"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Journeys) != 0 {
		t.Errorf("a scoped caller sees %+v", list.Journeys)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/journeys/"+itoa(cross.ID)+"/funnel", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("another team's funnel: status = %d, want 404", rec.Code)
	}
}
