package auth_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

func TestNewToken_IsUniqueAndSelfHashing(t *testing.T) {
	seen := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		plain, hash, err := auth.NewToken()
		if err != nil {
			t.Fatalf("NewToken: %v", err)
		}
		if len(plain) < 43 {
			t.Fatalf("token %q is shorter than 256 bits of base64", plain)
		}
		if strings.ContainsAny(plain, "+/=") {
			t.Fatalf("token %q is not URL-safe and would need escaping in a cookie", plain)
		}
		if hash != auth.HashToken(plain) {
			t.Fatal("NewToken must return the hash of the token it minted")
		}
		if _, dup := seen[plain]; dup {
			t.Fatal("NewToken repeated itself")
		}
		seen[plain] = struct{}{}
	}
}

func TestHashToken_IsNotTheToken(t *testing.T) {
	plain, hash, _ := auth.NewToken()
	if hash == plain {
		t.Fatal("the stored value must not be the token: a dump of sessions would then be a set of logins")
	}
}

func TestSetSessionCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	auth.SetSessionCookie(rec, "token-value", time.Now().Add(time.Hour), true)

	c := findCookie(t, rec.Result().Cookies(), auth.SessionCookie)
	if !c.HttpOnly {
		t.Error("the session cookie must be HttpOnly: script that can read it can steal it")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax", c.SameSite)
	}
	if !c.Secure {
		t.Error("Secure must follow the argument")
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, want /", c.Path)
	}
}

func TestSetCSRFCookie_IsReadableByTheConsole(t *testing.T) {
	rec := httptest.NewRecorder()
	auth.SetCSRFCookie(rec, "csrf-value", time.Now().Add(time.Hour), false)

	c := findCookie(t, rec.Result().Cookies(), auth.CSRFCookie)
	if c.HttpOnly {
		t.Fatal("the CSRF cookie must be readable: the console echoes it back in a header")
	}
	if c.Secure {
		t.Error("Secure must follow the argument")
	}
}

func TestClearAuthCookies(t *testing.T) {
	rec := httptest.NewRecorder()
	auth.ClearAuthCookies(rec, false)

	for _, name := range []string{auth.SessionCookie, auth.CSRFCookie} {
		c := findCookie(t, rec.Result().Cookies(), name)
		if c.MaxAge >= 0 {
			t.Errorf("%s: MaxAge = %d, want negative so the browser drops it", name, c.MaxAge)
		}
	}
}

func TestTokenFromRequest(t *testing.T) {
	t.Run("cookie", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "cookie-token"})
		token, viaCookie := auth.TokenFromRequest(r)
		if token != "cookie-token" || !viaCookie {
			t.Fatalf("TokenFromRequest = %q, %v", token, viaCookie)
		}
	})

	t.Run("bearer header", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", "Bearer hlsk_abcdefgh_secret")
		token, viaCookie := auth.TokenFromRequest(r)
		if token != "hlsk_abcdefgh_secret" || viaCookie {
			t.Fatalf("TokenFromRequest = %q, %v; a header credential is never ambient", token, viaCookie)
		}
	})

	t.Run("cookie wins over header", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "cookie-token"})
		r.Header.Set("Authorization", "Bearer hlsk_abcdefgh_secret")
		if token, viaCookie := auth.TokenFromRequest(r); token != "cookie-token" || !viaCookie {
			t.Fatalf("TokenFromRequest = %q, %v", token, viaCookie)
		}
	})

	t.Run("nothing", func(t *testing.T) {
		if token, _ := auth.TokenFromRequest(httptest.NewRequest(http.MethodGet, "/", nil)); token != "" {
			t.Fatalf("TokenFromRequest = %q, want empty", token)
		}
	})

	t.Run("wrong scheme", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
		if token, _ := auth.TokenFromRequest(r); token != "" {
			t.Fatalf("Basic auth is not a HELIOS credential, got %q", token)
		}
	})
}

func findCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s cookie was set", name)
	return nil
}
