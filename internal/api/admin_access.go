package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// Who sees what. A role says what somebody may do; on top of it, one account can
// be narrowed to some applications and shown only some sections. Each of these only
// takes away, and an administrator or an owner is never narrowed: a person who
// cannot see a service cannot debug it.

// maxAccessBody bounds an access form: it carries one name per application.
const maxAccessBody = 64 << 10

func (s *Server) accessRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/admin/access-model", auth.PermUsersRead, s.handleAccessModel)
	s.route(mux, http.MethodGet, "/api/v1/admin/users/{id}/access", auth.PermUsersRead, s.handleGetUserAccess)
	s.route(mux, http.MethodPut, "/api/v1/admin/users/{id}/access", auth.PermUsersWrite, s.handlePutUserAccess)
	s.route(mux, http.MethodPost, "/api/v1/admin/users/{id}/sign-out", auth.PermUsersWrite, s.handleSignOutUser)
	s.route(mux, http.MethodDelete, "/api/v1/admin/users/{id}/totp", auth.PermUsersWrite, s.handleResetUserTOTP)
	s.route(mux, http.MethodGet, "/api/v1/admin/security", auth.PermUsersRead, s.handleAdminSecurity)
	s.route(mux, http.MethodPost, "/api/v1/admin/security/sign-out-idle", auth.PermUsersWrite, s.handleSignOutIdle)

	s.route(mux, http.MethodGet, "/api/v1/auth/preferences", permAny, s.handleGetPreferences)
	s.route(mux, http.MethodPut, "/api/v1/auth/preferences", permAny, s.handlePutPreferences)
}

type roleResponse struct {
	Role        auth.Role         `json:"role"`
	Permissions []auth.Permission `json:"permissions"`
}

// handleAccessModel is what the access screens are drawn from, so the console keeps
// no copy of the matrix: a second copy of a rule is a copy that drifts.
func (s *Server) handleAccessModel(w http.ResponseWriter, r *http.Request) error {
	roles := make([]roleResponse, 0, len(auth.AllRoles()))
	for _, role := range auth.AllRoles() {
		roles = append(roles, roleResponse{Role: role, Permissions: role.Permissions()})
	}
	applications, err := s.applicationNames(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roles":        roles,
		"permissions":  auth.AllPermissions(),
		"sections":     auth.AllSections(),
		"applications": applications,
	})
	return nil
}

// applicationNames is every application the registry files a service under.
func (s *Server) applicationNames(r *http.Request) ([]string, error) {
	names := []string{}
	if s.registry == nil {
		return names, nil
	}
	entries, err := s.registry.Registry(r.Context(), "")
	if err != nil {
		return nil, err
	}
	apps, _ := model.BuildApplications(entries, nil, nil)
	for _, app := range apps {
		names = append(names, app.Name)
	}
	slices.Sort(names)
	return names, nil
}

type userAccessResponse struct {
	User           userResponse   `json:"user"`
	ScopeMode      string         `json:"scope_mode"`
	Applications   []string       `json:"applications"`
	DeniedSections []auth.Section `json:"denied_sections"`
	Teams          []string       `json:"teams"`
	// Exempt is an administrator or an owner, who is never narrowed whatever is
	// stored for them.
	Exempt bool `json:"exempt"`
	// VisibleServices is what the stored grant comes to today, and null for an
	// account that sees everything.
	VisibleServices []string `json:"visible_services"`
	// Permissions is what the role holds.
	Permissions []auth.Permission `json:"permissions"`
	Sessions    int               `json:"sessions"`
}

func (s *Server) userAccess(r *http.Request, user auth.User) (userAccessResponse, error) {
	ctx := r.Context()
	apps, err := s.directory.UserApplications(ctx, user.ID)
	if err != nil {
		return userAccessResponse{}, err
	}
	teams, err := s.directory.ListTeams(ctx)
	if err != nil {
		return userAccessResponse{}, err
	}
	sessions, err := s.directory.ListSessions(ctx, user.ID)
	if err != nil {
		return userAccessResponse{}, err
	}

	teamNames := []string{}
	for _, team := range teams {
		for _, member := range team.Members {
			if member.UserID == user.ID {
				teamNames = append(teamNames, team.Name)
				break
			}
		}
	}
	denied := user.DeniedSections
	if denied == nil {
		denied = []auth.Section{}
	}
	out := userAccessResponse{
		User: toUserResponse(user), ScopeMode: string(user.ScopeMode),
		Applications: apps, DeniedSections: denied, Teams: teamNames,
		Exempt:      user.Role.AtLeast(auth.RoleAdmin),
		Permissions: user.Role.Permissions(),
		Sessions:    len(sessions),
	}
	if !out.Exempt && user.ScopeMode == auth.ScopeModeTeams {
		visible, err := s.directory.ServicesForUser(ctx, user.ID)
		if err != nil {
			return userAccessResponse{}, err
		}
		if visible == nil {
			visible = []string{}
		}
		out.VisibleServices = visible
	}
	return out, nil
}

