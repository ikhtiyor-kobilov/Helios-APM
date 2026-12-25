package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// Administration: users, keys, teams, invitations and the audit trail. Phase 10
// built the first two as the minimum needed to add a second person without a
// database client; phase 11 added the rest and the console screens over them.

// adminRoutes registers user, key and audit administration.
func (s *Server) adminRoutes(mux *http.ServeMux) {
	if s.auth == nil || s.directory == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/admin/users", auth.PermUsersRead, s.handleListUsers)
	s.route(mux, http.MethodPost, "/api/v1/admin/users", auth.PermUsersWrite, s.handleCreateUser)
	s.route(mux, http.MethodPatch, "/api/v1/admin/users/{id}", auth.PermUsersWrite, s.handlePatchUser)
	s.route(mux, http.MethodDelete, "/api/v1/admin/users/{id}", auth.PermUsersWrite, s.handleDeleteUser)

	s.route(mux, http.MethodGet, "/api/v1/admin/api-keys", auth.PermAPIKeysRead, s.handleListAPIKeys)
	s.route(mux, http.MethodPost, "/api/v1/admin/api-keys", auth.PermAPIKeysWrite, s.handleCreateAPIKey)
	s.route(mux, http.MethodDelete, "/api/v1/admin/api-keys/{id}", auth.PermAPIKeysWrite, s.handleRevokeAPIKey)

	s.route(mux, http.MethodGet, "/api/v1/admin/audit", auth.PermAuditRead, s.handleListAudit)

	s.teamRoutes(mux)
	s.invitationRoutes(mux)
	s.accessRoutes(mux)
}

// --- payloads ----------------------------------------------------------------

type userResponse struct {
	ID          int64      `json:"id"`
	Email       string     `json:"email"`
	DisplayName string     `json:"display_name"`
	Role        string     `json:"role"`
	ScopeMode   string     `json:"scope_mode"`
	IsActive    bool       `json:"is_active"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	LockedUntil *time.Time `json:"locked_until,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	// DeniedSections is here so the list of people can say who is narrowed.
	DeniedSections []auth.Section `json:"denied_sections"`
}

func toUserResponse(u auth.User) userResponse {
	denied := u.DeniedSections
	if denied == nil {
		denied = []auth.Section{}
	}
	return userResponse{
		DeniedSections: denied,
		ID:             u.ID, Email: u.Email, DisplayName: u.DisplayName,
		Role: string(u.Role), ScopeMode: string(u.ScopeMode), IsActive: u.IsActive,
		LastLoginAt: u.LastLoginAt, LockedUntil: u.LockedUntil, CreatedAt: u.CreatedAt,
	}
}

type createUserRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Password    string `json:"password"`
}

type patchUserRequest struct {
	DisplayName *string `json:"display_name"`
	Role        *string `json:"role"`
	IsActive    *bool   `json:"is_active"`
	ScopeMode   *string `json:"scope_mode"`
	Password    *string `json:"password"`
}

// apiKeyResponse never carries the secret. The plaintext exists in exactly one
// response, the one that created it.
type apiKeyResponse struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	Service    string     `json:"service,omitempty"`
	CreatedBy  int64      `json:"created_by"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	// The per-key ingest limits, zero meaning unlimited. Always sent, never
	// omitted: "no quota" is a fact about a key worth showing, and an absent
	// field would read as "this build does not have quotas".
	QuotaRPS            int   `json:"quota_rps"`
	QuotaBytesPerMinute int64 `json:"quota_bytes_per_minute"`
}

func toAPIKeyResponse(k auth.APIKey) apiKeyResponse {
	return apiKeyResponse{
		ID: k.ID, Name: k.Name, Prefix: k.KeyPrefix, Scopes: auth.Strings(k.Scopes),
		Service:   k.Service,
		CreatedBy: k.CreatedBy, LastUsedAt: k.LastUsedAt, ExpiresAt: k.ExpiresAt, CreatedAt: k.CreatedAt,
		QuotaRPS: k.QuotaRPS, QuotaBytesPerMinute: k.QuotaBytesPerMinute,
	}
}

type createAPIKeyRequest struct {
	Name      string     `json:"name"`
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at"`
	// Service is set by quick setup, so the key can be found again on a second
	// visit rather than reissued.
	Service string `json:"service"`
	// The ingest limits for this key. Both optional and both zero by default:
	// a quota nobody chose is a quota nobody can explain at three in the
	// morning.
	QuotaRPS            int   `json:"quota_rps"`
	QuotaBytesPerMinute int64 `json:"quota_bytes_per_minute"`
}

