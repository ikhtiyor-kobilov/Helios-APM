package auth

import "context"

// Kind says what kind of caller a Principal describes. A handler asks what a
// principal may do, not what it is; Kind exists for the audit row and for the
// one rule that differs between them, which is CSRF.
type Kind string

const (
	KindUser   Kind = "user"
	KindAPIKey Kind = "api_key"
)

// ScopeMode is how a user's visible services are decided.
//
// It is explicit rather than inferred from team membership because the
// inferred version has a trap: adding the first team to an unrestricted user
// would silently take away everything else they could see.
type ScopeMode string

const (
	ScopeModeAll   ScopeMode = "all"
	ScopeModeTeams ScopeMode = "teams"
)

// Quota bounds one key's ingest. Both halves are per process, per key.
type Quota struct {
	// RPS is requests per second, smoothed over a second's worth of tokens.
	RPS int
	// BytesPerMinute is the payload volume allowed in a rolling minute.
	BytesPerMinute int64
}

// Unlimited reports whether this quota constrains nothing, which is the state
// of every key issued before phase 18.
func (q Quota) Unlimited() bool { return q.RPS <= 0 && q.BytesPerMinute <= 0 }

// Principal is the resolved caller. Sessions and API keys both become one, so
// from a handler's side there is one question and one answer.
type Principal struct {
	Kind Kind

	UserID   int64
	APIKeyID int64
	// Quota is what this key may send. Zero on either half is unlimited, and a
	// user principal never carries one: a quota is a property of a machine
	// credential, not of a person at a screen.
	Quota Quota

	Email string
	// DisplayName is the person's name, or the key's name for a machine.
	DisplayName string

	Role Role
	// Scopes narrows an API key below its creator's role. It is nil for a user.
	Scopes []Scope

	ScopeMode ScopeMode
	// Services is the union of what this principal's teams and directly granted
	// applications may see. It is
	// meaningful only under ScopeModeTeams.
	Services []string

	// DeniedSections are the parts of the console this person is not shown.
	DeniedSections []Section
}

// Can reports whether the principal may do this.
//
// For a key the role and the scope must both allow it. Scope is the narrower of
// the two on purpose: a key minted by an admin but scoped to ingest is an
// ingest key, so leaking it does not leak the admin.
func (p *Principal) Can(perm Permission) bool {
	if p == nil || !p.Role.Can(perm) {
		return false
	}
	if p.Kind == KindAPIKey {
		return ScopesGrant(p.Scopes, perm)
	}
	return true
}

// AllowedServices returns the services this principal may see, or nil when it
// may see all of them.
//
// The distinction between nil and an empty slice matters downstream: nil means
// no predicate at all, and an empty non-nil slice means a predicate that
// matches nothing. Collapsing them would promote a user scoped to no teams
// into a user who can see everything.
func (p *Principal) AllowedServices() []string {
	if p == nil {
		return []string{}
	}
	// An instance operator who cannot see a service cannot debug it.
	if p.Role.AtLeast(RoleAdmin) {
		return nil
	}
	if p.ScopeMode != ScopeModeTeams {
		return nil
	}
	if p.Services == nil {
		return []string{}
	}
	return p.Services
}

// Label is what the audit log records as the actor.
//
// It is stored as text beside the foreign key so a deleted user's actions still
// say who took them.
func (p *Principal) Label() string {
	if p == nil {
		return "anonymous"
	}
	if p.Kind == KindAPIKey {
		return "api key " + p.DisplayName
	}
	return p.Email
}

// principalKey is unexported so nothing outside this package can put a
// Principal into a context without going through WithPrincipal.
type principalKey struct{}

// WithPrincipal carries the resolved caller down to the handlers.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom recovers the caller. The second return is false on a context
// that never went through the authentication middleware, which is a
// programming error rather than an anonymous request — an anonymous request
// carries an anonymous principal.
func PrincipalFrom(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}
