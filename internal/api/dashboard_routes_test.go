package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

/*
 * Dashboards, tested for the three things this layer can get badly wrong:
 * whose dashboard it is, what a panel is allowed to ask for, and whether a
 * dashboard survives a round trip unchanged — a builder that loses a panel on
 * reload is worse than no builder.
 */

const oneREDPanel = `{"name":"checkout","window":"1h","panels":[
	{"title":"latency","kind":"red","params":{"service":"checkout"},"chart":"line","span":6}]}`

func createDashboard(t *testing.T, h *authHarness, token, csrf, body string) model.Dashboard {
	t.Helper()
	rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards", body, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var created model.Dashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return created
}

func TestDashboards_CreateReadUpdateDelete(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	created := createDashboard(t, h, token, csrf, oneREDPanel)
	if len(created.Panels) != 1 || created.Panels[0].Kind != model.PanelRED {
		t.Fatalf("panels = %+v", created.Panels)
	}
	if created.Panels[0].Position != 0 {
		t.Errorf("position = %d, want it normalised to 0", created.Panels[0].Position)
	}

	// Reading it back is the guarantee the builder rests on: the stored
	// definition alone has to redraw the screen.
	rec := request(t, h.handler, http.MethodGet, "/api/v1/dashboards/"+itoa(created.ID), "",
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var read model.Dashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if read.Name != "checkout" || read.Window != "1h" || len(read.Panels) != 1 {
		t.Fatalf("round trip lost something: %+v", read)
	}
	if read.Panels[0].Params["service"] != "checkout" || read.Panels[0].Span != 6 {
		t.Fatalf("panel round trip lost something: %+v", read.Panels[0])
	}

	// A patch that names only the title leaves the panels alone.
	rec = request(t, h.handler, http.MethodPatch, "/api/v1/dashboards/"+itoa(created.ID),
		`{"name":"checkout health"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, body = %s", rec.Code, rec.Body)
	}
	var patched model.Dashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if patched.Name != "checkout health" || len(patched.Panels) != 1 {
		t.Fatalf("a rename dropped the panels: %+v", patched)
	}

	rec = request(t, h.handler, http.MethodDelete, "/api/v1/dashboards/"+itoa(created.ID), "",
		withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body)
	}
}

// Sending panels replaces the list wholesale, which is what makes a reorder
// storable: the console sends them in the order it drew them.
func TestDashboards_PanelsAreReplacedAndRenumbered(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	created := createDashboard(t, h, token, csrf, oneREDPanel)

	rec := request(t, h.handler, http.MethodPatch, "/api/v1/dashboards/"+itoa(created.ID), `{"panels":[
		{"title":"errors","kind":"log_patterns","params":{"service":"checkout"},"chart":"table","span":6,"position":9},
		{"title":"latency","kind":"red","params":{"service":"checkout"},"chart":"line","span":6,"position":9}]}`,
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var patched model.Dashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(patched.Panels) != 2 {
		t.Fatalf("panels = %+v", patched.Panels)
	}
	for i, panel := range patched.Panels {
		if panel.Position != i {
			t.Errorf("panel %d has position %d; two panels claiming one slot is unorderable", i, panel.Position)
		}
	}
	if patched.Panels[0].Kind != model.PanelLogPatterns {
		t.Errorf("the order the console sent was not kept: %+v", patched.Panels)
	}
}

// The panel vocabulary is a closed set. A parameter the API does not know is
// the one way a stored row could turn into a request the console would never
// have made, so it is refused rather than dropped.
func TestDashboards_RejectAPanelTheAPICannotServe(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	bodies := map[string]string{
		"unknown source": `{"name":"a","panels":[{"kind":"sql","params":{"q":"select 1"},"chart":"line","span":12}]}`,
		"unknown parameter": `{"name":"a","panels":[
			{"kind":"red","params":{"table":"spans"},"chart":"line","span":12}]}`,
		"chart the source cannot draw": `{"name":"a","panels":[
			{"kind":"log_patterns","params":{},"chart":"heatmap","span":12}]}`,
		"missing required parameter": `{"name":"a","panels":[
			{"kind":"metric","params":{"agg":"avg"},"chart":"line","span":12}]}`,
		"window nobody should scan": `{"name":"a","window":"365d","panels":[]}`,
	}
	for name, body := range bodies {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards", body, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", name, rec.Code, rec.Body)
		}
	}
}

// The owner is not an input. The field is unexported from JSON, so a body that
// names one is refused before the handler runs.
func TestDashboards_CannotBeCreatedForSomebodyElse(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	mine, mineCSRF := h.seed(t, "mine@example.com", auth.RoleViewer)
	theirs, theirsCSRF := h.seed(t, "theirs@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards",
		`{"name":"planted","user_id":999,"panels":[]}`, withSession(mine, mineCSRF))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/dashboards", "", withSession(theirs, theirsCSRF))
	if body := rec.Body.String(); contains(body, "planted") {
		t.Fatalf("the dashboard landed on another account: %s", body)
	}
}

// A private dashboard is invisible to everybody else, and somebody else's id
// answers 404 rather than 403 — a 403 would confirm the id exists.
func TestDashboards_AreNotVisibleToAnotherPerson(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	mine, mineCSRF := h.seed(t, "mine@example.com", auth.RoleViewer)
	theirs, theirsCSRF := h.seed(t, "theirs@example.com", auth.RoleViewer)

	created := createDashboard(t, h, mine, mineCSRF, oneREDPanel)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/dashboards", "", withSession(theirs, theirsCSRF))
	var list struct {
		Dashboards []model.Dashboard `json:"dashboards"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Dashboards) != 0 {
		t.Fatalf("another person's dashboards were listed: %+v", list.Dashboards)
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec = request(t, h.handler, method, "/api/v1/dashboards/"+itoa(created.ID), "",
			withSession(theirs, theirsCSRF))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", method, rec.Code)
		}
	}
}

