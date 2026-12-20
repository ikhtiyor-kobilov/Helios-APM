package api_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

func TestSections_AreRefusedByTheAPI(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	admin, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)
	viewer, err := h.dir.UserByEmail(t.Context(), "viewer@example.com")
	if err != nil {
		t.Fatal(err)
	}

	before := request(t, h.handler, http.MethodGet, "/api/v1/traces", "", withSession(token, csrf))
	if before.Code == http.StatusForbidden {
		t.Fatalf("the viewer could not read traces to start with: %s", before.Body)
	}

	rec := request(t, h.handler, http.MethodPut, pathOfAccess(viewer.ID),
		`{"scope_mode":"all","applications":[],"denied_sections":["traces"]}`, withSession(admin, adminCSRF))
	if rec.Code != http.StatusOK {
		t.Fatalf("set access = %d, %s", rec.Code, rec.Body)
	}

	after := request(t, h.handler, http.MethodGet, "/api/v1/traces", "", withSession(token, csrf))
	if after.Code != http.StatusForbidden {
		t.Fatalf("a denied section answered %d", after.Code)
	}
	if !strings.Contains(after.Body.String(), "traces") {
		t.Fatalf("the refusal does not say what was refused: %s", after.Body)
	}

	// What every page needs to draw stays open, and so does the rest.
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf)); rec.Code == http.StatusForbidden {
		t.Fatalf("/services was refused along with traces: %s", rec.Body)
	}

	me := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(token, csrf))
	var who struct {
		DeniedSections []string `json:"denied_sections"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &who); err != nil {
		t.Fatal(err)
	}
	if len(who.DeniedSections) != 1 || who.DeniedSections[0] != "traces" {
		t.Fatalf("/auth/me denied_sections = %v", who.DeniedSections)
	}
}

func TestSections_NeverNarrowAnOperator(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	self, err := h.dir.UserByEmail(t.Context(), "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if rec := request(t, h.handler, http.MethodPut, pathOfAccess(self.ID),
		`{"scope_mode":"teams","applications":[],"denied_sections":["traces"]}`, withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("set access = %d, %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/traces", "", withSession(token, csrf)); rec.Code == http.StatusForbidden {
		t.Fatalf("an administrator was narrowed: %s", rec.Body)
	}
}

func TestAccess_ShowsWhatTheGrantComesTo(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	admin, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.seed(t, "viewer@example.com", auth.RoleViewer)
	viewer, err := h.dir.UserByEmail(t.Context(), "viewer@example.com")
	if err != nil {
		t.Fatal(err)
	}

	rec := request(t, h.handler, http.MethodPut, pathOfAccess(viewer.ID),
		`{"scope_mode":"teams","applications":["shop","shop"],"denied_sections":["logs"]}`, withSession(admin, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("set access = %d, %s", rec.Code, rec.Body)
	}

	got := request(t, h.handler, http.MethodGet, pathOfAccess(viewer.ID), "", withSession(admin, csrf))
	var access struct {
		ScopeMode       string   `json:"scope_mode"`
		Applications    []string `json:"applications"`
		DeniedSections  []string `json:"denied_sections"`
		VisibleServices []string `json:"visible_services"`
		Exempt          bool     `json:"exempt"`
		Permissions     []string `json:"permissions"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &access); err != nil {
		t.Fatal(err)
	}
	if access.ScopeMode != "teams" || len(access.Applications) != 1 || access.Applications[0] != "shop" {
		t.Fatalf("access = %+v, want one application, repeats dropped", access)
	}
	if access.DeniedSections[0] != "logs" || access.Exempt || len(access.Permissions) == 0 {
		t.Fatalf("access = %+v", access)
	}
	// A scoped account with nothing matched sees nothing, not everything.
	if access.VisibleServices == nil {
		t.Fatal("a scoped account's visible services came back null, which means everything")
	}
}

