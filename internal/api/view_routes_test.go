package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

/*
 * Saved views, tested for the one thing an API layer can get badly wrong here:
 * whose views these are. The owner comes from the session, so a body that
 * names somebody else must change nothing.
 */

func TestViews_SaveListAndDelete(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/views",
		`{"name":"payment errors","route":"/logs","query":"?level=error&service=payments"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var saved model.SavedView
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The leading '?' is not part of a query string once it is stored, and a
	// console that pasted it back would produce "??level=error".
	if saved.Query != "level=error&service=payments" {
		t.Fatalf("stored query = %q", saved.Query)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/views?route=/logs", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Views []model.SavedView `json:"views"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Views) != 1 || list.Views[0].Name != "payment errors" {
		t.Fatalf("views = %+v", list.Views)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/views/"+itoa(saved.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body)
	}
}

// Saving the same name twice is the console's one button pressed twice, and it
// must not leave two rows nobody can tell apart.
func TestViews_SavingTheSameNameReplacesIt(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	for _, query := range []string{"level=error", "level=warn"} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/views",
			`{"name":"mine","route":"/logs","query":"`+query+`"}`, withSession(token, csrf))
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/views", "", withSession(token, csrf))
	var list struct {
		Views []model.SavedView `json:"views"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Views) != 1 || list.Views[0].Query != "level=warn" {
		t.Fatalf("views = %+v", list.Views)
	}
}

func TestViews_AreNotVisibleToAnotherPerson(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	mine, mineCSRF := h.seed(t, "mine@example.com", auth.RoleViewer)
	theirs, theirsCSRF := h.seed(t, "theirs@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/views",
		`{"name":"mine","route":"/logs","query":"level=error"}`, withSession(mine, mineCSRF))
	var saved model.SavedView
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/views", "", withSession(theirs, theirsCSRF))
	var list struct {
		Views []model.SavedView `json:"views"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Views) != 0 {
		t.Fatalf("another person's views were listed: %+v", list.Views)
	}

	// Deleting somebody else's view is a 404, not a 403: a 403 confirms it.
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/views/"+itoa(saved.ID), "",
		withSession(theirs, theirsCSRF))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// The owner is not an input at all. The field is unexported from JSON, so a
// body that names one is refused before the handler runs — which is a stronger
// guarantee than overwriting it, and worth asserting so a later "convenience"
// tag cannot quietly open the hole.
func TestViews_CannotBeSavedForSomebodyElse(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	mine, mineCSRF := h.seed(t, "mine@example.com", auth.RoleViewer)
	theirs, theirsCSRF := h.seed(t, "theirs@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/views",
		`{"name":"planted","route":"/logs","query":"level=error","user_id":999}`,
		withSession(mine, mineCSRF))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/views", "", withSession(theirs, theirsCSRF))
	if body := rec.Body.String(); contains(body, "planted") {
		t.Fatalf("the view landed on another account: %s", body)
	}
}

func TestViews_RejectARouteThatLeavesTheConsole(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	for _, route := range []string{"//evil.example", "https://evil.example", "logs"} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/views",
			`{"name":"x","route":"`+route+`","query":""}`, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("route %q = %d, want 400", route, rec.Code)
		}
	}
}