// Sharing with a team widens reading and not writing. That asymmetry is the
// whole of the sharing model, so it is asserted on both sides.
func TestDashboards_SharedWithATeamAreReadableButNotWritable(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	mine, mineCSRF := h.seed(t, "mine@example.com", auth.RoleViewer)
	theirs, theirsCSRF := h.seed(t, "mate@example.com", auth.RoleViewer)

	h.dashboards.join(userIDByEmail(t, h.dir, "mine@example.com"), 7)
	h.dashboards.join(userIDByEmail(t, h.dir, "mate@example.com"), 7)

	created := createDashboard(t, h, mine, mineCSRF,
		`{"name":"team board","team_id":7,"window":"6h","panels":[
			{"kind":"red","params":{"service":"checkout"},"chart":"line","span":12}]}`)
	if created.TeamID == nil || *created.TeamID != 7 {
		t.Fatalf("team = %+v", created.TeamID)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/dashboards/"+itoa(created.ID), "",
		withSession(theirs, theirsCSRF))
	if rec.Code != http.StatusOK {
		t.Fatalf("a team member could not read the team's dashboard: %d %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodPatch, "/api/v1/dashboards/"+itoa(created.ID),
		`{"name":"mine now"}`, withSession(theirs, theirsCSRF))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a team member edited somebody else's dashboard: %d %s", rec.Code, rec.Body)
	}
}

// The console builds its panel form from this catalogue rather than from its
// own copy of the list, so it has to name every source the model accepts.
func TestDashboards_PublishThePanelVocabulary(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/panel-sources", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var payload struct {
		Sources []model.PanelSourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Sources) != len(model.PanelKinds()) {
		t.Fatalf("sources = %+v", payload.Sources)
	}
	for _, source := range payload.Sources {
		if len(source.Charts) == 0 {
			t.Errorf("%s offers no chart type, so no panel of it can be built", source.Kind)
		}
	}
}

// An API key has no screen. Saying so is clearer than an empty list it can
// never add to.
func TestDashboards_AreRefusedToAnAPIKey(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	ctx := context.Background()

	owner, err := h.auth.CreateUser(ctx, &auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner},
		"owner@example.com", "owner", auth.RoleOwner, "a fine passphrase")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	actor := &auth.Principal{Kind: auth.KindUser, UserID: owner.ID, Role: auth.RoleAdmin}
	_, plain, err := h.auth.IssueAPIKey(ctx, actor,
		auth.NewAPIKeyRequest{Name: "reader", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatalf("IssueAPIKey: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/dashboards", "",
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+plain) })
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
}

// userIDByEmail digs the id out of the fake directory: team membership is
// keyed by it, and the login handshake only hands back a session token.
func userIDByEmail(t *testing.T, dir *memoryDirectory, email string) int64 {
	t.Helper()
	dir.mu.Lock()
	defer dir.mu.Unlock()
	for id, user := range dir.users {
		if user.Email == email {
			return id
		}
	}
	t.Fatalf("no user %q in the directory", email)
	return 0
}
