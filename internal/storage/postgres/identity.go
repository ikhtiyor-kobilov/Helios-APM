package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// Identity is the control plane's other half: who may call, and what they did.
// It is one store rather than five because users, sessions, keys, teams and the
// audit log are read together on nearly every request, and splitting them would
// mean five round trips to answer one question.

const userColumns = `id, email, display_name, role, password_hash, scope_mode, is_active,
	failed_login_count, locked_until, last_login_at, created_at, updated_at, denied_sections`

const sessionColumns = `id, user_id, token_hash, user_agent, ip, created_at, last_seen_at, expires_at, revoked_at`

const apiKeyColumns = `id, name, key_hash, key_prefix, scopes, created_by,
	last_used_at, expires_at, revoked_at, created_at, service_name,
	quota_rps, quota_bytes_per_minute`

// IdentityStore implements auth.Directory against PostgreSQL.
type IdentityStore struct {
	client *Client
}

func NewIdentityStore(c *Client) *IdentityStore { return &IdentityStore{client: c} }

// The interface is asserted here rather than discovered at wiring time: a
// missing method should fail the build, not the first login after a deploy.
var _ auth.Directory = (*IdentityStore)(nil)

// --- users -------------------------------------------------------------------

func (s *IdentityStore) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

func (s *IdentityStore) CreateUser(ctx context.Context, u auth.NewUser) (auth.User, error) {
	var createdBy any
	if u.CreatedBy > 0 {
		createdBy = u.CreatedBy
	}

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO users (email, display_name, role, password_hash, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+userColumns,
		auth.NormalizeEmail(u.Email), u.DisplayName, string(u.Role), u.PasswordHash, createdBy)

	user, err := scanUser(row)
	if err != nil {
		if isUniqueViolation(err) {
			return auth.User{}, model.ErrConflict
		}
		return auth.User{}, fmt.Errorf("create user %s: %w", u.Email, err)
	}
	return user, nil
}

func (s *IdentityStore) UserByID(ctx context.Context, id int64) (auth.User, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id)
	user, err := scanUser(row)
	if err != nil {
		return auth.User{}, fmt.Errorf("user %d: %w", id, err)
	}
	return user, nil
}

// UserByEmail matches case-insensitively. Addresses are stored lower-cased, so
// the lower() index carries the comparison and a mixed-case login still lands.
func (s *IdentityStore) UserByEmail(ctx context.Context, email string) (auth.User, error) {
	row := s.client.Pool.QueryRow(ctx,
		"SELECT "+userColumns+" FROM users WHERE lower(email) = $1", auth.NormalizeEmail(email))
	user, err := scanUser(row)
	if err != nil {
		return auth.User{}, fmt.Errorf("user %s: %w", email, err)
	}
	return user, nil
}

func (s *IdentityStore) ListUsers(ctx context.Context) ([]auth.User, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+userColumns+" FROM users ORDER BY email")
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]auth.User, 0, 8)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// UpdateUser applies a partial change. COALESCE lets one statement carry every
// optional field, so a role change does not also have to resend a display name.
func (s *IdentityStore) UpdateUser(ctx context.Context, id int64, p auth.UserPatch) (auth.User, error) {
	var role *string
	if p.Role != nil {
		r := string(*p.Role)
		role = &r
	}
	var scope *string
	if p.ScopeMode != nil {
		m := string(*p.ScopeMode)
		scope = &m
	}

	row := s.client.Pool.QueryRow(ctx, `
UPDATE users SET
	display_name = COALESCE($2, display_name),
	role         = COALESCE($3, role),
	is_active    = COALESCE($4, is_active),
	scope_mode   = COALESCE($5, scope_mode),
	updated_at   = now()
WHERE id = $1
RETURNING `+userColumns, id, p.DisplayName, role, p.IsActive, scope)

	user, err := scanUser(row)
	if err != nil {
		return auth.User{}, fmt.Errorf("update user %d: %w", id, err)
	}
	return user, nil
}

