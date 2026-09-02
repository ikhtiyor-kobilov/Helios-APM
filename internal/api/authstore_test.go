package api_test

import (
	"context"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// stubAnalyzer answers every RCA request, so a scope test can assert that a
// request was refused before it reached one rather than because none existed.
type stubAnalyzer struct{}

func (stubAnalyzer) Analyze(_ context.Context, req model.RCARequest) (model.RCAResult, error) {
	return model.RCAResult{Symptom: req.Symptom}, nil
}

// memoryDirectory is an in-memory auth.Directory. The identity middleware is
// HTTP logic and is exercised without a database, the way the handler tests are
// exercised without ClickHouse.
type memoryDirectory struct {
	mu       sync.Mutex
	users    map[int64]auth.User
	sessions map[int64]auth.Session
	keys     map[int64]auth.APIKey
	services map[int64][]string
	audit    []auth.AuditEntry
	nextID   int64
}

func newMemoryDirectory() *memoryDirectory {
	return &memoryDirectory{
		users:    map[int64]auth.User{},
		sessions: map[int64]auth.Session{},
		keys:     map[int64]auth.APIKey{},
		services: map[int64][]string{},
		nextID:   1,
	}
}

func (m *memoryDirectory) id() int64 { id := m.nextID; m.nextID++; return id }

func (m *memoryDirectory) CountUsers(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users), nil
}

func (m *memoryDirectory) CreateUser(_ context.Context, u auth.NewUser) (auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.users {
		if existing.Email == u.Email {
			return auth.User{}, model.ErrConflict
		}
	}
	user := auth.User{
		ID: m.id(), Email: u.Email, DisplayName: u.DisplayName, Role: u.Role,
		PasswordHash: u.PasswordHash, ScopeMode: auth.ScopeModeAll, IsActive: true,
		CreatedAt: time.Now().UTC(),
	}
	m.users[user.ID] = user
	return user, nil
}

func (m *memoryDirectory) UserByID(_ context.Context, id int64) (auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return auth.User{}, model.ErrNotFound
	}
	return u, nil
}

func (m *memoryDirectory) UserByEmail(_ context.Context, email string) (auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if u.Email == auth.NormalizeEmail(email) {
			return u, nil
		}
	}
	return auth.User{}, model.ErrNotFound
}

func (m *memoryDirectory) ListUsers(context.Context) ([]auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	users := make([]auth.User, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, u)
	}
	return users, nil
}

func (m *memoryDirectory) UpdateUser(_ context.Context, id int64, p auth.UserPatch) (auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return auth.User{}, model.ErrNotFound
	}
	if p.DisplayName != nil {
		u.DisplayName = *p.DisplayName
	}
	if p.Role != nil {
		u.Role = *p.Role
	}
	if p.IsActive != nil {
		u.IsActive = *p.IsActive
	}
	if p.ScopeMode != nil {
		u.ScopeMode = *p.ScopeMode
	}
	m.users[id] = u
	return u, nil
}

func (m *memoryDirectory) DeleteUser(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.users, id)
	for sid, s := range m.sessions {
		if s.UserID == id {
			delete(m.sessions, sid)
		}
	}
	return nil
}

func (m *memoryDirectory) SetPasswordHash(_ context.Context, id int64, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return model.ErrNotFound
	}
	u.PasswordHash = hash
	m.users[id] = u
	return nil
}

func (m *memoryDirectory) RecordLoginSuccess(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[id]
	u.FailedLoginCount, u.LockedUntil, u.LastLoginAt = 0, nil, &at
	m.users[id] = u
	return nil
}

func (m *memoryDirectory) RecordLoginFailure(_ context.Context, id int64, max int, lockout time.Duration, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[id]
	u.FailedLoginCount++
	if u.FailedLoginCount >= max {
		until := at.Add(lockout)
		u.LockedUntil = &until
	}
	m.users[id] = u
	return u.LockedUntil != nil, nil
}

func (m *memoryDirectory) CreateSession(_ context.Context, s auth.Session) (auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = m.id()
	m.sessions[s.ID] = s
	return s, nil
}

func (m *memoryDirectory) SessionByTokenHash(_ context.Context, hash string) (auth.Session, auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.TokenHash == hash && s.RevokedAt == nil && time.Now().UTC().Before(s.ExpiresAt) {
			return s, m.users[s.UserID], nil
		}
	}
	return auth.Session{}, auth.User{}, model.ErrNotFound
}

func (m *memoryDirectory) TouchSession(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.LastSeenAt = at
	m.sessions[id] = s
	return nil
}

func (m *memoryDirectory) RevokeSession(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return model.ErrNotFound
	}
	now := time.Now().UTC()
	s.RevokedAt = &now
	m.sessions[id] = s
	return nil
}

func (m *memoryDirectory) RevokeUserSessionsExcept(_ context.Context, userID, keep int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for id, s := range m.sessions {
		if s.UserID == userID && id != keep {
			s.RevokedAt = &now
			m.sessions[id] = s
		}
	}
	return nil
}

func (m *memoryDirectory) ListSessions(_ context.Context, userID int64) ([]auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]auth.Session, 0, 2)
	for _, s := range m.sessions {
		if s.UserID == userID && s.RevokedAt == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memoryDirectory) DeleteExpiredSessions(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, s := range m.sessions {
		if s.ExpiresAt.Before(before) {
			delete(m.sessions, id)
			n++
		}
	}
	return n, nil
}

func (m *memoryDirectory) CreateAPIKey(_ context.Context, k auth.APIKey) (auth.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k.ID = m.id()
	m.keys[k.ID] = k
	return k, nil
}

func (m *memoryDirectory) APIKeyByHash(_ context.Context, hash string) (auth.APIKey, auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.keys {
		if k.KeyHash == hash && k.RevokedAt == nil {
			return k, m.users[k.CreatedBy], nil
		}
	}
	return auth.APIKey{}, auth.User{}, model.ErrNotFound
}

func (m *memoryDirectory) ListAPIKeys(context.Context) ([]auth.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]auth.APIKey, 0, len(m.keys))
	for _, k := range m.keys {
		if k.RevokedAt == nil {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (m *memoryDirectory) RevokeAPIKey(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok {
		return model.ErrNotFound
	}
	now := time.Now().UTC()
	k.RevokedAt = &now
	m.keys[id] = k
	return nil
}

func (m *memoryDirectory) TouchAPIKey(context.Context, int64, time.Time) error { return nil }

func (m *memoryDirectory) ServicesForUser(_ context.Context, userID int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.services[userID]; ok {
		return s, nil
	}
	return []string{}, nil
}

func (m *memoryDirectory) AppendAudit(_ context.Context, e auth.AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = append(m.audit, e)
	return nil
}

func (m *memoryDirectory) ListAudit(_ context.Context, f auth.AuditFilter) ([]auth.AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]auth.AuditEntry, 0, len(m.audit))
	for _, e := range m.audit {
		if f.ActorUserID > 0 && e.ActorUserID != f.ActorUserID {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// auditEntries returns a copy, so an assertion never races the buffered writer.
func (m *memoryDirectory) auditEntries() []auth.AuditEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]auth.AuditEntry(nil), m.audit...)
}
