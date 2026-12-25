package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/config"
	"github.com/sirius-io/sirius/internal/model"
)

// Errors the API turns into status codes. They are distinguished here and
// deliberately flattened at the edge: a caller learns that a login failed, not
// which of the reasons applied.
var (
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrAccountLocked      = errors.New("auth: account locked")
	ErrAccountDisabled    = errors.New("auth: account disabled")
	ErrSessionExpired     = errors.New("auth: session expired")
	ErrForbidden          = errors.New("auth: forbidden")
)

// touchInterval is how stale last_seen_at is allowed to get before a request
// pays for a write. The idle timeout is measured in hours, so a minute of
// imprecision costs nothing and saves a write on every request.
const touchInterval = time.Minute

// User is an account in the control plane.
type User struct {
	ID           int64
	Email        string
	DisplayName  string
	Role         Role
	PasswordHash string
	ScopeMode    ScopeMode
	IsActive     bool
	// DeniedSections narrows what the console shows this person. See Section.
	DeniedSections []Section

	FailedLoginCount int
	LockedUntil      *time.Time
	LastLoginAt      *time.Time

	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewUser is what CreateUser is given. It carries a hash, never a password:
// the only place a plaintext password exists is inside the Authenticator.
type NewUser struct {
	Email        string
	DisplayName  string
	Role         Role
	PasswordHash string
	CreatedBy    int64
}

// UserPatch is a partial update. Nil fields are left alone, which is what lets
// one endpoint change a role without also resetting a display name.
type UserPatch struct {
	DisplayName *string
	Role        *Role
	IsActive    *bool
	ScopeMode   *ScopeMode
}

// Session is one logged-in browser.
type Session struct {
	ID         int64
	UserID     int64
	TokenHash  string
	UserAgent  string
	IP         string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
}

// APIKey is a machine credential.
type APIKey struct {
	ID        int64
	Name      string
	KeyHash   string
	KeyPrefix string
	Scopes    []Scope
	// Service is the service quick setup minted this key for, empty for a key
	// created by hand. It is what lets a second visit to the wizard show the
	// key that is already live instead of issuing another one nobody can tell
	// apart from the first.
	Service   string
	CreatedBy int64
	// QuotaRPS and QuotaBytesPerMinute bound what this key may send. Zero is
	// unlimited on both, which is what every key issued before phase 18 has:
	// an upgrade must not start refusing traffic that was flowing yesterday.
	QuotaRPS            int
	QuotaBytesPerMinute int64
	LastUsedAt          *time.Time
	ExpiresAt           *time.Time
	RevokedAt           *time.Time
	CreatedAt           time.Time
}

// Store is the control-plane state the Authenticator needs.
//
// It is declared here rather than in the storage package, the way internal/api
// declares its own Store: the login flow is tested against a fake, and the
// Postgres implementation satisfies this without knowing it exists.
type Store interface {
	CountUsers(ctx context.Context) (int, error)
	CreateUser(ctx context.Context, u NewUser) (User, error)
	UserByID(ctx context.Context, id int64) (User, error)
	UserByEmail(ctx context.Context, email string) (User, error)
	SetPasswordHash(ctx context.Context, id int64, hash string) error
	WhatsNewSeen(ctx context.Context, id int64) (*int, error)
	MarkWhatsNewSeen(ctx context.Context, id int64, seen int) error
	RecordLoginSuccess(ctx context.Context, id int64, at time.Time) error
	RecordLoginFailure(ctx context.Context, id int64, max int, lockout time.Duration, at time.Time) (locked bool, err error)

	CreateSession(ctx context.Context, s Session) (Session, error)
	SessionByTokenHash(ctx context.Context, hash string) (Session, User, error)
	TouchSession(ctx context.Context, id int64, at time.Time) error
	RevokeSession(ctx context.Context, id int64) error
	RevokeUserSessionsExcept(ctx context.Context, userID, keep int64) error
	ListSessions(ctx context.Context, userID int64) ([]Session, error)

	CreateAPIKey(ctx context.Context, k APIKey) (APIKey, error)
	APIKeyByHash(ctx context.Context, hash string) (APIKey, User, error)
	TouchAPIKey(ctx context.Context, id int64, at time.Time) error

	ServicesForUser(ctx context.Context, userID int64) ([]string, error)
	AppendAudit(ctx context.Context, e AuditEntry) error

	// Invitations sit in Store rather than Directory because the Authenticator
	// runs the flow itself: a token is a credential, and minting or spending
	// one is not something an administration screen should be able to do
	// behind this package's back.
	CreateInvitation(ctx context.Context, inv Invitation) (Invitation, error)
	InvitationByTokenHash(ctx context.Context, hash string) (Invitation, error)
	// AcceptInvitation marks the invitation spent and creates its account in
	// one transaction.
	AcceptInvitation(ctx context.Context, id int64, at time.Time, u NewUser) (User, error)

	// TOTPForUser returns model.ErrNotFound for an account with no second
	// factor; SaveTOTP replaces the account's record whole.
	TOTPForUser(ctx context.Context, userID int64) (TOTP, error)
	SaveTOTP(ctx context.Context, t TOTP) error
	// SpendTOTP replaces the record only if it still is what was read, and says
	// whether it did: two sign-ins racing with one code must not both pass.
	SpendTOTP(ctx context.Context, read, spent TOTP) (bool, error)
	DeleteTOTP(ctx context.Context, userID int64) error
}

// Directory is Store plus the listing and editing the admin endpoints need. It
// is separate so the login flow's fake stays small: most of what protects the
// API is exercised without implementing user administration.
type Directory interface {
	Store

	ListUsers(ctx context.Context) ([]User, error)
	UpdateUser(ctx context.Context, id int64, p UserPatch) (User, error)
	DeleteUser(ctx context.Context, id int64) error

	ListAPIKeys(ctx context.Context) ([]APIKey, error)
	RevokeAPIKey(ctx context.Context, id int64) error

	ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, error)
	DeleteExpiredSessions(ctx context.Context, before time.Time) (int64, error)

	ListInvitations(ctx context.Context) ([]Invitation, error)
	DeleteInvitation(ctx context.Context, id int64) error

	ListTeams(ctx context.Context) ([]Team, error)
	TeamByID(ctx context.Context, id int64) (Team, error)
	CreateTeam(ctx context.Context, name, description string) (Team, error)
	UpdateTeam(ctx context.Context, id int64, p TeamPatch) (Team, error)
	DeleteTeam(ctx context.Context, id int64) error
	// The membership and service lists are replaced rather than edited one
	// entry at a time: the console shows the whole set, so a diff computed in
	// the browser and applied here is one round trip and cannot interleave
	// with another editor's into a state neither of them chose.
	SetTeamMembers(ctx context.Context, id int64, userIDs []int64) (Team, error)
	SetTeamServices(ctx context.Context, id int64, services []ServiceRef) (Team, error)

	// UserApplications is the applications granted to this person directly.
	UserApplications(ctx context.Context, id int64) ([]string, error)
	// SetUserAccess replaces who may see what in one write: a half-applied grant
	// is an account seeing something nobody chose.
	SetUserAccess(ctx context.Context, id int64, access UserAccess) (User, error)
	UserPreferences(ctx context.Context, id int64) (Preferences, error)
	SetUserPreferences(ctx context.Context, id int64, p Preferences) error
}