func (s *IdentityStore) DeleteUser(ctx context.Context, id int64) error {
	// Sessions cascade from the foreign key; audit rows do not, by design.
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete user %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	return nil
}

func (s *IdentityStore) SetPasswordHash(ctx context.Context, id int64, hash string) error {
	tag, err := s.client.Pool.Exec(ctx,
		"UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1", id, hash)
	if err != nil {
		return fmt.Errorf("set password for %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	return nil
}

// WhatsNewSeen reads the newest entry this account has seen; nil for an account
// that has never opened the console.
func (s *IdentityStore) WhatsNewSeen(ctx context.Context, id int64) (*int, error) {
	var seen *int
	err := s.client.Pool.QueryRow(ctx, "SELECT whats_new_seen FROM users WHERE id = $1", id).Scan(&seen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read what's new for %d: %w", id, err)
	}
	return seen, nil
}

// MarkWhatsNewSeen moves the mark forward and never back: a tab still running
// the previous release, or a rollback, must not hand somebody the same news
// again. GREATEST skips a NULL, so the first mark needs no case of its own.
func (s *IdentityStore) MarkWhatsNewSeen(ctx context.Context, id int64, seen int) error {
	tag, err := s.client.Pool.Exec(ctx,
		"UPDATE users SET whats_new_seen = GREATEST(whats_new_seen, $2) WHERE id = $1", id, seen)
	if err != nil {
		return fmt.Errorf("mark what's new for %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	return nil
}

func (s *IdentityStore) RecordLoginSuccess(ctx context.Context, id int64, at time.Time) error {
	_, err := s.client.Pool.Exec(ctx, `
UPDATE users SET last_login_at = $2, failed_login_count = 0, locked_until = NULL, updated_at = now()
WHERE id = $1`, id, at)
	if err != nil {
		return fmt.Errorf("record login for %d: %w", id, err)
	}
	return nil
}

// RecordLoginFailure counts the attempt and locks the account when it reaches
// the limit.
//
// The count and the comparison happen in one statement on purpose: two
// concurrent wrong guesses must not both read the old count and each write
// old+1, which is how a lockout of five becomes a lockout of nine.
//
// A lockout that has run out starts the count again. Kept, the count would
// still be at the limit and the first typo after the wait locked the account
// for another one.
func (s *IdentityStore) RecordLoginFailure(ctx context.Context, id int64, max int, lockout time.Duration, at time.Time) (bool, error) {
	var lockedUntil *time.Time
	err := s.client.Pool.QueryRow(ctx, `
UPDATE users SET
	failed_login_count = CASE WHEN locked_until <= $4 THEN 1 ELSE failed_login_count + 1 END,
	locked_until = CASE
		WHEN (CASE WHEN locked_until <= $4 THEN 1 ELSE failed_login_count + 1 END) >= $2 THEN $3::timestamptz
		WHEN locked_until <= $4 THEN NULL
		ELSE locked_until END,
	updated_at = now()
WHERE id = $1
RETURNING locked_until`, id, max, at.Add(lockout), at).Scan(&lockedUntil)
	if err != nil {
		return false, fmt.Errorf("record failed login for %d: %w", id, err)
	}
	return lockedUntil != nil && lockedUntil.After(at), nil
}

// --- sessions ----------------------------------------------------------------

func (s *IdentityStore) CreateSession(ctx context.Context, in auth.Session) (auth.Session, error) {
	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO sessions (user_id, token_hash, user_agent, ip, created_at, last_seen_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+sessionColumns,
		in.UserID, in.TokenHash, in.UserAgent, in.IP, in.CreatedAt, in.LastSeenAt, in.ExpiresAt)

	session, err := scanSession(row)
	if err != nil {
		return auth.Session{}, fmt.Errorf("create session: %w", err)
	}
	return session, nil
}

// SessionByTokenHash returns a live session and its user in one round trip.
//
// Expiry and revocation are enforced in SQL rather than remembered by a caller:
// a query that can return a dead session eventually will.
func (s *IdentityStore) SessionByTokenHash(ctx context.Context, hash string) (auth.Session, auth.User, error) {
	row := s.client.Pool.QueryRow(ctx, `
SELECT s.id, s.user_id, s.token_hash, s.user_agent, s.ip, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at,
       u.id, u.email, u.display_name, u.role, u.password_hash, u.scope_mode, u.is_active,
       u.failed_login_count, u.locked_until, u.last_login_at, u.created_at, u.updated_at, u.denied_sections
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()`, hash)

	var (
		s2 auth.Session
		u  auth.User
		rl string
		sm string
		ds []string
	)
	err := row.Scan(
		&s2.ID, &s2.UserID, &s2.TokenHash, &s2.UserAgent, &s2.IP,
		&s2.CreatedAt, &s2.LastSeenAt, &s2.ExpiresAt, &s2.RevokedAt,
		&u.ID, &u.Email, &u.DisplayName, &rl, &u.PasswordHash, &sm, &u.IsActive,
		&u.FailedLoginCount, &u.LockedUntil, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &ds)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.Session{}, auth.User{}, model.ErrNotFound
		}
		return auth.Session{}, auth.User{}, fmt.Errorf("look up session: %w", err)
	}

	u.Role = auth.Role(rl)
	u.ScopeMode = auth.ScopeMode(sm)
	u.DeniedSections = knownSections(ds)
	return s2, u, nil
}

func (s *IdentityStore) TouchSession(ctx context.Context, id int64, at time.Time) error {
	_, err := s.client.Pool.Exec(ctx, "UPDATE sessions SET last_seen_at = $2 WHERE id = $1", id, at)
	if err != nil {
		return fmt.Errorf("touch session %d: %w", id, err)
	}
	return nil
}

func (s *IdentityStore) RevokeSession(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx,
		"UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL", id)
	if err != nil {
		return fmt.Errorf("revoke session %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("session %d: %w", id, model.ErrNotFound)
	}
	return nil
}

// RevokeUserSessionsExcept ends every session but one. Passing zero as keep
// ends them all, which is what a password reset does.
func (s *IdentityStore) RevokeUserSessionsExcept(ctx context.Context, userID, keep int64) error {
	_, err := s.client.Pool.Exec(ctx,
		"UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND id <> $2 AND revoked_at IS NULL",
		userID, keep)
	if err != nil {
		return fmt.Errorf("revoke sessions of %d: %w", userID, err)
	}
	return nil
}

func (s *IdentityStore) ListSessions(ctx context.Context, userID int64) ([]auth.Session, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+sessionColumns+`
FROM sessions
WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()
ORDER BY last_seen_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list sessions of %d: %w", userID, err)
	}
	defer rows.Close()

	sessions := make([]auth.Session, 0, 4)
	for rows.Next() {
		s2, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		sessions = append(sessions, s2)
	}
	return sessions, rows.Err()
}

// DeleteExpiredSessions removes what can never resolve again. Revoked rows are
// kept for a grace period rather than deleted at once, so "signed out on
// another device" is still explicable a day later.
func (s *IdentityStore) DeleteExpiredSessions(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.client.Pool.Exec(ctx,
		"DELETE FROM sessions WHERE expires_at < $1 OR (revoked_at IS NOT NULL AND revoked_at < $1)", before)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}

// --- api keys ----------------------------------------------------------------

func (s *IdentityStore) CreateAPIKey(ctx context.Context, k auth.APIKey) (auth.APIKey, error) {
	var createdBy any
	if k.CreatedBy > 0 {
		createdBy = k.CreatedBy
	}

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO api_keys (name, key_hash, key_prefix, scopes, created_by, expires_at, service_name,
	quota_rps, quota_bytes_per_minute)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING `+apiKeyColumns,
		k.Name, k.KeyHash, k.KeyPrefix, auth.Strings(k.Scopes), createdBy, k.ExpiresAt, k.Service,
		k.QuotaRPS, k.QuotaBytesPerMinute)

	key, err := scanAPIKey(row)
	if err != nil {
		return auth.APIKey{}, fmt.Errorf("create api key %s: %w", k.Name, err)
	}
	return key, nil
}

// APIKeyByHash returns a live key and the user who created it.
//
// The join is LEFT: a key whose creator was deleted must still resolve, because
// revoking it is the operator's decision and not a side effect of staff
// turnover. The caller decides what role a creatorless key gets.
func (s *IdentityStore) APIKeyByHash(ctx context.Context, hash string) (auth.APIKey, auth.User, error) {
	row := s.client.Pool.QueryRow(ctx, `
SELECT k.id, k.name, k.key_hash, k.key_prefix, k.scopes, coalesce(k.created_by, 0),
       k.last_used_at, k.expires_at, k.revoked_at, k.created_at,
       k.quota_rps, k.quota_bytes_per_minute,
       coalesce(u.id, 0), coalesce(u.email, ''), coalesce(u.display_name, ''),
       coalesce(u.role, ''), coalesce(u.scope_mode, 'all'), coalesce(u.is_active, false),
       coalesce(u.denied_sections, '{}')
FROM api_keys k
LEFT JOIN users u ON u.id = k.created_by
WHERE k.key_hash = $1
  AND k.revoked_at IS NULL
  AND (k.expires_at IS NULL OR k.expires_at > now())`, hash)

	var (
		k      auth.APIKey
		u      auth.User
		scopes []string
		role   string
		scope  string
		denied []string
	)
	err := row.Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyPrefix, &scopes, &k.CreatedBy,
		&k.LastUsedAt, &k.ExpiresAt, &k.RevokedAt, &k.CreatedAt,
		&k.QuotaRPS, &k.QuotaBytesPerMinute,
		&u.ID, &u.Email, &u.DisplayName, &role, &scope, &u.IsActive, &denied)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.APIKey{}, auth.User{}, model.ErrNotFound
		}
		return auth.APIKey{}, auth.User{}, fmt.Errorf("look up api key: %w", err)
	}

	// A stored scope this build does not know is dropped rather than fatal: an
	// older key must not stop working because a scope was renamed.
	k.Scopes = parseKnownScopes(scopes)
	u.Role = auth.Role(role)
	u.ScopeMode = auth.ScopeMode(scope)
	u.DeniedSections = knownSections(denied)
	return k, u, nil
}

