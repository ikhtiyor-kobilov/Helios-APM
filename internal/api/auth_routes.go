package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// permAny marks a route that needs a principal but no particular permission.
//
// It is distinct from the empty permission, which means public: /auth/me must
// refuse an anonymous caller, and /health must not.
const permAny auth.Permission = "*"

// maxAuthBody bounds a credential payload. An email and a password are a few
// hundred bytes; anything larger is either a mistake or an attempt to make the
// process allocate.
const maxAuthBody = 4 << 10

// loginRateLimit is per client address, on top of the per-account lockout. The
// lockout stops an attacker grinding one account; this stops them spraying one
// guess across many.
const (
	loginRateLimit  = 10
	loginRateWindow = time.Minute
)

// authRoutes registers the endpoints a person uses to get and keep a session.
func (s *Server) authRoutes(mux *http.ServeMux) {
	if s.auth == nil {
		return
	}
	s.route(mux, http.MethodPost, "/api/v1/auth/login", "", s.handleLogin)
	s.route(mux, http.MethodPost, "/api/v1/auth/logout", "", s.handleLogout)
	s.route(mux, http.MethodGet, "/api/v1/auth/me", permAny, s.handleMe)
	s.route(mux, http.MethodPost, "/api/v1/auth/password", permAny, s.handleChangePassword)
	s.route(mux, http.MethodGet, "/api/v1/auth/sessions", permAny, s.handleListSessions)
	s.route(mux, http.MethodDelete, "/api/v1/auth/sessions/{id}", permAny, s.handleRevokeSession)
	s.route(mux, http.MethodDelete, "/api/v1/auth/sessions", permAny, s.handleRevokeOtherSessions)
	s.route(mux, http.MethodGet, "/api/v1/auth/whats-new", permAny, s.handleWhatsNewSeen)
	s.route(mux, http.MethodPost, "/api/v1/auth/whats-new", permAny, s.handleMarkWhatsNewSeen)
	s.route(mux, http.MethodGet, "/api/v1/auth/totp", permAny, s.handleTOTPStatus)
	s.route(mux, http.MethodPost, "/api/v1/auth/totp/setup", permAny, s.handleTOTPSetup)
	s.route(mux, http.MethodPost, "/api/v1/auth/totp/enable", permAny, s.handleTOTPEnable)
	s.route(mux, http.MethodPost, "/api/v1/auth/totp/disable", permAny, s.handleTOTPDisable)
}

// --- payloads ----------------------------------------------------------------

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	// Code is the second step: a code from an authenticator app or a
	// recovery code, sent once the first answer said it was needed.
	Code string `json:"code,omitempty"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// principalResponse is what the console renders itself from. Permissions are
// sent rather than the role alone so the app never has to keep its own copy of
// the matrix — a second copy is a copy that drifts.
type principalResponse struct {
	User struct {
		ID          int64  `json:"id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Kind        string `json:"kind"`
	} `json:"user"`
	Permissions []auth.Permission `json:"permissions"`
	Scope       struct {
		Mode     string   `json:"mode"`
		Services []string `json:"services"`
	} `json:"scope"`
	// DeniedSections are the parts of the console this caller is not shown. The
	// API refuses them on its own; the console uses this to not offer them.
	DeniedSections []auth.Section `json:"denied_sections"`
	AuthEnabled    bool           `json:"auth_enabled"`
	// FirstPassword is true while the caller signs in with the password the
	// deployment's settings created the account with.
	FirstPassword bool `json:"first_password"`
}

func (s *Server) principalResponse(ctx context.Context, p *auth.Principal) principalResponse {
	var out principalResponse
	out.User.ID = p.UserID
	out.User.Email = p.Email
	out.User.DisplayName = p.DisplayName
	out.User.Role = string(p.Role)
	out.User.Kind = string(p.Kind)
	out.AuthEnabled = s.authEnabled
	if p.Kind == auth.KindUser && s.auth != nil {
		first, err := s.auth.FirstPasswordInUse(ctx, p.Email)
		if err != nil {
			// A reminder, not a gate: the page is worth more than it.
			s.logger.Warn("could not check for the first password", "error", err)
		}
		out.FirstPassword = first
	}

	// What the principal actually holds, which for a key is the role narrowed
	// by its scopes.
	perms := make([]auth.Permission, 0, 24)
	for _, perm := range p.Role.Permissions() {
		if p.Can(perm) {
			perms = append(perms, perm)
		}
	}
	out.Permissions = perms

	out.DeniedSections = []auth.Section{}
	for _, section := range auth.AllSections() {
		if !p.CanSeeSection(section) {
			out.DeniedSections = append(out.DeniedSections, section)
		}
	}

	out.Scope.Mode = string(p.ScopeMode)
	if services := p.AllowedServices(); services != nil {
		out.Scope.Services = services
	} else {
		out.Scope.Services = []string{}
		out.Scope.Mode = string(auth.ScopeModeAll)
	}
	return out
}