// UserAccess is the part of an account an administrator's access form sets.
type UserAccess struct {
	ScopeMode      ScopeMode
	Applications   []string
	DeniedSections []Section
}

// Options configures an Authenticator.
type Options struct {
	Store  Store
	Config config.AuthConfig
	Logger *slog.Logger
	// Now is injectable so a test can move a session past its idle window
	// without sleeping.
	Now func() time.Time
}

// Authenticator resolves credentials to principals and is the only place a
// plaintext password or a plaintext token is handled.
type Authenticator struct {
	store  Store
	cfg    config.AuthConfig
	params Params
	logger *slog.Logger
	now    func() time.Time

	// firstPassword remembers which password hash was last compared with the
	// one the deployment's settings carry, and the answer.
	firstPassword struct {
		sync.Mutex
		hash  string
		inUse bool
	}
}

func NewAuthenticator(opts Options) (*Authenticator, error) {
	if opts.Store == nil {
		return nil, errors.New("auth: Authenticator requires a Store")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	params := DefaultParams()
	if opts.Config.Argon2MemoryKiB > 0 {
		params.MemoryKiB = opts.Config.Argon2MemoryKiB
		params.Time = opts.Config.Argon2Time
		params.Parallelism = opts.Config.Argon2Parallelism
	}

	return &Authenticator{
		store:  opts.Store,
		cfg:    opts.Config,
		params: params,
		logger: opts.Logger,
		now:    func() time.Time { return opts.Now().UTC() },
	}, nil
}

// LoginResult is what a successful login produces. The two tokens are returned
// rather than written to a response so the transport decides how they travel.
type LoginResult struct {
	Principal *Principal
	Session   Session
	Token     string
	CSRFToken string
}

// Login verifies a password and mints a session.
func (a *Authenticator) Login(ctx context.Context, email, password, ip, userAgent string) (LoginResult, error) {
	return a.LoginWithCode(ctx, email, password, "", ip, userAgent)
}

// LoginWithCode is Login for an account that may have two-step sign-in on:
// code is a TOTP code or a recovery code, and is ignored for one without.
func (a *Authenticator) LoginWithCode(ctx context.Context, email, password, code, ip, userAgent string) (LoginResult, error) {
	now := a.now()
	email = NormalizeEmail(email)

	user, err := a.store.UserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// Spend what a real verification costs. Without this the response
			// time says whether the address has an account.
			VerifyDummy(password, a.params)
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, fmt.Errorf("auth: look up %s: %w", email, err)
	}

	needsRehash, err := a.verifyOwnPassword(ctx, user, password)
	if err != nil {
		return LoginResult{}, err
	}
	// Only after the password held: said to anybody who typed the address, it
	// would tell a stranger which accounts exist here.
	if !user.IsActive {
		return LoginResult{}, ErrAccountDisabled
	}

	if needsRehash {
		// The operator raised the cost since this password was stored. This is
		// the one moment the plaintext is available to rewrite it.
		if hash, herr := HashPassword(password, a.params); herr == nil {
			if serr := a.store.SetPasswordHash(ctx, user.ID, hash); serr != nil {
				a.logger.Warn("could not rewrite a password at the new cost", "user", user.ID, "error", serr)
			}
		}
	}

	// The second factor is asked for only after the password held, and a wrong
	// code counts towards the lockout like a wrong password: six digits are
	// guessable in a way a passphrase is not.
	second, err := a.store.TOTPForUser(ctx, user.ID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return LoginResult{}, fmt.Errorf("auth: second factor for %d: %w", user.ID, err)
	}
	if err == nil && second.EnabledAt != nil {
		if strings.TrimSpace(code) == "" {
			return LoginResult{}, ErrSecondFactorRequired
		}
		updated, ok := checkSecondFactor(second, code, now)
		if !ok {
			a.recordFailure(ctx, user, now)
			return LoginResult{}, ErrInvalidSecondFactor
		}
		spent, err := a.store.SpendTOTP(ctx, second, updated)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auth: spend sign-in code: %w", err)
		}
		if !spent {
			// Another sign-in used this code between the read and the write.
			return LoginResult{}, ErrInvalidSecondFactor
		}
	}

	if err := a.store.RecordLoginSuccess(ctx, user.ID, now); err != nil {
		return LoginResult{}, fmt.Errorf("auth: record login: %w", err)
	}

	token, hash, err := NewToken()
	if err != nil {
		return LoginResult{}, err
	}
	csrf, _, err := NewToken()
	if err != nil {
		return LoginResult{}, err
	}

	session, err := a.store.CreateSession(ctx, Session{
		UserID:     user.ID,
		TokenHash:  hash,
		UserAgent:  userAgent,
		IP:         ip,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(a.cfg.SessionTTL),
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: create session: %w", err)
	}

	principal, err := a.principalFor(ctx, user)
	if err != nil {
		return LoginResult{}, err
	}

	return LoginResult{Principal: principal, Session: session, Token: token, CSRFToken: csrf}, nil
}