func (s *IdentityStore) ListAPIKeys(ctx context.Context) ([]auth.APIKey, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+apiKeyColumns+`
FROM api_keys WHERE revoked_at IS NULL ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()

	keys := make([]auth.APIKey, 0, 8)
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *IdentityStore) RevokeAPIKey(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx,
		"UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL", id)
	if err != nil {
		return fmt.Errorf("revoke api key %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("api key %d: %w", id, model.ErrNotFound)
	}
	return nil
}

func (s *IdentityStore) TouchAPIKey(ctx context.Context, id int64, at time.Time) error {
	_, err := s.client.Pool.Exec(ctx, "UPDATE api_keys SET last_used_at = $2 WHERE id = $1", id, at)
	if err != nil {
		return fmt.Errorf("touch api key %d: %w", id, err)
	}
	return nil
}

// --- teams and scope ---------------------------------------------------------

// ServicesForUser is the union of what this user's teams may see and the services
// filed under the applications granted to them directly. An application here is
// what model.ServiceRegistryEntry.AppName says: the operator's word, or else the
// service.namespace it reports.
//
// It returns an empty slice, not an error, for a user with neither: under
// scope_mode 'teams' that means they see nothing, which is a valid state and
// the caller's business to interpret.
func (s *IdentityStore) ServicesForUser(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT ts.service_name
FROM team_services ts
JOIN team_members tm ON tm.team_id = ts.team_id
WHERE tm.user_id = $1
UNION
SELECT r.service_name
FROM service_registry r
JOIN user_applications ua
  ON ua.application = COALESCE(NULLIF(r.application, ''), NULLIF(r.namespace, ''))
WHERE ua.user_id = $1 AND r.retired_at IS NULL
ORDER BY 1`, userID)
	if err != nil {
		return nil, fmt.Errorf("services for user %d: %w", userID, err)
	}
	defer rows.Close()

	services := make([]string, 0, 8)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan service scope: %w", err)
		}
		services = append(services, name)
	}
	return services, rows.Err()
}