type sessionResponse struct {
	ID         int64     `json:"id"`
	UserAgent  string    `json:"user_agent"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

// --- handlers ----------------------------------------------------------------

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) error {
	ip := s.clientIP(r)
	if !s.loginLimiter.allow(ip, s.now()) {
		// Deliberately before the store is touched: a spray costs the attacker
		// a connection and costs this process nothing.
		s.recordAudit(r, nil, "POST /api/v1/auth/login", "login", "", http.StatusTooManyRequests,
			map[string]any{"reason": "rate limited"})
		return &httpError{status: http.StatusTooManyRequests, code: "rate_limited",
			message: "too many login attempts from this address; wait a minute and try again"}
	}

	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	result, err := s.auth.LoginWithCode(r.Context(), req.Email, req.Password, req.Code, ip, r.UserAgent())
	if err != nil {
		status := http.StatusUnauthorized
		code := codeUnauthenticated
		message := "the email or password is wrong"
		if errors.Is(err, auth.ErrSecondFactorRequired) {
			// Not audited as a refusal: it is the first half of a sign-in that
			// usually completes a few seconds later.
			return &httpError{status: status, code: "second_factor_required",
				message: "enter the code from your authenticator app"}
		} else if errors.Is(err, auth.ErrInvalidSecondFactor) {
			code, message = "second_factor_invalid", "the sign-in code is wrong or was already used"
		} else if errors.Is(err, auth.ErrAccountLocked) {
			// Saying so is worth more than it costs: the person is already
			// authenticated enough to have locked the account, and without it
			// they retry into a wall.
			status, message = http.StatusLocked, accountLockedMessage
		} else if errors.Is(err, auth.ErrAccountDisabled) {
			status, message = http.StatusForbidden, "this account has been disabled"
		} else if !errors.Is(err, auth.ErrInvalidCredentials) {
			return err
		}

		s.recordAudit(r, nil, "POST /api/v1/auth/login", "login", auth.NormalizeEmail(req.Email), status,
			map[string]any{"outcome": "refused"})
		return &httpError{status: status, code: code, message: message}
	}

	secure := s.secureCookies(r)
	auth.SetSessionCookie(w, result.Token, result.Session.ExpiresAt, secure)
	auth.SetCSRFCookie(w, result.CSRFToken, result.Session.ExpiresAt, secure)

	s.recordAudit(r, result.Principal, "POST /api/v1/auth/login", "login", result.Principal.Email,
		http.StatusOK, map[string]any{"outcome": "success"})

	writeJSON(w, http.StatusOK, s.principalResponse(r.Context(), result.Principal))
	return nil
}

// handleLogout ends the session behind the request's own credential.
//
// It is public and idempotent: a browser holding a cookie that is already dead
// is exactly the browser that needs to log out, and answering it with a 401
// would leave the cookie in place.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) error {
	if token, _ := auth.TokenFromRequest(r); token != "" {
		if err := s.auth.Logout(r.Context(), token); err != nil {
			return err
		}
	}
	auth.ClearAuthCookies(w, s.secureCookies(r))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

const accountLockedMessage = "this account is locked after repeated failures; try again later"

func accountLocked() error {
	return &httpError{status: http.StatusLocked, code: "account_locked", message: accountLockedMessage}
}

// secureCookies says whether this response's cookies may only travel over TLS.
//
// The setting forces it on; without it, a request that came over HTTPS decides
// for itself, so an install put behind TLS later does not keep sending its
// session in the clear because a line in .env still says false. The forwarded
// header needs no trusted proxy here: whoever forges it only keeps their own
// browser from sending their own cookie back.
func (s *Server) secureCookies(r *http.Request) bool {
	return s.auth.Config().CookieSecure || r.TLS != nil ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, http.StatusOK, s.principalResponse(r.Context(), principal(r)))
	return nil
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.Kind != auth.KindUser || p.UserID == 0 {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "an API key has no password to change"}
	}

	var req changePasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	if err := s.auth.ChangePassword(r.Context(), p.UserID, req.CurrentPassword, req.NewPassword); err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			return &httpError{status: http.StatusBadRequest, code: codeBadRequest,
				message: "the current password is wrong"}
		case errors.Is(err, auth.ErrAccountLocked):
			return accountLocked()
		case errors.Is(err, auth.ErrWeakPassword):
			return badRequest("%s", err.Error())
		default:
			return err
		}
	}

	// Every other session is ended: a password change is usually a response to
	// the suspicion that somebody else has one.
	token, _ := auth.TokenFromRequest(r)
	if err := s.auth.RevokeOtherSessions(r.Context(), p.UserID, token); err != nil {
		s.logger.Warn("could not revoke the other sessions after a password change",
			"user", p.UserID, "error", err)
	}

	w.WriteHeader(http.StatusNoContent)
	return nil
}

// refuseKeySessions: a key carries its creator's id but is not one of their
// sessions. Without this an ingest key read where its creator was signed in,
// and "every session but this one" signed them out everywhere.
func refuseKeySessions(p *auth.Principal) error {
	if p.Kind == auth.KindAPIKey {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "an API key has no sessions; sign in to manage them"}
	}
	return nil
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := refuseKeySessions(p); err != nil {
		return err
	}
	sessions, err := s.auth.Sessions(r.Context(), p.UserID)
	if err != nil {
		return err
	}

	token, _ := auth.TokenFromRequest(r)
	currentHash := auth.HashToken(token)

	out := make([]sessionResponse, 0, len(sessions))
	for _, session := range sessions {
		out = append(out, sessionResponse{
			ID: session.ID, UserAgent: session.UserAgent, IP: session.IP,
			CreatedAt: session.CreatedAt, LastSeenAt: session.LastSeenAt,
			ExpiresAt: session.ExpiresAt, Current: session.TokenHash == currentHash,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
	return nil
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return badRequest("session id must be a number")
	}

	p := principal(r)
	if err := refuseKeySessions(p); err != nil {
		return err
	}
	// A session that is not theirs is reported as missing rather than
	// forbidden, so the ids of other people's sessions cannot be enumerated by
	// watching which ones answer differently.
	if err := s.auth.RevokeOwnSession(r.Context(), p.UserID, id); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("no such session")
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleRevokeOtherSessions ends every session of the caller's but the one
// making the request: "sign out everywhere else" in one statement, where the
// account page sent one DELETE per session.
func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := refuseKeySessions(p); err != nil {
		return err
	}
	token, _ := auth.TokenFromRequest(r)
	if err := s.auth.RevokeOtherSessions(r.Context(), p.UserID, token); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// whatsNewPrincipal is the person a "What's new" mark belongs to. A key is not
// somebody reading the console, and neither is the anonymous principal of an
// instance running without authentication: there is no row to keep it on.
func whatsNewPrincipal(r *http.Request) (*auth.Principal, error) {
	p := principal(r)
	if p.Kind != auth.KindUser || p.UserID == 0 {
		return nil, &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "only a signed-in person has a what's new mark"}
	}
	return p, nil
}

// handleWhatsNewSeen answers with the newest entry the caller has seen. Null is
// an account that has never opened the console. The entries are not here: they
// ship in the console's bundle, so news arrives exactly with what it describes.
func (s *Server) handleWhatsNewSeen(w http.ResponseWriter, r *http.Request) error {
	p, err := whatsNewPrincipal(r)
	if err != nil {
		return err
	}
	seen, err := s.auth.WhatsNewSeen(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]*int{"seen": seen})
	return nil
}

func (s *Server) handleMarkWhatsNewSeen(w http.ResponseWriter, r *http.Request) error {
	p, err := whatsNewPrincipal(r)
	if err != nil {
		return err
	}

	var req struct {
		Seen *int `json:"seen"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	// The column is an INTEGER: past this the store would answer with a 500.
	if req.Seen == nil || *req.Seen < 0 || *req.Seen > math.MaxInt32 {
		return badRequest("seen must be an entry's id")
	}

	if err := s.auth.MarkWhatsNewSeen(r.Context(), p.UserID, *req.Seen); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- helpers -----------------------------------------------------------------

// decodeJSON reads a bounded request body and refuses unknown fields, so a
// misspelled key is an error rather than a silently ignored setting.
func decodeJSON(w http.ResponseWriter, r *http.Request, into any) error {
	return decodeJSONUpTo(w, r, into, maxAuthBody)
}

// decodeJSONUpTo is decodeJSON for a body that may be larger than a login.
func decodeJSONUpTo(w http.ResponseWriter, r *http.Request, into any, limit int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return badRequest("the request body is not the JSON this endpoint expects: %s", err.Error())
	}
	return storableBody(into)
}

// storableBody refuses a decoded body with a NUL in one of its strings: legal
// JSON, and a value PostgreSQL has no way to hold.
func storableBody(body any) error {
	if raw, err := json.Marshal(body); err == nil && bytes.Contains(raw, []byte(`\u0000`)) {
		return badRequest("the request body holds a NUL character, which is not text")
	}
	return nil
}

// rateLimiter is a fixed-window counter per key.
//
// A window rather than a token bucket because the thing being limited is a
// human retrying a password: the burst it allows at a window boundary is not
// worth the extra state, and the memory it costs is bounded by a sweep.
type rateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
	swept  time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{hits: make(map[string][]time.Time), limit: limit, window: window}
}

func (l *rateLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	if now.Sub(l.swept) > l.window {
		// Without this the map grows by one entry per address that ever tried
		// to log in, which is a slow leak an attacker controls.
		for k, times := range l.hits {
			if len(times) == 0 || times[len(times)-1].Before(cutoff) {
				delete(l.hits, k)
			}
		}
		l.swept = now
	}

	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}