// verifyOwnPassword checks a password somebody typed as their own, at sign-in
// and again where a signed-in person proves it is them. Both count towards the
// one lockout: a borrowed session must not be a way to guess the password
// without the limit the login form has.
func (a *Authenticator) verifyOwnPassword(ctx context.Context, user User, password string) (needsRehash bool, err error) {
	now := a.now()
	if user.LockedUntil != nil && now.Before(*user.LockedUntil) {
		return false, ErrAccountLocked
	}
	ok, needsRehash := VerifyPassword(user.PasswordHash, password, a.params)
	if !ok {
		a.recordFailure(ctx, user, now)
		return false, ErrInvalidCredentials
	}
	return needsRehash, nil
}

func (a *Authenticator) recordFailure(ctx context.Context, user User, now time.Time) {
	locked, err := a.store.RecordLoginFailure(ctx, user.ID, a.cfg.LoginMaxAttempts, a.cfg.LoginLockout, now)
	if err != nil {
		a.logger.Error("could not record a failed login", "user", user.ID, "error", err)
	}
	if locked {
		a.logger.Warn("account locked after repeated failures", "user", user.ID)
	}
}

// Logout revokes the session behind a token. It is idempotent: a token that
// resolves to nothing is already logged out, and saying so as an error would
// make a double-click an error page.
func (a *Authenticator) Logout(ctx context.Context, token string) error {
	session, _, err := a.store.SessionByTokenHash(ctx, HashToken(token))
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("auth: look up session: %w", err)
	}
	return a.store.RevokeSession(ctx, session.ID)
}

