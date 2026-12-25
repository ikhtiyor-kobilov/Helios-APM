package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
)

func decodePrincipal(t *testing.T, rec *httptest.ResponseRecorder) struct {
	User struct {
		ID          int64  `json:"id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Kind        string `json:"kind"`
	} `json:"user"`
	Permissions []string `json:"permissions"`
	Scope       struct {
		Mode     string   `json:"mode"`
		Services []string `json:"services"`
	} `json:"scope"`
	AuthEnabled bool `json:"auth_enabled"`
} {
	t.Helper()
	var body struct {
		User struct {
			ID          int64  `json:"id"`
			Email       string `json:"email"`
			DisplayName string `json:"display_name"`
			Role        string `json:"role"`
			Kind        string `json:"kind"`
		} `json:"user"`
		Permissions []string `json:"permissions"`
		Scope       struct {
			Mode     string   `json:"mode"`
			Services []string `json:"services"`
		} `json:"scope"`
		AuthEnabled bool `json:"auth_enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return body
}

// createAccount adds an account without logging it in.
func (h *authHarness) createAccount(t *testing.T, email string, role auth.Role) {
	t.Helper()
	owner := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}
	if _, err := h.auth.CreateUser(context.Background(), owner, email, email, role, "a fine passphrase"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestLogin_SetsBothCookiesAndReturnsThePrincipal(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"SRE@Example.com","password":"a fine passphrase"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if sessionCookie(t, rec, auth.SessionCookie) == nil {
		t.Error("no session cookie was set")
	}
	csrf := sessionCookie(t, rec, auth.CSRFCookie)
	if csrf == nil || csrf.HttpOnly {
		t.Error("the CSRF cookie must be set and readable by the console")
	}

	body := decodePrincipal(t, rec)
	if body.User.Email != "sre@example.com" {
		t.Errorf("email = %q; a mixed-case login must find the same account", body.User.Email)
	}
	if body.User.Role != "editor" || len(body.Permissions) == 0 {
		t.Errorf("body = %+v", body)
	}
}

// An install put behind TLS after it was set up still has the old line in its
// .env; the session must not cross in the clear because of it.
func TestLogin_CookiesAreSecureWhenTheRequestCameOverHTTPS(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)
	for proto, want := range map[string]bool{"https": true, "http": false, "": false} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(`{"email":"sre@example.com","password":"a fine passphrase"}`))
		req.Header.Set("Content-Type", "application/json")
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)
		cookie := sessionCookie(t, rec, auth.SessionCookie)
		if cookie == nil || cookie.Secure != want {
			t.Errorf("X-Forwarded-Proto %q: cookie = %+v, want Secure=%v", proto, cookie, want)
		}
	}
}

func TestLogin_BadCredentialsSetNoCookie(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"sre@example.com","password":"wrong password"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if sessionCookie(t, rec, auth.SessionCookie) != nil {
		t.Fatal("a refused login must not set a session cookie")
	}
}

func TestLogin_UnknownEmailIsIndistinguishableFromAWrongPassword(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)

	wrong := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"sre@example.com","password":"wrong password"}`)
	unknown := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"nobody@example.com","password":"wrong password"}`)

	// The request id differs by design and says nothing about the account.
	strip := func(body string) string { return regexp.MustCompile(`"request_id":"[^"]*"`).ReplaceAllString(body, "") }
	if wrong.Code != unknown.Code || strip(wrong.Body.String()) != strip(unknown.Body.String()) {
		t.Fatalf("the two answers differ, which turns the login form into an account enumerator:\n%d %s\n%d %s",
			wrong.Code, wrong.Body, unknown.Code, unknown.Body)
	}
}

func TestLogin_IsRateLimitedPerAddress(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)

	var last *httptest.ResponseRecorder
	for i := 0; i < 11; i++ {
		last = request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
			`{"email":"nobody@example.com","password":"wrong password"}`)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: a per-account lockout does not stop a spray across accounts", last.Code)
	}
}

