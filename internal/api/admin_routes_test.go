package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

func TestAdmin_ViewerIsRefusedEverywhere(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/admin/users", ""},
		{http.MethodPost, "/api/v1/admin/users", `{"email":"x@y.z","display_name":"X","role":"viewer","password":"a fine passphrase"}`},
		{http.MethodPatch, "/api/v1/admin/users/1", `{"display_name":"X"}`},
		{http.MethodDelete, "/api/v1/admin/users/1", ""},
		{http.MethodGet, "/api/v1/admin/api-keys", ""},
		{http.MethodPost, "/api/v1/admin/api-keys", `{"name":"k","scopes":["ingest"]}`},
		{http.MethodGet, "/api/v1/admin/audit", ""},
	} {
		rec := request(t, h.handler, c.method, c.path, c.body, withSession(token, csrf))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", c.method, c.path, rec.Code)
		}
	}
}

func TestAdmin_CreateUser(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/users",
		`{"email":"New@Example.com","display_name":"New Person","role":"editor","password":"a fine passphrase"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var created struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Email != "new@example.com" || created.Role != "editor" {
		t.Fatalf("created = %+v", created)
	}
	// The password must actually work, or the endpoint has created an account
	// nobody can use.
	if _, err := h.auth.Login(context.Background(), "new@example.com", "a fine passphrase", "", ""); err != nil {
		t.Fatalf("the created account cannot log in: %v", err)
	}
}

func TestAdmin_CannotCreateAnOwner(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/users",
		`{"email":"boss@example.com","display_name":"Boss","role":"owner","password":"a fine passphrase"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d; an admin minting an owner is self-promotion by proxy", rec.Code)
	}
}

func TestAdmin_RejectsAWeakPassword(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/users",
		`{"email":"weak@example.com","display_name":"Weak","role":"viewer","password":"short"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "12") {
		t.Errorf("the message must name the rule that was broken: %s", rec.Body)
	}
}

func TestAdmin_CannotLockThemselvesOut(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	me := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(token, csrf))
	id := itoa(decodePrincipal(t, me).User.ID)

	for name, body := range map[string]string{
		"own role":      `{"role":"viewer"}`,
		"own is_active": `{"is_active":false}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPatch, "/api/v1/admin/users/"+id, body, withSession(token, csrf))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: locking yourself out is a mistake, not a permission", rec.Code)
			}
		})
	}

	rec := request(t, h.handler, http.MethodDelete, "/api/v1/admin/users/"+id, "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("self-delete = %d, want 400", rec.Code)
	}
}

