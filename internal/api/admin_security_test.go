package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

func TestAdminSecurity_NamesAdminsWithout2FAAndCountsIdleSessions(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "owner@example.com", auth.RoleOwner)
	h.seed(t, "viewer@example.com", auth.RoleViewer)
	// A sign-in nobody has used for a fortnight: a laptop left signed in.
	h.dir.mu.Lock()
	for id, s := range h.dir.sessions {
		if h.dir.users[s.UserID].Email == "viewer@example.com" {
			s.LastSeenAt = time.Now().Add(-14 * 24 * time.Hour)
			h.dir.sessions[id] = s
		}
	}
	h.dir.mu.Unlock()

	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/security", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("security = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Without2FA []struct {
			Email string `json:"email"`
			Role  string `json:"role"`
		} `json:"without_2fa"`
		Sessions struct {
			Active int `json:"active"`
			Idle   int `json:"idle"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	// The viewer is not asked for a second factor here: it is the accounts
	// that can change who gets in that must not fall to one password.
	if len(body.Without2FA) != 1 || body.Without2FA[0].Email != "owner@example.com" || body.Without2FA[0].Role != "owner" {
		t.Errorf("without_2fa = %+v, want the owner only", body.Without2FA)
	}
	if body.Sessions.Active != 2 || body.Sessions.Idle != 1 {
		t.Errorf("sessions = %+v, want 2 active and 1 idle", body.Sessions)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/admin/security/sign-out-idle", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"signed_out":1`) {
		t.Fatalf("sign-out-idle = %d %s, want the one idle session ended", rec.Code, rec.Body)
	}
	// The caller is still signed in, and nothing idle is left.
	rec = request(t, h.handler, http.MethodGet, "/api/v1/admin/security", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"idle":0`) || !strings.Contains(rec.Body.String(), `"active":1`) {
		t.Errorf("after = %d %s", rec.Code, rec.Body)
	}
}

func TestAdminSecurity_NeedsUsersRead(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/admin/security", "", withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Errorf("an editor = %d, want 403", rec.Code)
	}
}
