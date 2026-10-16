package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

type recordingActivity struct{ asked model.DatabaseActivityFilter }

func (a *recordingActivity) DatabaseActivity(_ context.Context, f model.DatabaseActivityFilter) (model.DatabaseActivity, error) {
	a.asked = f
	return model.DatabaseActivity{Collected: true, Samples: 4, WaitStates: []model.WaitState{{Type: "Lock", Event: "transactionid", Samples: 4, Share: 1}}}, nil
}

func newActivityServer(t *testing.T) (*authHarness, *recordingActivity) {
	t.Helper()
	a := &recordingActivity{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) { opts.DatabaseActivity = a })
	return h, a
}

func TestDatabaseActivity_ReadsOneDatabase(t *testing.T) {
	h, a := newActivityServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/databases/orders-db/activity?range=1h&env=production", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var got model.DatabaseActivity
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.WaitStates) != 1 {
		t.Fatalf("body = %s (%v)", rec.Body, err)
	}
	if a.asked.Name != "orders-db" || a.asked.Environment != "production" {
		t.Errorf("asked %+v", a.asked)
	}
}

// Another team's statements are in a database's activity, so a scoped reader
// gets it only for a database filed under their own services.
func TestDatabaseActivity_AScopedReaderNeedsTheDatabaseInScope(t *testing.T) {
	h, _ := newActivityServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")
	rec := request(t, h.handler, http.MethodGet, "/api/v1/databases/orders-db/activity", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/databases/checkout/activity", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Errorf("a database in scope: status = %d, want 200", rec.Code)
	}
}