func TestAccess_RefusesWhatIsNotAChoice(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	admin, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.seed(t, "viewer@example.com", auth.RoleViewer)
	viewer, err := h.dir.UserByEmail(t.Context(), "viewer@example.com")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a mode that does not exist": `{"scope_mode":"some","applications":[],"denied_sections":[]}`,
		"a misspelt section":         `{"scope_mode":"all","applications":[],"denied_sections":["log"]}`,
		"a name no application has":  `{"scope_mode":"teams","applications":["a/b"],"denied_sections":[]}`,
		"an empty application":       `{"scope_mode":"teams","applications":[" "],"denied_sections":[]}`,
	} {
		if rec := request(t, h.handler, http.MethodPut, pathOfAccess(viewer.ID), body, withSession(admin, csrf)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, %s", name, rec.Code, rec.Body)
		}
	}
}

func TestAccess_NeedsThePermissionAndTheRank(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	viewer, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	admin, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.seed(t, "owner@example.com", auth.RoleOwner)
	owner, err := h.dir.UserByEmail(t.Context(), "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"scope_mode":"all","applications":[],"denied_sections":[]}`

	if rec := request(t, h.handler, http.MethodPut, pathOfAccess(owner.ID), body, withSession(viewer, csrf)); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer changing access = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/access-model", "", withSession(viewer, csrf)); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer reading the access model = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPut, pathOfAccess(owner.ID), body, withSession(admin, adminCSRF)); rec.Code != http.StatusForbidden {
		t.Errorf("an admin narrowing an owner = %d", rec.Code)
	}
}

func TestSignOutUser(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	admin, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	viewerToken, viewerCSRF := h.seed(t, "viewer@example.com", auth.RoleViewer)
	viewer, err := h.dir.UserByEmail(t.Context(), "viewer@example.com")
	if err != nil {
		t.Fatal(err)
	}
	self, err := h.dir.UserByEmail(t.Context(), "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}

	if rec := request(t, h.handler, http.MethodPost, pathOfUser(self.ID)+"/sign-out", "", withSession(admin, csrf)); rec.Code != http.StatusBadRequest {
		t.Errorf("signing yourself out here = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodPost, pathOfUser(viewer.ID)+"/sign-out", "", withSession(admin, csrf)); rec.Code != http.StatusNoContent {
		t.Fatalf("sign out = %d, %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(viewerToken, viewerCSRF)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a signed-out session answered %d", rec.Code)
	}
}

func TestPreferences(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/auth/preferences",
		`{"language":"uz","theme":"night","time_range":"1h","home_application":"shop"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("set = %d, %s", rec.Code, rec.Body)
	}
	got := request(t, h.handler, http.MethodGet, "/api/v1/auth/preferences", "", withSession(token, csrf))
	var prefs auth.Preferences
	if err := json.Unmarshal(got.Body.Bytes(), &prefs); err != nil {
		t.Fatal(err)
	}
	if prefs.Language != "uz" || prefs.HomeApplication != "shop" {
		t.Fatalf("preferences = %+v", prefs)
	}

	if rec := request(t, h.handler, http.MethodPut, "/api/v1/auth/preferences", `{"language":"de"}`, withSession(token, csrf)); rec.Code != http.StatusBadRequest {
		t.Errorf("a language there is no catalogue for = %d", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/preferences", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d", rec.Code)
	}

	// Thirty saved searches with long queries are far past a login's 4 KiB.
	searches := make([]auth.SavedSearch, auth.MaxSavedSearches)
	for i := range searches {
		searches[i] = auth.SavedSearch{Name: "search " + strconv.Itoa(i), Path: "/logs", Query: "q=" + strings.Repeat("x", 900)}
	}
	body, _ := json.Marshal(auth.Preferences{SavedSearches: searches})
	if rec := request(t, h.handler, http.MethodPut, "/api/v1/auth/preferences", string(body), withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Errorf("thirty saved searches = %d, %s", rec.Code, rec.Body)
	}
}

func pathOfUser(id int64) string { return "/api/v1/admin/users/" + strconv.FormatInt(id, 10) }

func pathOfAccess(id int64) string { return pathOfUser(id) + "/access" }
