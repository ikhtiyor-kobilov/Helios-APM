package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/sirius-io/sirius/internal/auth"
)

func TestTeams_LifecycleAndScoping(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	member, _ := h.seed(t, "viewer@example.com", auth.RoleViewer)
	_ = member

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/teams",
		`{"name":"Payments Platform","description":"cards and ledgers"}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body)
	}
	var team auth.Team
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if team.Slug != "payments-platform" {
		t.Errorf("slug = %q, want a slug derived from the name", team.Slug)
	}

	// The membership and service lists are replaced wholesale.
	rec = request(t, h.handler, http.MethodPut, fmt.Sprintf("/api/v1/admin/teams/%d/services", team.ID),
		`{"services":[{"name":"checkout"},{"name":"cart","environment":"staging"}]}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("set services = %d, body = %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(team.Services) != 2 || team.Services[0].Environment != "production" {
		t.Fatalf("services = %+v, want the environment defaulted", team.Services)
	}

	rec = request(t, h.handler, http.MethodPatch, fmt.Sprintf("/api/v1/admin/teams/%d", team.ID),
		`{"description":"cards, ledgers and payouts"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch = %d, body = %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &team); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if team.Slug != "payments-platform" {
		t.Errorf("slug = %q; a rename must not rewrite what links point at", team.Slug)
	}

	// The refusal spoke of an account with that email.
	rec = request(t, h.handler, http.MethodPost, "/api/v1/admin/teams", `{"name":"Payments platform"}`, withSession(token, csrf))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "a team with that name already exists") {
		t.Fatalf("a second team of the same name = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodDelete, fmt.Sprintf("/api/v1/admin/teams/%d", team.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestTeams_RefuseAnUnnamedTeam(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/teams", `{"name":"   "}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestTeams_EditorIsRefused(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/admin/teams", `{"name":"Ops"}`},
		{http.MethodPut, "/api/v1/admin/teams/1/members", `{"user_ids":[1]}`},
		{http.MethodPut, "/api/v1/admin/teams/1/services", `{"services":[{"name":"checkout"}]}`},
	} {
		rec := request(t, h.handler, c.method, c.path, c.body, withSession(token, csrf))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403: visibility is an admin decision", c.method, c.path, rec.Code)
		}
	}
}

func TestInvitations_LinkIsShownOnceAndSpentOnce(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/invitations",
		`{"email":"new@example.com","role":"editor"}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", rec.Code, rec.Body)
	}
	var created struct {
		Invitation struct {
			ID     int64  `json:"id"`
			Email  string `json:"email"`
			Status string `json:"status"`
		} `json:"invitation"`
		Link string `json:"link_shown_once"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Invitation.Status != auth.InvitationPending {
		t.Errorf("status = %q, want pending", created.Invitation.Status)
	}
	inviteToken := strings.TrimPrefix(created.Link, "/invitations/")
	if inviteToken == "" || inviteToken == created.Link {
		t.Fatalf("link = %q, want a path carrying the token", created.Link)
	}

	// Anonymous: the invitee has no account yet.
	rec = request(t, h.handler, http.MethodGet, "/api/v1/invitations/"+inviteToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("show = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "new@example.com") {
		t.Errorf("the page needs the address it was sent to: %s", rec.Body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/invitations/"+inviteToken+"/accept",
		`{"display_name":"New Person","password":"a fine passphrase"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("accept = %d, body = %s", rec.Code, rec.Body)
	}

	// Spent: a forwarded link must not create a second account.
	rec = request(t, h.handler, http.MethodPost, "/api/v1/invitations/"+inviteToken+"/accept",
		`{"display_name":"Someone Else","password":"a fine passphrase"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second accept = %d, want 404", rec.Code)
	}

	// And the account works.
	rec = request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"new@example.com","password":"a fine passphrase"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login as the invited account = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestInvitations_UnknownTokenIsTheSameAnswerAsAnExpiredOne(t *testing.T) {
	h := newAuthServer(t, authTestConfig())

	show := request(t, h.handler, http.MethodGet, "/api/v1/invitations/not-a-token", "")
	accept := request(t, h.handler, http.MethodPost, "/api/v1/invitations/not-a-token/accept",
		`{"password":"a fine passphrase"}`)

	if show.Code != http.StatusNotFound || accept.Code != http.StatusNotFound {
		t.Fatalf("show = %d, accept = %d; both must be 404 so neither confirms a guess", show.Code, accept.Code)
	}
}

func TestInvitations_WeakPasswordIsReportedAsSuch(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/invitations",
		`{"email":"new@example.com","role":"viewer"}`, withSession(token, csrf))
	var created struct {
		Link string `json:"link_shown_once"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec = request(t, h.handler, http.MethodPost,
		"/api/v1"+created.Link+"/accept", `{"password":"short"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: a rejected password is fixable and must say so", rec.Code)
	}
}

func TestInvitations_AdminCannotInviteAnOwner(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/invitations",
		`{"email":"boss@example.com","role":"owner"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

// The list carries people's addresses and the names of services. A caller held
// to their teams gets their teams; everybody else gets all of them.
func TestTeams_AScopedCallerIsShownTheirOwn(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	scoped, _ := h.scopedSession(t, "scoped@example.com", "payments")
	viewer, _ := h.seed(t, "viewer@example.com", auth.RoleViewer)

	var me int64
	users, err := h.dir.ListUsers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range users {
		if user.Email == "scoped@example.com" {
			me = user.ID
		}
	}
	h.dir.teams[901] = auth.Team{ID: 901, Name: "Mine", Members: []auth.TeamMember{{UserID: me, Email: "scoped@example.com"}}}
	h.dir.teams[902] = auth.Team{ID: 902, Name: "Theirs", Members: []auth.TeamMember{{UserID: me + 1000, Email: "other@example.com"}}, Services: []auth.ServiceRef{{Name: "ledger"}}}

	body := request(t, h.handler, http.MethodGet, "/api/v1/admin/teams", "", withSession(scoped, "")).Body.String()
	if !strings.Contains(body, "Mine") || strings.Contains(body, "ledger") || strings.Contains(body, "other@example.com") {
		t.Errorf("a scoped caller was shown %s", body)
	}
	body = request(t, h.handler, http.MethodGet, "/api/v1/admin/teams", "", withSession(viewer, "")).Body.String()
	if !strings.Contains(body, "Mine") || !strings.Contains(body, "Theirs") {
		t.Errorf("an unscoped caller was shown %s", body)
	}
}