func TestAdmin_CannotEditSomeoneSenior(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	owner, err := h.auth.CreateUser(context.Background(),
		&auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner},
		"owner@example.com", "Owner", auth.RoleOwner, "a fine passphrase")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	rec := request(t, h.handler, http.MethodPatch, "/api/v1/admin/users/"+itoa(owner.ID),
		`{"display_name":"Hijacked"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if del := request(t, h.handler, http.MethodDelete, "/api/v1/admin/users/"+itoa(owner.ID), "",
		withSession(token, csrf)); del.Code != http.StatusForbidden {
		t.Fatalf("delete = %d, want 403", del.Code)
	}
}

func TestAdmin_DeactivatingEndsTheirSessions(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	adminToken, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.createAccount(t, "victim@example.com", auth.RoleViewer)

	victim, err := h.auth.Login(context.Background(), "victim@example.com", "a fine passphrase", "", "")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "",
		withSession(victim.Token, victim.CSRFToken)); rec.Code != http.StatusOK {
		t.Fatalf("the victim should start out logged in: %d", rec.Code)
	}

	rec := request(t, h.handler, http.MethodPatch, "/api/v1/admin/users/"+itoa(victim.Principal.UserID),
		`{"is_active":false}`, withSession(adminToken, adminCSRF))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	// Otherwise a deactivated account stays usable until its session expires.
	if after := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "",
		withSession(victim.Token, victim.CSRFToken)); after.Code == http.StatusOK {
		t.Fatal("a deactivated account still has a working session")
	}
}

func TestAdmin_DeletedUsersSessionsStopResolving(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	adminToken, adminCSRF := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.createAccount(t, "gone@example.com", auth.RoleViewer)

	gone, _ := h.auth.Login(context.Background(), "gone@example.com", "a fine passphrase", "", "")

	rec := request(t, h.handler, http.MethodDelete, "/api/v1/admin/users/"+itoa(gone.Principal.UserID), "",
		withSession(adminToken, adminCSRF))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if after := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "",
		withSession(gone.Token, gone.CSRFToken)); after.Code == http.StatusOK {
		t.Fatal("a deleted user still has a working session")
	}
}

func TestAdmin_APIKeyPlaintextIsShownOnceAndNeverListed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/api-keys",
		`{"name":"collector","scopes":["ingest"]}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var created struct {
		APIKey struct {
			ID     int64    `json:"id"`
			Prefix string   `json:"prefix"`
			Scopes []string `json:"scopes"`
		} `json:"api_key"`
		Plain string `json:"key_shown_once"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(created.Plain, auth.APIKeyPrefix+"_") {
		t.Fatalf("plaintext key = %q", created.Plain)
	}

	list := request(t, h.handler, http.MethodGet, "/api/v1/admin/api-keys", "", withSession(token, csrf))
	if strings.Contains(list.Body.String(), created.Plain) {
		t.Fatal("the listing leaks the secret; only the prefix may be shown")
	}

	// And the key works for what it was scoped to.
	ingest := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes",
		`{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`,
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+created.Plain) })
	if ingest.Code == http.StatusUnauthorized || ingest.Code == http.StatusForbidden {
		t.Fatalf("the issued key was refused: %d %s", ingest.Code, ingest.Body)
	}

	del := request(t, h.handler, http.MethodDelete, "/api/v1/admin/api-keys/"+itoa(created.APIKey.ID), "",
		withSession(token, csrf))
	if del.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d, body = %s", del.Code, del.Body)
	}
	after := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes",
		`{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`,
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+created.Plain) })
	if after.Code != http.StatusUnauthorized {
		t.Fatalf("a revoked key still works: %d", after.Code)
	}
}

func TestAdmin_KeyScopeCannotExceedTheIssuer(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	// An editor holds neither apikeys:write nor the permissions an admin scope
	// grants, so this is refused twice over; the status is what matters.
	rec := request(t, h.handler, http.MethodPost, "/api/v1/admin/api-keys",
		`{"name":"escalation","scopes":["admin"]}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestAdmin_AuditIsReadable(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	request(t, h.handler, http.MethodPost, "/api/v1/admin/users",
		`{"email":"audited@example.com","display_name":"A","role":"viewer","password":"a fine passphrase"}`,
		withSession(token, csrf))
	if err := h.sink.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/audit?limit=50", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "POST /api/v1/admin/users") {
		t.Fatalf("the creation was not audited: %s", rec.Body)
	}
}

func TestAdmin_AuditFiltersByActionAndFailure(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	request(t, h.handler, http.MethodPost, "/api/v1/admin/users",
		`{"email":"kept@example.com","display_name":"K","role":"viewer","password":"a fine passphrase"}`,
		withSession(token, csrf))
	request(t, h.handler, http.MethodPost, "/api/v1/admin/users", `{"email":""}`, withSession(token, csrf))
	request(t, h.handler, http.MethodPut, "/api/v1/admin/settings", `{"instance_name":""}`, withSession(token, csrf))
	if err := h.sink.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/audit?action=SETTINGS", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "admin/users") || !strings.Contains(rec.Body.String(), "admin/settings") {
		t.Fatalf("action filter: %d %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/admin/audit?action=admin/users&failed=true", "", withSession(token, csrf))
	if strings.Count(rec.Body.String(), "POST /api/v1/admin/users") != 1 || !strings.Contains(rec.Body.String(), `"status_code":400`) {
		t.Fatalf("failed filter: %s", rec.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/audit?failed=maybe", "", withSession(token, csrf)); rec.Code != http.StatusBadRequest {
		t.Fatalf("failed=maybe = %d, want 400", rec.Code)
	}
}

func TestAdmin_WrongMethodIsAllowedAware(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPut, "/api/v1/admin/users", "", withSession(token, csrf))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	allow := rec.Header().Get("Allow")
	if !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodPost) {
		t.Errorf("Allow = %q, want both methods the path answers", allow)
	}
}
