package api_test

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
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
	mu          sync.Mutex
	users       map[int64]auth.User
	sessions    map[int64]auth.Session
	keys        map[int64]auth.APIKey
	services    map[int64][]string
	audit       []auth.AuditEntry
	invitations map[int64]auth.Invitation
	totp        map[int64]auth.TOTP
	teams       map[int64]auth.Team
	nextID      int64

	applications map[int64][]string
	preferences  map[int64]auth.Preferences

	// lookupErr, when set, is what a session lookup fails with: the database
	// timing out underneath a perfectly good cookie.
	lookupErr error

	// whatsNewSeen holds an account's mark; no entry is the NULL of an account
	// that has never opened the console.
	whatsNewSeen map[int64]int
}

func newMemoryDirectory() *memoryDirectory {
	return &memoryDirectory{
		whatsNewSeen: map[int64]int{},

		users:       map[int64]auth.User{},
		sessions:    map[int64]auth.Session{},
		keys:        map[int64]auth.APIKey{},
		services:    map[int64][]string{},
		invitations: map[int64]auth.Invitation{},
		teams:       map[int64]auth.Team{},
		nextID:      1,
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

func (m *memoryDirectory) WhatsNewSeen(_ context.Context, id int64) (*int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if seen, ok := m.whatsNewSeen[id]; ok {
		return &seen, nil
	}
	return nil, nil
}

func (m *memoryDirectory) MarkWhatsNewSeen(_ context.Context, id int64, seen int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.whatsNewSeen[id]; !ok || seen > current {
		m.whatsNewSeen[id] = seen
	}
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
	if m.lookupErr != nil {
		return auth.Session{}, auth.User{}, m.lookupErr
	}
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

func (m *memoryDirectory) UserApplications(_ context.Context, id int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.applications[id]...), nil
}

func (m *memoryDirectory) SetUserAccess(_ context.Context, id int64, access auth.UserAccess) (auth.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return auth.User{}, model.ErrNotFound
	}
	u.ScopeMode = access.ScopeMode
	u.DeniedSections = access.DeniedSections
	m.users[id] = u
	if m.applications == nil {
		m.applications = map[int64][]string{}
	}
	m.applications[id] = access.Applications
	return u, nil
}

func (m *memoryDirectory) UserPreferences(_ context.Context, id int64) (auth.Preferences, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return auth.Preferences{}, model.ErrNotFound
	}
	return m.preferences[id], nil
}

func (m *memoryDirectory) SetUserPreferences(_ context.Context, id int64, p auth.Preferences) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.preferences == nil {
		m.preferences = map[int64]auth.Preferences{}
	}
	m.preferences[id] = p
	return nil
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
		if f.Action != "" && !strings.Contains(strings.ToLower(e.Action), strings.ToLower(f.Action)) {
			continue
		}
		if f.Failed && e.StatusCode < 400 {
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

// --- invitations and teams ---------------------------------------------------

func (m *memoryDirectory) CreateInvitation(_ context.Context, inv auth.Invitation) (auth.Invitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv.ID = m.id()
	m.invitations[inv.ID] = inv
	return inv, nil
}

func (m *memoryDirectory) InvitationByTokenHash(_ context.Context, hash string) (auth.Invitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inv := range m.invitations {
		if inv.TokenHash == hash {
			return inv, nil
		}
	}
	return auth.Invitation{}, model.ErrNotFound
}

func (m *memoryDirectory) ListInvitations(context.Context) ([]auth.Invitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]auth.Invitation, 0, len(m.invitations))
	for _, inv := range m.invitations {
		out = append(out, inv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memoryDirectory) DeleteInvitation(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.invitations[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.invitations, id)
	return nil
}

// AcceptInvitation mirrors the store's transaction: the "still open" check is
// part of the write, so two clicks on one link cannot both create an account.
func (m *memoryDirectory) AcceptInvitation(ctx context.Context, id int64, at time.Time, u auth.NewUser) (auth.User, error) {
	m.mu.Lock()
	inv, ok := m.invitations[id]
	if !ok || !inv.Usable(at) {
		m.mu.Unlock()
		return auth.User{}, auth.ErrInvitationInvalid
	}
	inv.AcceptedAt = &at
	m.invitations[id] = inv
	m.mu.Unlock()

	return m.CreateUser(ctx, u)
}

func (m *memoryDirectory) ListTeams(context.Context) ([]auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]auth.Team, 0, len(m.teams))
	for _, t := range m.teams {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memoryDirectory) TeamByID(_ context.Context, id int64) (auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[id]
	if !ok {
		return auth.Team{}, model.ErrNotFound
	}
	return t, nil
}