func TestLogin_RejectsAMalformedBody(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	for name, body := range map[string]string{
		"not json":      `{`,
		"unknown field": `{"email":"a@b.c","password":"x","remember":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/login", body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestWhatsNew_IsEachPersonsOwnAndOnlyMovesForward(t *testing.T) {
	h := newAuthServer(t, authTestConfig())

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/whats-new", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", rec.Code)
	}

	// A viewer may write nothing else, and this is still theirs to write.
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	seen := func(want string) {
		t.Helper()
		rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/whats-new", "", withSession(token, csrf))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		if got := rec.Body.String(); got != `{"seen":`+want+"}\n" {
			t.Fatalf("body = %q, want seen %s", got, want)
		}
	}
	seen("null")

	for _, step := range []struct{ mark, want string }{{"5", "5"}, {"3", "5"}, {"7", "7"}} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/whats-new", `{"seen":`+step.mark+`}`, withSession(token, csrf))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("mark %s = %d, body = %s", step.mark, rec.Code, rec.Body)
		}
		seen(step.want)
	}

	for _, body := range []string{`{}`, `{"seen":-1}`, `{"seen":2147483648}`, `{"seen":"7"}`, `{"seen":7,"other":1}`} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/whats-new", body, withSession(token, csrf)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, rec.Code)
		}
	}

	// One person's mark says nothing about another's.
	other, otherCSRF := h.seed(t, "other@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/whats-new", "", withSession(other, otherCSRF))
	if got := rec.Body.String(); got != `{"seen":null}`+"\n" {
		t.Fatalf("another account's body = %q", got)
	}
}

func TestMe_RequiresAPrincipalButNoPermission(t *testing.T) {
	h := newAuthServer(t, authTestConfig())

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /auth/me = %d, want 401", rec.Code)
	}

	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	body := decodePrincipal(t, rec)
	if body.User.Role != "viewer" || !body.AuthEnabled {
		t.Fatalf("body = %+v", body)
	}
	// The console renders navigation from this list, so it must be what the
	// principal actually holds rather than the whole matrix.
	for _, p := range body.Permissions {
		if p == string(auth.PermUsersWrite) {
			t.Fatal("a viewer must not be told they hold users:write")
		}
	}
}

func TestLogout_ClearsCookiesAndKillsTheToken(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/logout", "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if c := sessionCookie(t, rec, auth.SessionCookie); c == nil || c.MaxAge >= 0 {
		t.Error("logout must clear the session cookie")
	}
	if after := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf)); after.Code != http.StatusUnauthorized {
		t.Fatalf("the token still works after logout: %d", after.Code)
	}
}

// TestLogout_IsIdempotent pins why the route is public: a browser holding a
// cookie that is already dead is exactly the browser that needs to log out, and
// answering it with a 401 would leave the cookie in place.
func TestLogout_IsIdempotent(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/logout", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
}

func TestChangePassword(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "sre@example.com", auth.RoleViewer)

	t.Run("wrong current password", func(t *testing.T) {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/password",
			`{"current_password":"nope","new_password":"another fine passphrase"}`, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("weak new password", func(t *testing.T) {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/password",
			`{"current_password":"a fine passphrase","new_password":"short"}`, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("succeeds and keeps the current session", func(t *testing.T) {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/password",
			`{"current_password":"a fine passphrase","new_password":"another fine passphrase"}`,
			withSession(token, csrf))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		// The session that changed the password stays alive; signing yourself
		// out of the page you are on is not a security property.
		if after := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(token, csrf)); after.Code != http.StatusOK {
			t.Fatalf("the current session was revoked: %d", after.Code)
		}
	})
}

func TestChangePassword_EndsTheOtherSessions(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleViewer)

	first, err := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.1", "one")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	second, err := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.2", "two")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	rec := request(t, h.handler, http.MethodPost, "/api/v1/auth/password",
		`{"current_password":"a fine passphrase","new_password":"another fine passphrase"}`,
		withSession(second.Token, second.CSRFToken))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	// A password change is usually a response to suspecting somebody else has
	// a session.
	if after := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "",
		withSession(first.Token, first.CSRFToken)); after.Code != http.StatusUnauthorized {
		t.Fatalf("the other session survived a password change: %d", after.Code)
	}
}

func TestSessions_ListAndRevoke(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleViewer)
	h.createAccount(t, "other@example.com", auth.RoleViewer)

	mine, _ := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.1", "one")
	spare, _ := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.2", "two")
	theirs, _ := h.auth.Login(context.Background(), "other@example.com", "a fine passphrase", "10.0.0.3", "three")

	rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/sessions", "", withSession(mine.Token, mine.CSRFToken))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var listed struct {
		Sessions []struct {
			ID      int64 `json:"id"`
			Current bool  `json:"current"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(listed.Sessions) != 2 {
		t.Fatalf("listed %d sessions, want this user's two", len(listed.Sessions))
	}
	var current int
	for _, s := range listed.Sessions {
		if s.Current {
			current++
		}
	}
	if current != 1 {
		t.Errorf("%d sessions marked current, want exactly one", current)
	}

	del := request(t, h.handler, http.MethodDelete,
		"/api/v1/auth/sessions/"+itoa(spare.Session.ID), "", withSession(mine.Token, mine.CSRFToken))
	if del.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", del.Code, del.Body)
	}

	// Another user's session id must look missing, not forbidden, or the ids
	// can be enumerated by watching which ones answer differently.
	foreign := request(t, h.handler, http.MethodDelete,
		"/api/v1/auth/sessions/"+itoa(theirs.Session.ID), "", withSession(mine.Token, mine.CSRFToken))
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", foreign.Code)
	}
}