// --- users -------------------------------------------------------------------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) error {
	users, err := s.directory.ListUsers(r.Context())
	if err != nil {
		return err
	}
	out := make([]userResponse, 0, len(users))
	for _, u := range users {
		out = append(out, toUserResponse(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
	return nil
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) error {
	var req createUserRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	role, err := auth.ParseRole(req.Role)
	if err != nil {
		return badRequest("role must be one of viewer, editor, admin, owner")
	}

	user, err := s.auth.CreateUser(r.Context(), principal(r), req.Email, req.DisplayName, role, req.Password)
	if err != nil {
		return adminError(err)
	}
	writeJSON(w, http.StatusCreated, toUserResponse(user))
	return nil
}

func (s *Server) handlePatchUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req patchUserRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	actor := principal(r)
	target, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	// Editing somebody senior to you is how an admin promotes themselves by
	// proxy, so rank is checked against the target as it stands.
	if !actor.Role.AtLeast(target.Role) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "this account outranks yours"}
	}

	patch := auth.UserPatch{DisplayName: req.DisplayName, IsActive: req.IsActive}
	if req.Role != nil {
		role, err := auth.ParseRole(*req.Role)
		if err != nil {
			return badRequest("role must be one of viewer, editor, admin, owner")
		}
		if !actor.Role.AtLeast(role) {
			return &httpError{status: http.StatusForbidden, code: codeForbidden,
				message: "granting " + *req.Role + " needs at least that role"}
		}
		// Locking yourself out of your own instance is a mistake, not a
		// permission. Recovering from it needs a database client.
		if target.ID == actor.UserID && role != target.Role {
			return badRequest("you cannot change your own role; ask another admin")
		}
		patch.Role = &role
	}
	if req.IsActive != nil && !*req.IsActive && target.ID == actor.UserID {
		return badRequest("you cannot deactivate your own account")
	}
	if req.ScopeMode != nil {
		mode := auth.ScopeMode(*req.ScopeMode)
		if mode != auth.ScopeModeAll && mode != auth.ScopeModeTeams {
			return badRequest("scope_mode must be all or teams")
		}
		patch.ScopeMode = &mode
	}

	updated, err := s.directory.UpdateUser(r.Context(), id, patch)
	if err != nil {
		return adminError(err)
	}

	if req.Password != nil {
		if err := s.auth.SetUserPassword(r.Context(), actor, target, *req.Password); err != nil {
			return adminError(err)
		}
	}
	// Deactivating an account must end its live sessions, or it stays usable
	// until they expire on their own.
	if req.IsActive != nil && !*req.IsActive {
		if err := s.directory.RevokeUserSessionsExcept(r.Context(), id, 0); err != nil {
			s.logger.Warn("could not revoke sessions of a deactivated account", "user", id, "error", err)
		}
	}

	writeJSON(w, http.StatusOK, toUserResponse(updated))
	return nil
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	actor := principal(r)
	if id == actor.UserID {
		return badRequest("you cannot delete your own account")
	}

	target, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	if !actor.Role.AtLeast(target.Role) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "this account outranks yours"}
	}
	if err := s.directory.DeleteUser(r.Context(), id); err != nil {
		return adminError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- api keys ----------------------------------------------------------------

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) error {
	keys, err := s.directory.ListAPIKeys(r.Context())
	if err != nil {
		return err
	}
	out := make([]apiKeyResponse, 0, len(keys))
	for _, k := range keys {
		out = append(out, toAPIKeyResponse(k))
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_keys": out})
	return nil
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) error {
	var req createAPIKeyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	scopes, err := auth.ParseScopes(req.Scopes)
	if err != nil {
		return badRequest("%s", err.Error())
	}

	if req.QuotaRPS < 0 || req.QuotaBytesPerMinute < 0 {
		return badRequest("a quota is 0 (unlimited) or a positive number")
	}

	key, plain, err := s.auth.IssueAPIKey(r.Context(), principal(r), auth.NewAPIKeyRequest{
		Name: req.Name, Scopes: scopes, ExpiresAt: req.ExpiresAt, Service: req.Service,
		QuotaRPS: req.QuotaRPS, QuotaBytesPerMinute: req.QuotaBytesPerMinute,
	})
	if err != nil {
		return adminError(err)
	}

	// The one response that carries the secret. It is not recoverable
	// afterwards, and the field name says so.
	writeJSON(w, http.StatusCreated, map[string]any{
		"api_key":             toAPIKeyResponse(key),
		"key_shown_once":      plain,
		"key_shown_once_note": "this is the only time the key is shown; store it now",
	})
	return nil
}

func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.directory.RevokeAPIKey(r.Context(), id); err != nil {
		return adminError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- audit -------------------------------------------------------------------

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) error {
	f := auth.AuditFilter{Limit: 200}
	q := r.URL.Query()

	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			return badRequest("limit must be a positive number")
		}
		f.Limit = limit
	}
	if raw := q.Get("actor"); raw != "" {
		actor, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return badRequest("actor must be a user id")
		}
		f.ActorUserID = actor
	}
	if raw := q.Get("from"); raw != "" {
		from, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return badRequest("from must be an RFC 3339 timestamp")
		}
		f.From = from
	}
	if raw := q.Get("action"); raw != "" {
		if len(raw) > 128 {
			return badRequest("action is too long")
		}
		f.Action = raw
	}
	if raw := q.Get("failed"); raw != "" {
		failed, err := strconv.ParseBool(raw)
		if err != nil {
			return badRequest("failed must be true or false")
		}
		f.Failed = failed
	}
	if raw := q.Get("to"); raw != "" {
		to, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return badRequest("to must be an RFC 3339 timestamp")
		}
		f.To = to
	}

	entries, err := s.directory.ListAudit(r.Context(), f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
	return nil
}

// --- helpers -----------------------------------------------------------------

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("%s must be a positive number", name)
	}
	return id, nil
}

// adminError maps the errors these handlers share onto statuses. It is one
// function so a new endpoint cannot answer 500 to a refusal the others answer
// 403 to.
func adminError(err error) error {
	return adminErrorNaming(err, "an account with that email already exists")
}

// adminErrorNaming is adminError for a record that is not an account: what
// already exists has to be said, and only the handler knows.
func adminErrorNaming(err error, conflict string) error {
	switch {
	case errors.Is(err, auth.ErrForbidden):
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: err.Error()}
	case errors.Is(err, auth.ErrWeakPassword):
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict",
			message: conflict}
	case errors.Is(err, model.ErrInvalid):
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such record")
	default:
		return err
	}
}