func (m *memoryDirectory) CreateTeam(_ context.Context, name, description string) (auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	slug := auth.Slugify(name)
	if slug == "" {
		return auth.Team{}, model.ErrInvalid
	}
	for _, t := range m.teams {
		if t.Slug == slug {
			return auth.Team{}, model.ErrConflict
		}
	}
	team := auth.Team{
		ID: m.id(), Name: name, Slug: slug, Description: description,
		CreatedAt: time.Now().UTC(),
		Members:   []auth.TeamMember{}, Services: []auth.ServiceRef{},
	}
	m.teams[team.ID] = team
	return team, nil
}

func (m *memoryDirectory) UpdateTeam(_ context.Context, id int64, p auth.TeamPatch) (auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[id]
	if !ok {
		return auth.Team{}, model.ErrNotFound
	}
	if p.Name != nil {
		t.Name = *p.Name
	}
	if p.Description != nil {
		t.Description = *p.Description
	}
	m.teams[id] = t
	return t, nil
}

func (m *memoryDirectory) DeleteTeam(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.teams[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.teams, id)
	return nil
}

func (m *memoryDirectory) SetTeamMembers(_ context.Context, id int64, userIDs []int64) (auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[id]
	if !ok {
		return auth.Team{}, model.ErrNotFound
	}
	t.Members = make([]auth.TeamMember, 0, len(userIDs))
	for _, userID := range userIDs {
		u, ok := m.users[userID]
		if !ok {
			continue
		}
		t.Members = append(t.Members, auth.TeamMember{
			UserID: u.ID, Email: u.Email, DisplayName: u.DisplayName, JoinedAt: time.Now().UTC(),
		})
		// The scope the API reads is the union of a user's teams, so the fake
		// keeps it in step the way the store's join does.
		m.services[userID] = servicesOf(t)
	}
	m.teams[id] = t
	return t, nil
}

func (m *memoryDirectory) SetTeamServices(_ context.Context, id int64, refs []auth.ServiceRef) (auth.Team, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[id]
	if !ok {
		return auth.Team{}, model.ErrNotFound
	}
	t.Services = make([]auth.ServiceRef, 0, len(refs))
	for _, ref := range refs {
		t.Services = append(t.Services, ref.Normalized())
	}
	m.teams[id] = t
	for _, member := range t.Members {
		m.services[member.UserID] = servicesOf(t)
	}
	return t, nil
}

func servicesOf(t auth.Team) []string {
	names := make([]string, 0, len(t.Services))
	for _, ref := range t.Services {
		names = append(names, ref.Name)
	}
	return names
}

func (m *memoryDirectory) TOTPForUser(_ context.Context, userID int64) (auth.TOTP, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.totp[userID]; ok {
		return t, nil
	}
	return auth.TOTP{}, model.ErrNotFound
}

func (m *memoryDirectory) SpendTOTP(_ context.Context, read, spent auth.TOTP) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.totp[read.UserID].LastStep != read.LastStep {
		return false, nil
	}
	m.totp[read.UserID] = spent
	return true, nil
}

func (m *memoryDirectory) SaveTOTP(_ context.Context, t auth.TOTP) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.totp == nil {
		m.totp = map[int64]auth.TOTP{}
	}
	m.totp[t.UserID] = t
	return nil
}

func (m *memoryDirectory) DeleteTOTP(_ context.Context, userID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.totp, userID)
	return nil
}