// Resolve turns a credential into a principal.
//
// viaCookie is not used to decide validity — a token is a token — but it is
// what the middleware uses afterwards to decide whether CSRF applies, so it is
// threaded through here to keep the two decisions reading from one source.
func (a *Authenticator) Resolve(ctx context.Context, credential string, viaCookie bool) (*Principal, error) {
	if credential == "" {
		return nil, ErrInvalidCredentials
	}
	if _, isKey := ParseAPIKey(credential); isKey {
		return a.resolveAPIKey(ctx, credential)
	}
	return a.resolveSession(ctx, credential)
}

func (a *Authenticator) resolveSession(ctx context.Context, token string) (*Principal, error) {
	now := a.now()

	session, user, err := a.store.SessionByTokenHash(ctx, HashToken(token))
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("auth: look up session: %w", err)
	}

	// Two expiries, two questions. The absolute one bounds a stolen token
	// however much it is used; the idle one ends a session nobody came back to.
	if !now.Before(session.ExpiresAt) || now.Sub(session.LastSeenAt) > a.cfg.SessionIdleTimeout {
		return nil, ErrSessionExpired
	}
	if !user.IsActive {
		return nil, ErrAccountDisabled
	}

	if now.Sub(session.LastSeenAt) > touchInterval {
		if err := a.store.TouchSession(ctx, session.ID, now); err != nil {
			// Losing a touch costs precision on the idle timeout and nothing
			// else, so it must not fail the request.
			a.logger.Warn("could not touch a session", "session", session.ID, "error", err)
		}
	}

	return a.principalFor(ctx, user)
}

func (a *Authenticator) resolveAPIKey(ctx context.Context, plain string) (*Principal, error) {
	now := a.now()

	key, owner, err := a.store.APIKeyByHash(ctx, HashAPIKey(plain))
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("auth: look up api key: %w", err)
	}
	if key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
		return nil, ErrSessionExpired
	}
	// A key outlives the person who made it only as far as their account: a
	// departed employee's key stops working when their account is disabled.
	if owner.ID != 0 && !owner.IsActive {
		return nil, ErrAccountDisabled
	}

	if key.LastUsedAt == nil || now.Sub(*key.LastUsedAt) > touchInterval {
		if err := a.store.TouchAPIKey(ctx, key.ID, now); err != nil {
			a.logger.Warn("could not touch an api key", "key", key.ID, "error", err)
		}
	}

	if owner.Role == "" {
		// A key whose creator was deleted keeps working at the weakest role
		// rather than at the strongest, which is the safe direction to fail.
		owner.Role = RoleViewer
	}
	if owner.ScopeMode == "" {
		owner.ScopeMode = ScopeModeAll
	}

	// The creator's scope as it is now, not as it was when they made the key: an
	// administrator who became a viewer of one team would otherwise keep reading
	// everything through a key from before.
	p, err := a.principalFor(ctx, owner)
	if err != nil {
		return nil, err
	}
	p.Kind = KindAPIKey
	p.APIKeyID = key.ID
	p.Quota = Quota{RPS: key.QuotaRPS, BytesPerMinute: key.QuotaBytesPerMinute}
	p.DisplayName = key.Name
	p.Scopes = key.Scopes
	return p, nil
}