func TestSessions_RevokeOthersInOneRequest(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleViewer)
	h.createAccount(t, "other@example.com", auth.RoleViewer)

	mine, _ := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.1", "one")
	spare, _ := h.auth.Login(context.Background(), "sre@example.com", "a fine passphrase", "10.0.0.2", "two")
	theirs, _ := h.auth.Login(context.Background(), "other@example.com", "a fine passphrase", "10.0.0.3", "three")

	// Sixty-three sessions were sixty-three DELETEs from the account page.
	rec := request(t, h.handler, http.MethodDelete, "/api/v1/auth/sessions", "", withSession(mine.Token, mine.CSRFToken))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	for name, s := range map[string]struct {
		token, csrf string
		want        int
	}{
		"this one":  {mine.Token, mine.CSRFToken, http.StatusOK},
		"the spare": {spare.Token, spare.CSRFToken, http.StatusUnauthorized},
		"someone's": {theirs.Token, theirs.CSRFToken, http.StatusOK},
	} {
		if got := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(s.token, s.csrf)).Code; got != s.want {
			t.Errorf("%s: /auth/me = %d, want %d", name, got, s.want)
		}
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestLogin_AsksForTheSecondStepAndAcceptsItOnce(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	h.createAccount(t, "sre@example.com", auth.RoleEditor)
	user, _ := h.dir.UserByEmail(context.Background(), "sre@example.com")
	secret, _, err := h.auth.BeginTOTP(context.Background(), user.ID, user.Email)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	code, _ := auth.TOTPCode(secret, now.Unix()/30)
	if _, err := h.auth.EnableTOTP(context.Background(), user.ID, code); err != nil {
		t.Fatal(err)
	}

	first := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"sre@example.com","password":"a fine passphrase"}`)
	if first.Code != http.StatusUnauthorized || !strings.Contains(first.Body.String(), "second_factor_required") {
		t.Fatalf("status = %d, body = %s", first.Code, first.Body)
	}
	if sessionCookie(t, first, auth.SessionCookie) != nil {
		t.Fatal("half a sign-in must not set a session cookie")
	}

	// The enabling code is spent; the next step's is the one a person types.
	next, _ := auth.TOTPCode(secret, now.Unix()/30+1)
	ok := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"sre@example.com","password":"a fine passphrase","code":"`+next+`"}`)
	if ok.Code != http.StatusOK || sessionCookie(t, ok, auth.SessionCookie) == nil {
		t.Fatalf("status = %d, body = %s", ok.Code, ok.Body)
	}
	again := request(t, h.handler, http.MethodPost, "/api/v1/auth/login",
		`{"email":"sre@example.com","password":"a fine passphrase","code":"`+next+`"}`)
	if again.Code != http.StatusUnauthorized || !strings.Contains(again.Body.String(), "second_factor_invalid") {
		t.Fatalf("reused code: status = %d, body = %s", again.Code, again.Body)
	}
}