// UserApplications is the applications granted to this user directly, sorted.
func (s *IdentityStore) UserApplications(ctx context.Context, id int64) ([]string, error) {
	rows, err := s.client.Pool.Query(ctx,
		"SELECT application FROM user_applications WHERE user_id = $1 ORDER BY application", id)
	if err != nil {
		return nil, fmt.Errorf("applications of user %d: %w", id, err)
	}
	defer rows.Close()

	apps := []string{}
	for rows.Next() {
		var app string
		if err := rows.Scan(&app); err != nil {
			return nil, fmt.Errorf("scan application grant: %w", err)
		}
		apps = append(apps, app)
	}
	return apps, rows.Err()
}

// SetUserAccess replaces the scope, the granted applications and the denied
// sections in one transaction.
func (s *IdentityStore) SetUserAccess(ctx context.Context, id int64, access auth.UserAccess) (auth.User, error) {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return auth.User{}, fmt.Errorf("begin access update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	denied := make([]string, 0, len(access.DeniedSections))
	for _, section := range access.DeniedSections {
		denied = append(denied, string(section))
	}
	user, err := scanUser(tx.QueryRow(ctx, `
UPDATE users SET scope_mode = $2, denied_sections = $3, updated_at = now()
WHERE id = $1
RETURNING `+userColumns, id, string(access.ScopeMode), denied))
	if err != nil {
		return auth.User{}, fmt.Errorf("update access of user %d: %w", id, err)
	}

	if _, err := tx.Exec(ctx, "DELETE FROM user_applications WHERE user_id = $1", id); err != nil {
		return auth.User{}, fmt.Errorf("clear applications of user %d: %w", id, err)
	}
	for _, app := range access.Applications {
		if _, err := tx.Exec(ctx, `
INSERT INTO user_applications (user_id, application) VALUES ($1, $2)
ON CONFLICT DO NOTHING`, id, app); err != nil {
			return auth.User{}, fmt.Errorf("grant %s to user %d: %w", app, id, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return auth.User{}, fmt.Errorf("commit access update: %w", err)
	}
	return user, nil
}

// UserPreferences reads what this person chose. An empty object is what every
// account starts with.
func (s *IdentityStore) UserPreferences(ctx context.Context, id int64) (auth.Preferences, error) {
	var raw []byte
	err := s.client.Pool.QueryRow(ctx, "SELECT preferences FROM users WHERE id = $1", id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Preferences{}, fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	if err != nil {
		return auth.Preferences{}, fmt.Errorf("read preferences of %d: %w", id, err)
	}
	var p auth.Preferences
	if err := json.Unmarshal(raw, &p); err != nil {
		return auth.Preferences{}, fmt.Errorf("decode preferences of %d: %w", id, err)
	}
	return p, nil
}

func (s *IdentityStore) SetUserPreferences(ctx context.Context, id int64, p auth.Preferences) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode preferences of %d: %w", id, err)
	}
	tag, err := s.client.Pool.Exec(ctx, "UPDATE users SET preferences = $2 WHERE id = $1", id, raw)
	if err != nil {
		return fmt.Errorf("set preferences of %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("user %d: %w", id, model.ErrNotFound)
	}
	return nil
}

// --- audit -------------------------------------------------------------------

func (s *IdentityStore) AppendAudit(ctx context.Context, e auth.AuditEntry) error {
	metadata := []byte("{}")
	if len(e.Metadata) > 0 {
		encoded, err := json.Marshal(e.Metadata)
		if err != nil {
			// Metadata is context, not evidence. A row with unencodable extras
			// is still worth more than no row.
			metadata = []byte("{}")
		} else {
			metadata = encoded
		}
	}

	var actorUser, actorKey any
	if e.ActorUserID > 0 {
		actorUser = e.ActorUserID
	}
	if e.ActorAPIKeyID > 0 {
		actorKey = e.ActorAPIKeyID
	}
	occurred := e.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}

	_, err := s.client.Pool.Exec(ctx, `
INSERT INTO audit_log (actor_user_id, actor_api_key_id, actor_label, action,
                       target_kind, target_id, status_code, ip, user_agent, metadata, occurred_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		actorUser, actorKey, e.ActorLabel, e.Action,
		e.TargetKind, e.TargetID, e.StatusCode, e.IP, e.UserAgent, metadata, occurred)
	if err != nil {
		return fmt.Errorf("append audit: %w", err)
	}
	return nil
}

func (s *IdentityStore) ListAudit(ctx context.Context, f auth.AuditFilter) ([]auth.AuditEntry, error) {
	b := &binder{}
	if f.ActorUserID > 0 {
		b.add("actor_user_id = ?", f.ActorUserID)
	}
	if !f.From.IsZero() {
		b.add("occurred_at >= ?", f.From)
	}
	if !f.To.IsZero() {
		b.add("occurred_at < ?", f.To)
	}
	if f.Action != "" {
		b.add("strpos(lower(action), lower(?)) > 0", f.Action)
	}
	if f.Failed {
		b.add("status_code >= ?", 400)
	}
	limit := f.Limit
	if limit <= 0 || limit > maxAuditLimit {
		limit = defaultAuditLimit
	}

	rows, err := s.client.Pool.Query(ctx, `
SELECT coalesce(actor_user_id, 0), coalesce(actor_api_key_id, 0), actor_label, action,
       target_kind, target_id, status_code, ip, user_agent, metadata, occurred_at
FROM audit_log`+b.where()+`
ORDER BY occurred_at DESC
LIMIT `+b.next(limit), b.args...)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	defer rows.Close()

	entries := make([]auth.AuditEntry, 0, 32)
	for rows.Next() {
		var (
			e   auth.AuditEntry
			raw []byte
		)
		if err := rows.Scan(&e.ActorUserID, &e.ActorAPIKeyID, &e.ActorLabel, &e.Action,
			&e.TargetKind, &e.TargetID, &e.StatusCode, &e.IP, &e.UserAgent, &raw, &e.OccurredAt); err != nil {
			return nil, fmt.Errorf("scan audit row: %w", err)
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &e.Metadata)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

const (
	defaultAuditLimit = 200
	maxAuditLimit     = 1000
)

// --- scanning ----------------------------------------------------------------

// scanner is what pgx.Row and pgx.Rows have in common, so one scan function
// serves both the single-row and the list query.
type scanner interface {
	Scan(dest ...any) error
}

func scanUser(row scanner) (auth.User, error) {
	var (
		u      auth.User
		role   string
		scope  string
		denied []string
	)
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &role, &u.PasswordHash, &scope, &u.IsActive,
		&u.FailedLoginCount, &u.LockedUntil, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &denied)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, model.ErrNotFound
		}
		return auth.User{}, err
	}
	u.Role = auth.Role(role)
	u.ScopeMode = auth.ScopeMode(scope)
	u.DeniedSections = knownSections(denied)
	return u, nil
}

// knownSections keeps every stored name, including one this build does not know:
// dropping it would open up a section somebody closed, on the strength of a
// rollback.
func knownSections(names []string) []auth.Section {
	if len(names) == 0 {
		return nil
	}
	sections := make([]auth.Section, 0, len(names))
	for _, name := range names {
		sections = append(sections, auth.Section(name))
	}
	return sections
}

func scanSession(row scanner) (auth.Session, error) {
	var s auth.Session
	err := row.Scan(&s.ID, &s.UserID, &s.TokenHash, &s.UserAgent, &s.IP,
		&s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &s.RevokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.Session{}, model.ErrNotFound
		}
		return auth.Session{}, err
	}
	return s, nil
}

func scanAPIKey(row scanner) (auth.APIKey, error) {
	var (
		k      auth.APIKey
		scopes []string
		owner  *int64
	)
	err := row.Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyPrefix, &scopes, &owner,
		&k.LastUsedAt, &k.ExpiresAt, &k.RevokedAt, &k.CreatedAt, &k.Service,
		&k.QuotaRPS, &k.QuotaBytesPerMinute)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.APIKey{}, model.ErrNotFound
		}
		return auth.APIKey{}, err
	}
	if owner != nil {
		k.CreatedBy = *owner
	}
	k.Scopes = parseKnownScopes(scopes)
	return k, nil
}

// parseKnownScopes drops a stored scope this build does not recognise.
//
// The alternative — failing the lookup — would take a working key offline
// because a newer version of SIRIUS once wrote a scope name into it.
func parseKnownScopes(raw []string) []auth.Scope {
	scopes := make([]auth.Scope, 0, len(raw))
	for _, s := range raw {
		if parsed, err := auth.ParseScopes([]string{s}); err == nil {
			scopes = append(scopes, parsed...)
		}
	}
	return scopes
}

// TOTPForUser reads an account's second factor.
func (s *IdentityStore) TOTPForUser(ctx context.Context, userID int64) (auth.TOTP, error) {
	t := auth.TOTP{UserID: userID}
	err := s.client.Pool.QueryRow(ctx, `
SELECT secret, enabled_at, recovery_hashes, last_step FROM user_totp WHERE user_id = $1`, userID).
		Scan(&t.Secret, &t.EnabledAt, &t.RecoveryHashes, &t.LastStep)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.TOTP{}, fmt.Errorf("totp for %d: %w", userID, model.ErrNotFound)
	}
	if err != nil {
		return auth.TOTP{}, fmt.Errorf("totp for %d: %w", userID, err)
	}
	if t.Secret, _, err = s.client.secrets.Open(totpPlace(userID), t.Secret); err != nil {
		return auth.TOTP{}, fmt.Errorf("totp for %d: %w", userID, err)
	}
	return t, nil
}

// SaveTOTP replaces an account's second factor whole.
func (s *IdentityStore) SaveTOTP(ctx context.Context, t auth.TOTP) error {
	hashes := t.RecoveryHashes
	if hashes == nil {
		hashes = []string{}
	}
	secret, err := s.client.secrets.Seal(totpPlace(t.UserID), t.Secret)
	if err != nil {
		return fmt.Errorf("seal totp for %d: %w", t.UserID, err)
	}
	_, err = s.client.Pool.Exec(ctx, `
INSERT INTO user_totp (user_id, secret, enabled_at, recovery_hashes, last_step, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (user_id) DO UPDATE SET secret = EXCLUDED.secret, enabled_at = EXCLUDED.enabled_at,
    recovery_hashes = EXCLUDED.recovery_hashes, last_step = EXCLUDED.last_step, updated_at = now()`,
		t.UserID, secret, t.EnabledAt, hashes, t.LastStep)
	if err != nil {
		return fmt.Errorf("save totp for %d: %w", t.UserID, err)
	}
	return nil
}

// SpendTOTP writes the record a used code leaves behind, provided nothing has
// used one since it was read. The comparison and the write are one statement,
// so of two sign-ins with the same code exactly one is told it was theirs.
func (s *IdentityStore) SpendTOTP(ctx context.Context, read, spent auth.TOTP) (bool, error) {
	before, after := read.RecoveryHashes, spent.RecoveryHashes
	if before == nil {
		before = []string{}
	}
	if after == nil {
		after = []string{}
	}
	tag, err := s.client.Pool.Exec(ctx, `
UPDATE user_totp SET recovery_hashes = $4, last_step = $5, updated_at = now()
WHERE user_id = $1 AND last_step = $2 AND recovery_hashes = $3`,
		read.UserID, read.LastStep, before, after, spent.LastStep)
	if err != nil {
		return false, fmt.Errorf("spend totp for %d: %w", read.UserID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteTOTP turns an account's second factor off; none is not an error.
func (s *IdentityStore) DeleteTOTP(ctx context.Context, userID int64) error {
	if _, err := s.client.Pool.Exec(ctx, `DELETE FROM user_totp WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("delete totp for %d: %w", userID, err)
	}
	return nil
}