// principalFor loads the service scope a user's teams grant, if any.
func (a *Authenticator) principalFor(ctx context.Context, user User) (*Principal, error) {
	p := &Principal{
		Kind:        KindUser,
		UserID:      user.ID,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		Role:        user.Role,
		ScopeMode:   user.ScopeMode,

		DeniedSections: user.DeniedSections,
	}

	// Admins and owners are never scoped, so their teams are not worth a query.
	if user.ScopeMode == ScopeModeTeams && !user.Role.AtLeast(RoleAdmin) {
		services, err := a.store.ServicesForUser(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("auth: load service scope: %w", err)
		}
		if services == nil {
			services = []string{}
		}
		p.Services = services
	}

	return p, nil
}

// ChangePassword rotates a user's own password.
func (a *Authenticator) ChangePassword(ctx context.Context, userID int64, current, next string) error {
	user, err := a.store.UserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: load user: %w", err)
	}
	if _, err := a.verifyOwnPassword(ctx, user, current); err != nil {
		return err
	}
	if err := ValidatePassword(next); err != nil {
		return err
	}
	hash, err := HashPassword(next, a.params)
	if err != nil {
		return err
	}
	return a.store.SetPasswordHash(ctx, userID, hash)
}

// WhatsNewSeen is the newest "What's new" entry a user has seen, or nil when
// they have never opened the console.
func (a *Authenticator) WhatsNewSeen(ctx context.Context, userID int64) (*int, error) {
	return a.store.WhatsNewSeen(ctx, userID)
}

// MarkWhatsNewSeen records that a user has seen everything up to an entry. The
// mark only moves forward.
func (a *Authenticator) MarkWhatsNewSeen(ctx context.Context, userID int64, seen int) error {
	return a.store.MarkWhatsNewSeen(ctx, userID, seen)
}

// CreateUser adds an account on an actor's behalf.
func (a *Authenticator) CreateUser(ctx context.Context, actor *Principal, email, displayName string, role Role, password string) (User, error) {
	if _, err := ParseRole(string(role)); err != nil {
		return User{}, err
	}
	// An admin runs the instance; an owner decides who else may. Checking rank
	// rather than a permission is what stops an admin minting an owner and
	// promoting themselves by proxy.
	if actor == nil || !actor.Role.AtLeast(role) {
		return User{}, fmt.Errorf("%w: creating a %s needs at least that role", ErrForbidden, role)
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password, a.params)
	if err != nil {
		return User{}, err
	}

	email = NormalizeEmail(email)
	if displayName == "" {
		displayName = email
	}
	return a.store.CreateUser(ctx, NewUser{
		Email: email, DisplayName: displayName, Role: role,
		PasswordHash: hash, CreatedBy: actor.UserID,
	})
}

// NewAPIKeyRequest is what IssueAPIKey is given. It is a struct because quick
// setup adds a fourth field, and a fourth positional argument is the point at
// which a call site stops being readable.
type NewAPIKeyRequest struct {
	Name      string
	Scopes    []Scope
	ExpiresAt *time.Time
	// Service ties the key to what it was minted for. Optional.
	Service string
	// The per-key ingest limits. Zero on either is unlimited.
	QuotaRPS            int
	QuotaBytesPerMinute int64
}

