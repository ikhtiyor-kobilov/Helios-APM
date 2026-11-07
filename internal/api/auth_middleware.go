package api

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/helios-io/helios/internal/auth"
)

// Identity at the edge. Three things happen here, in this order: a credential
// becomes a principal, a cookie-authenticated write proves it was meant, and a
// mutating request leaves a record.
//
// Handlers see none of it. They receive a principal on the context and are
// registered with the permission they need, so a route added without a
// permission is a compile-time argument rather than an open endpoint nobody
// noticed.

// Error codes for the identity layer, in the same vocabulary as respond.go.
const (
	codeUnauthenticated = "unauthenticated"
	codeForbidden       = "forbidden"
	codeCSRF            = "csrf_token_mismatch"
)

// safeMethods never mutate, so they need neither a CSRF token nor an audit row.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// authenticate resolves the credential on the request and puts the principal on
// the context.
//
// An anonymous request is not rejected here. It carries no principal, and the
// per-route permission check is what turns that into a 401 — which is how
// /api/v1/health stays reachable without a credential.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authEnabled {
			// Every route behaves exactly as it did before identity existed.
			// This is what keeps HELIOS_AUTH_ENABLED=false honest rather than
			// subtly different.
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), auth.AnonymousPrincipal())))
			return
		}

		token, viaCookie := auth.TokenFromRequest(r)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}

		principal, err := s.auth.Resolve(r.Context(), token, viaCookie)
		if err != nil {
			dead := errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrSessionExpired) ||
				errors.Is(err, auth.ErrAccountDisabled)
			if !dead {
				// Not an answer about the credential but a failure to get one:
				// the store timed out, or the client left before it replied.
				// Either way the cookie may be perfectly good, so it is not
				// touched — clearing it signed people out on a database blip —
				// and the request is refused as unavailable rather than
				// unauthenticated, which the console would take as a sign-out.
				if r.Context().Err() == nil {
					s.logger.Error("could not resolve a credential", "error", err)
				}
				writeError(w, http.StatusServiceUnavailable, codeUnavailable,
					"the session could not be checked; try again")
				return
			}
			// A dead cookie is cleared on the way out. Leaving it in place
			// would make every subsequent request a 401 until the person
			// thought to clear their own browser storage.
			if viaCookie {
				auth.ClearAuthCookies(w, s.auth.Config().CookieSecure)
			}
			next.ServeHTTP(w, r)
			return
		}

		if viaCookie && !safeMethod(r.Method) && !validCSRF(r) {
			// SameSite=Lax already blocks the cross-site form post, but that
			// is a browser behaviour and not a server guarantee.
			writeError(w, http.StatusForbidden, codeCSRF,
				"this request needs the "+auth.CSRFHeader+" header to match the "+auth.CSRFCookie+" cookie")
			return
		}

		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
	})
}

// validCSRF implements the double-submit check: the page can read the cookie
// and echo it, and a page on another origin cannot.
func validCSRF(r *http.Request) bool {
	header := r.Header.Get(auth.CSRFHeader)
	if header == "" {
		return false
	}
	cookie, err := r.Cookie(auth.CSRFCookie)
	if err != nil || cookie.Value == "" {
		return false
	}
	return cookie.Value == header
}

// require refuses a request whose principal does not hold the permission.
//
// The empty permission means the route is public. Only the health check uses
// it: a health check that needs a credential is a health check that pages when
// the credential expires.
func (s *Server) require(perm auth.Permission, next http.Handler) http.Handler {
	if perm == "" {
		return next
	}
	needsPermission := perm != permAny
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			// The header is what tells a client to go and get a credential
			// rather than to give up.
			w.Header().Set("WWW-Authenticate", `Bearer realm="helios"`)
			writeError(w, http.StatusUnauthorized, codeUnauthenticated,
				"this endpoint needs a session or an API key")
			return
		}
		if needsPermission && !principal.Can(perm) {
			// Naming the permission is not a disclosure: the caller already
			// knows who they are, and "forbidden" with no detail is the
			// difference between a fixable and an unfixable error.
			writeError(w, http.StatusForbidden, codeForbidden,
				"this endpoint needs the "+string(perm)+" permission")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireSection refuses a request for a part of the console this person is not
// shown. It runs after require, so somebody with no credential is told to get one
// rather than which sections exist.
func (s *Server) requireSection(pattern string, next http.Handler) http.Handler {
	section := auth.SectionOfRoute(pattern)
	if section == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !principal(r).CanSeeSection(section) {
			writeError(w, http.StatusForbidden, codeForbidden,
				"this account has no access to the "+string(section)+" section")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// audited writes one row per mutating request.
//
// It wraps the handler rather than sitting in the outer chain because it needs
// the route pattern, which only exists once the mux has matched. Handlers add
// nothing for the common case, which is the point: an audit trail assembled by
// remembering to call a function is an audit trail with holes.
func (s *Server) audited(method, pattern string, next http.Handler) http.Handler {
	if safeMethod(method) {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		principal, _ := auth.PrincipalFrom(r.Context())
		s.recordAudit(r, principal, method+" "+pattern, "", "", rec.status, nil)
	})
}

// recordAudit is the explicit path, for the security events the generic
// middleware cannot see: a login, a failure, a lockout.
func (s *Server) recordAudit(r *http.Request, p *auth.Principal, action, targetKind, targetID string, status int, metadata map[string]any) {
	entry := auth.AuditEntry{
		ActorLabel: p.Label(),
		Action:     action,
		TargetKind: targetKind,
		TargetID:   targetID,
		StatusCode: status,
		IP:         s.clientIP(r),
		UserAgent:  r.UserAgent(),
		Metadata:   metadata,
		OccurredAt: s.now(),
	}
	if p != nil {
		entry.ActorUserID = p.UserID
		entry.ActorAPIKeyID = p.APIKeyID
	}
	s.audit.Append(r.Context(), entry)
}

// clientIP is the address to record and to rate-limit by.
//
// X-Forwarded-For is only believed when the peer is a configured proxy, and
// then read from the right: every hop appends what it saw, so the rightmost
// entry that is not one of our own proxies is the first address nobody could
// forge. Taking the leftmost entry let any client pick its own address — a
// fresh one per login attempt walked straight past the limiter.
func (s *Server) clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peer = host
	}
	if !s.trusted(peer) {
		return peer
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if hop == "" {
			continue
		}
		if !s.trusted(hop) {
			return hop
		}
		peer = hop
	}
	return peer
}

func (s *Server) trusted(addr string) bool {
	if len(s.trustedProxies) == 0 {
		return false
	}
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range s.trustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// principal is what a handler calls. It never returns nil: with authentication
// off the middleware installs an anonymous owner, and with it on the permission
// check has already refused anyone who reached a handler without one.
func principal(r *http.Request) *auth.Principal {
	if p, ok := auth.PrincipalFrom(r.Context()); ok {
		return p
	}
	return &auth.Principal{Kind: auth.KindUser, Role: "", ScopeMode: auth.ScopeModeAll}
}
