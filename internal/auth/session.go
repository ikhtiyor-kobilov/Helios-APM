package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Cookie and header names. They are constants rather than configuration
// because the console hard-codes the same three strings, and a mismatch is a
// login that silently never sticks.
const (
	SessionCookie = "helios_session"
	CSRFCookie    = "helios_csrf"
	CSRFHeader    = "X-Helios-CSRF"

	bearerScheme = "Bearer "
)

// tokenBytes is 256 bits. Session tokens are guessed offline at whatever rate
// an attacker likes, so the only defence is the size of the space.
const tokenBytes = 32

// NewToken mints a session token and returns it with the digest to store.
//
// Only the digest is persisted. The plaintext lives in the cookie and nowhere
// else, so a dump of the sessions table does not let its holder log in.
func NewToken() (plain, hash string, err error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("auth: read token: %w", err)
	}
	// URL-safe: the value goes in a cookie, and the standard alphabet's "+/="
	// would have to be escaped by everything that touches it.
	plain = base64.RawURLEncoding.EncodeToString(buf)
	return plain, HashToken(plain), nil
}

// HashToken is the one-way function under both session tokens and API keys.
//
// SHA-256 rather than Argon2: a 256-bit random token has no structure to
// attack, so the slow hash that protects a human-chosen password buys nothing
// here and would cost a hash on every single request.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// SetSessionCookie writes the credential the browser will send back.
func SetSessionCookie(w http.ResponseWriter, token string, expires time.Time, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   secure,
		// Lax rather than Strict: a link into the console from a chat message
		// or an alert should land logged in, which Strict would break, and Lax
		// still refuses the cross-site POST that CSRF needs.
		SameSite: http.SameSiteLaxMode,
	})
}

// SetCSRFCookie writes the token the console echoes back in a header.
//
// It is deliberately readable by script: the whole double-submit scheme is that
// the page can read this value and an attacker's page cannot.
func SetCSRFCookie(w http.ResponseWriter, token string, expires time.Time, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearAuthCookies ends the session in the browser. It is called on logout and
// whenever a credential turns out to be dead, so a stale cookie does not make
// every subsequent request a 401.
func ClearAuthCookies(w http.ResponseWriter, secure bool) {
	for _, name := range []string{SessionCookie, CSRFCookie} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			Expires:  time.Unix(0, 0),
			HttpOnly: name == SessionCookie,
			Secure:   secure,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

// TokenFromRequest returns the credential and whether it arrived in a cookie.
//
// The second value decides CSRF: a cookie is sent by the browser whether or not
// the page meant to, and a header is not, so only the cookie needs the check.
func TokenFromRequest(r *http.Request) (token string, viaCookie bool) {
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		return c.Value, true
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, bearerScheme) {
		if v := strings.TrimSpace(strings.TrimPrefix(h, bearerScheme)); v != "" {
			return v, false
		}
	}
	return "", false
}