// IssueAPIKey mints a key and returns the plaintext exactly once.
func (a *Authenticator) IssueAPIKey(ctx context.Context, actor *Principal, req NewAPIKeyRequest) (APIKey, string, error) {
	if actor == nil {
		return APIKey{}, "", ErrForbidden
	}
	if strings.TrimSpace(req.Name) == "" {
		return APIKey{}, "", errors.New("auth: a key needs a name; an unnamed key cannot be revoked with confidence")
	}
	if len(req.Scopes) == 0 {
		return APIKey{}, "", errors.New("auth: a key needs at least one scope")
	}
	// A key must never be a way to gain what its creator did not have.
	for _, scope := range req.Scopes {
		for perm := range scopePermissions[scope] {
			if !actor.Role.Can(perm) {
				return APIKey{}, "", fmt.Errorf("%w: scope %s grants %s, which a %s does not hold",
					ErrForbidden, scope, perm, actor.Role)
			}
		}
	}

	plain, prefix, hash, err := NewAPIKey()
	if err != nil {
		return APIKey{}, "", err
	}
	if req.QuotaRPS < 0 || req.QuotaBytesPerMinute < 0 {
		return APIKey{}, "", errors.New("auth: a quota is zero (unlimited) or a positive number")
	}
	key, err := a.store.CreateAPIKey(ctx, APIKey{
		Name: req.Name, KeyHash: hash, KeyPrefix: prefix, Scopes: req.Scopes,
		Service:             strings.TrimSpace(req.Service),
		QuotaRPS:            req.QuotaRPS,
		QuotaBytesPerMinute: req.QuotaBytesPerMinute,
		CreatedBy:           actor.UserID, ExpiresAt: req.ExpiresAt, CreatedAt: a.now(),
	})
	if err != nil {
		return APIKey{}, "", fmt.Errorf("auth: create api key: %w", err)
	}
	return key, plain, nil
}

// Bootstrap creates the first owner, and only the first.
//
// It never overwrites an existing account: an instance that already has users
// has an owner, and silently resetting them from an environment variable is
// how a leaked .env becomes a takeover.
func (a *Authenticator) Bootstrap(ctx context.Context, email, password string) (User, bool, error) {
	if email = NormalizeEmail(email); email == "" {
		return User{}, false, errors.New("auth: bootstrap needs an email address")
	}
	// Validated before the count, so a bad password is reported as a bad
	// password rather than silently ignored on a populated instance.
	if err := ValidatePassword(password); err != nil {
		return User{}, false, err
	}

	count, err := a.store.CountUsers(ctx)
	if err != nil {
		return User{}, false, fmt.Errorf("auth: count users: %w", err)
	}
	if count > 0 {
		return User{}, false, nil
	}

	hash, err := HashPassword(password, a.params)
	if err != nil {
		return User{}, false, err
	}
	user, err := a.store.CreateUser(ctx, NewUser{
		Email: email, DisplayName: email, Role: RoleOwner, PasswordHash: hash,
	})
	if err != nil {
		return User{}, false, fmt.Errorf("auth: create owner: %w", err)
	}
	return user, true, nil
}

// FirstPasswordInUse reports whether an account still signs in with the
// password the deployment's settings created it with. That one is written in a
// file, and in the shipped .env it is the same for every install, so whoever
// holds the account is told until it is changed.
//
// Comparing costs a full password hash and the answer is asked for on every
// page load, so it is worked out once for each stored hash: a password changed
// here, on another replica or from the command line is a new hash.
func (a *Authenticator) FirstPasswordInUse(ctx context.Context, email string) (bool, error) {
	email = NormalizeEmail(email)
	if email == "" || a.cfg.BootstrapPassword == "" || email != NormalizeEmail(a.cfg.BootstrapEmail) {
		return false, nil
	}
	user, err := a.store.UserByEmail(ctx, email)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("auth: load user: %w", err)
	}

	a.firstPassword.Lock()
	defer a.firstPassword.Unlock()
	if a.firstPassword.hash != user.PasswordHash {
		inUse, _ := VerifyPassword(user.PasswordHash, a.cfg.BootstrapPassword, a.params)
		a.firstPassword.hash, a.firstPassword.inUse = user.PasswordHash, inUse
	}
	return a.firstPassword.inUse, nil
}