func (s *Server) handleGetUserAccess(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	user, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	out, err := s.userAccess(r, user)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

type userAccessRequest struct {
	ScopeMode      string   `json:"scope_mode"`
	Applications   []string `json:"applications"`
	DeniedSections []string `json:"denied_sections"`
}

// parseAccess turns an access form into what is stored, refusing what is not a
// choice anybody could have meant.
func parseAccess(req userAccessRequest) (auth.UserAccess, error) {
	mode := auth.ScopeMode(req.ScopeMode)
	if mode != auth.ScopeModeAll && mode != auth.ScopeModeTeams {
		return auth.UserAccess{}, badRequest("scope_mode must be all or teams")
	}
	denied, err := auth.ParseSections(req.DeniedSections)
	if err != nil {
		return auth.UserAccess{}, badRequest("%s", err.Error())
	}
	apps := make([]string, 0, len(req.Applications))
	for _, app := range req.Applications {
		app = strings.TrimSpace(app)
		if err := model.ValidateApplicationName(app); err != nil || app == "" {
			return auth.UserAccess{}, badRequest("%q is not an application name", app)
		}
		if !slices.Contains(apps, app) {
			apps = append(apps, app)
		}
	}
	return auth.UserAccess{ScopeMode: mode, Applications: apps, DeniedSections: denied}, nil
}

func (s *Server) handlePutUserAccess(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req userAccessRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAccessBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return badRequest("the request body is not the JSON this endpoint expects: %s", err.Error())
	}
	access, err := parseAccess(req)
	if err != nil {
		return err
	}

	target, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	if !principal(r).Role.AtLeast(target.Role) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: "this account outranks yours"}
	}

	updated, err := s.directory.SetUserAccess(r.Context(), id, access)
	if err != nil {
		return adminError(err)
	}
	out, err := s.userAccess(r, updated)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// handleSignOutUser ends every session an account has, for a lost laptop or a
// grant that has to end now rather than at the next sign-in.
func (s *Server) handleSignOutUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	actor := principal(r)
	if id == actor.UserID {
		return badRequest("to end your own sessions, use your account page")
	}
	target, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	if !actor.Role.AtLeast(target.Role) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: "this account outranks yours"}
	}
	if err := s.directory.RevokeUserSessionsExcept(r.Context(), id, 0); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// preferencesPrincipal is the person preferences belong to: a key has no console
// to arrange, and neither has the anonymous principal of an instance running
// without authentication.
func preferencesPrincipal(r *http.Request) (*auth.Principal, error) {
	p := principal(r)
	if p.Kind != auth.KindUser || p.UserID == 0 {
		return nil, &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "only a signed-in person has preferences"}
	}
	return p, nil
}

func (s *Server) handleGetPreferences(w http.ResponseWriter, r *http.Request) error {
	p, err := preferencesPrincipal(r)
	if err != nil {
		return err
	}
	prefs, err := s.directory.UserPreferences(r.Context(), p.UserID)
	if err != nil {
		return adminError(err)
	}
	writeJSON(w, http.StatusOK, prefs)
	return nil
}

func (s *Server) handlePutPreferences(w http.ResponseWriter, r *http.Request) error {
	p, err := preferencesPrincipal(r)
	if err != nil {
		return err
	}
	var prefs auth.Preferences
	// A full watchlist and thirty saved searches are well past a login's 4 KiB.
	if err := decodeJSONUpTo(w, r, &prefs, maxAccessBody); err != nil {
		return err
	}
	if err := prefs.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	if err := s.directory.SetUserPreferences(r.Context(), p.UserID, prefs); err != nil {
		return adminError(err)
	}
	writeJSON(w, http.StatusOK, prefs)
	return nil
}