// ResetPassword rewrites an account's password without knowing the old one. It
// is the documented recovery from a lost owner password and is reachable only
// from the command line, never from the API.
func (a *Authenticator) ResetPassword(ctx context.Context, email, password string) (User, error) {
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	user, err := a.store.UserByEmail(ctx, NormalizeEmail(email))
	if err != nil {
		return User{}, fmt.Errorf("auth: look up %s: %w", email, err)
	}
	hash, err := HashPassword(password, a.params)
	if err != nil {
		return User{}, err
	}
	if err := a.store.SetPasswordHash(ctx, user.ID, hash); err != nil {
		return User{}, err
	}
	// A reset that leaves the old sessions alive has not locked anyone out of
	// anything.
	if err := a.store.RevokeUserSessionsExcept(ctx, user.ID, 0); err != nil {
		a.logger.Warn("could not revoke sessions after a password reset", "user", user.ID, "error", err)
	}
	return user, nil
}

// Config exposes the settings the transport needs — cookie flags and session
// lifetime — without handing it the whole Authenticator's internals.
func (a *Authenticator) Config() config.AuthConfig { return a.cfg }

// AnonymousPrincipal is what the middleware installs when authentication is
// switched off. It is an owner so every route behaves exactly as it did before
// this phase, which is what keeps SIRIUS_AUTH_ENABLED=false honest.
func AnonymousPrincipal() *Principal {
	return &Principal{
		Kind:        KindUser,
		Email:       "anonymous",
		DisplayName: "anonymous",
		Role:        RoleOwner,
		ScopeMode:   ScopeModeAll,
	}
}

// NormalizeEmail is how an address is compared and stored: trimmed and lower
// cased, so "SRE@Example.com " and "sre@example.com" are one account.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Sessions lists a user's live sessions, so a person can see where they are
// logged in and end one they do not recognise.
func (a *Authenticator) Sessions(ctx context.Context, userID int64) ([]Session, error) {
	return a.store.ListSessions(ctx, userID)
}

// RevokeOwnSession ends one of a user's own sessions.
//
// Ownership is checked by listing rather than by fetching the session by id: a
// session that is not theirs must be indistinguishable from one that does not
// exist, or the ids of other people's sessions can be enumerated.
func (a *Authenticator) RevokeOwnSession(ctx context.Context, userID, sessionID int64) error {
	sessions, err := a.store.ListSessions(ctx, userID)
	if err != nil {
		return fmt.Errorf("auth: list sessions: %w", err)
	}
	for _, s := range sessions {
		if s.ID == sessionID {
			return a.store.RevokeSession(ctx, sessionID)
		}
	}
	return model.ErrNotFound
}

// RevokeOtherSessions ends every session but the one holding this token. A
// password change is usually a response to the suspicion that somebody else
// has a session, so leaving the others alive would defeat it.
func (a *Authenticator) RevokeOtherSessions(ctx context.Context, userID int64, keepToken string) error {
	var keep int64
	if keepToken != "" {
		if session, _, err := a.store.SessionByTokenHash(ctx, HashToken(keepToken)); err == nil {
			keep = session.ID
		}
	}
	return a.store.RevokeUserSessionsExcept(ctx, userID, keep)
}

// SetUserPassword is an administrative reset: it does not know the old
// password, so it checks rank instead.
//
// Every session of the target ends. An administrative reset that leaves them
// alive has not taken the account back from anybody.
func (a *Authenticator) SetUserPassword(ctx context.Context, actor *Principal, target User, password string) error {
	if actor == nil || !actor.Role.AtLeast(target.Role) {
		return fmt.Errorf("%w: resetting a %s needs at least that role", ErrForbidden, target.Role)
	}
	if err := ValidatePassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password, a.params)
	if err != nil {
		return err
	}
	if err := a.store.SetPasswordHash(ctx, target.ID, hash); err != nil {
		return err
	}
	return a.store.RevokeUserSessionsExcept(ctx, target.ID, 0)
}
