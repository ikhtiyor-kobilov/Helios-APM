package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
)

// Teams and invitations: the two administration surfaces phase 10 declared
// tables for and left with no code behind them.

// teamRoutes and invitationRoutes are registered from adminRoutes, so they
// share its precondition — no directory, no endpoints, which is a 404 rather
// than a route that fails at the first click.
func (s *Server) teamRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/admin/teams", auth.PermTeamsRead, s.handleListTeams)
	s.route(mux, http.MethodPost, "/api/v1/admin/teams", auth.PermTeamsWrite, s.handleCreateTeam)
	s.route(mux, http.MethodPatch, "/api/v1/admin/teams/{id}", auth.PermTeamsWrite, s.handlePatchTeam)
	s.route(mux, http.MethodDelete, "/api/v1/admin/teams/{id}", auth.PermTeamsWrite, s.handleDeleteTeam)
	s.route(mux, http.MethodPut, "/api/v1/admin/teams/{id}/members", auth.PermTeamsWrite, s.handleSetTeamMembers)
	s.route(mux, http.MethodPut, "/api/v1/admin/teams/{id}/services", auth.PermTeamsWrite, s.handleSetTeamServices)
}

func (s *Server) invitationRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/admin/invitations", auth.PermUsersRead, s.handleListInvitations)
	s.route(mux, http.MethodPost, "/api/v1/admin/invitations", auth.PermUsersWrite, s.handleCreateInvitation)
	s.route(mux, http.MethodDelete, "/api/v1/admin/invitations/{id}", auth.PermUsersWrite, s.handleDeleteInvitation)

	// Public, and deliberately so: the invitee has no account yet, so demanding
	// a credential would be a loop with no exit. The token in the path is the
	// credential, and accepting spends it.
	s.route(mux, http.MethodGet, "/api/v1/invitations/{token}", "", s.handleShowInvitation)
	s.route(mux, http.MethodPost, "/api/v1/invitations/{token}/accept", "", s.handleAcceptInvitation)
}

// --- payloads ----------------------------------------------------------------

type createTeamRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type patchTeamRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type teamMembersRequest struct {
	UserIDs []int64 `json:"user_ids"`
}

type teamServicesRequest struct {
	Services []auth.ServiceRef `json:"services"`
}

type createInvitationRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
	// TTLHours overrides the default week. Zero means the default.
	TTLHours int `json:"ttl_hours"`
}

type acceptInvitationRequest struct {
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

// invitationResponse never carries the token digest, and there is no endpoint
// that returns the plaintext twice: the link is shown once, when it is created.
type invitationResponse struct {
	ID        int64     `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Status    string    `json:"status"`
	InvitedBy int64     `json:"invited_by,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) toInvitationResponse(inv auth.Invitation) invitationResponse {
	return invitationResponse{
		ID: inv.ID, Email: inv.Email, Role: string(inv.Role),
		Status: inv.Status(s.now()), InvitedBy: inv.InvitedBy,
		ExpiresAt: inv.ExpiresAt, CreatedAt: inv.CreatedAt,
	}
}

// --- teams -------------------------------------------------------------------

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) error {
	teams, err := s.directory.ListTeams(r.Context())
	if err != nil {
		return err
	}
	// Somebody scoped to their teams is shown their teams: the rest of the list
	// is the names of services they may not see, and who looks after them.
	if caller := principal(r); caller.AllowedServices() != nil {
		teams = slices.DeleteFunc(teams, func(team auth.Team) bool {
			return !slices.ContainsFunc(team.Members, func(m auth.TeamMember) bool { return m.UserID == caller.UserID })
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"teams": teams})
	return nil
}

const teamNameTaken = "a team with that name already exists"

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) error {
	var req createTeamRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.Name) == "" {
		return badRequest("a team needs a name")
	}

	team, err := s.directory.CreateTeam(r.Context(), strings.TrimSpace(req.Name), req.Description)
	if err != nil {
		return adminErrorNaming(err, teamNameTaken)
	}
	writeJSON(w, http.StatusCreated, team)
	return nil
}

func (s *Server) handlePatchTeam(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req patchTeamRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	team, err := s.directory.UpdateTeam(r.Context(), id, auth.TeamPatch{
		Name: req.Name, Description: req.Description,
	})
	if err != nil {
		return adminErrorNaming(err, teamNameTaken)
	}
	writeJSON(w, http.StatusOK, team)
	return nil
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.directory.DeleteTeam(r.Context(), id); err != nil {
		return adminError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleSetTeamMembers(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req teamMembersRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	team, err := s.directory.SetTeamMembers(r.Context(), id, req.UserIDs)
	if err != nil {
		return adminError(err)
	}
	writeJSON(w, http.StatusOK, team)
	return nil
}

func (s *Server) handleSetTeamServices(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req teamServicesRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	team, err := s.directory.SetTeamServices(r.Context(), id, req.Services)
	if err != nil {
		return adminError(err)
	}
	writeJSON(w, http.StatusOK, team)
	return nil
}

// --- invitations -------------------------------------------------------------

func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request) error {
	invitations, err := s.directory.ListInvitations(r.Context())
	if err != nil {
		return err
	}
	out := make([]invitationResponse, 0, len(invitations))
	for _, inv := range invitations {
		out = append(out, s.toInvitationResponse(inv))
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": out})
	return nil
}

func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) error {
	var req createInvitationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	role, err := auth.ParseRole(req.Role)
	if err != nil {
		return badRequest("role must be one of viewer, editor, admin, owner")
	}

	inv, token, err := s.auth.Invite(r.Context(), principal(r), req.Email, role,
		time.Duration(req.TTLHours)*time.Hour)
	if err != nil {
		return adminError(err)
	}

	// The token appears in exactly one response, like an API key's plaintext.
	// The path is relative because the console knows its own origin and this
	// process may be reached by several.
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation":           s.toInvitationResponse(inv),
		"link_shown_once":      "/invitations/" + token,
		"link_shown_once_note": "send this link to " + inv.Email + "; it is not recoverable afterwards",
	})
	return nil
}

func (s *Server) handleDeleteInvitation(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.directory.DeleteInvitation(r.Context(), id); err != nil {
		return adminError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleShowInvitation tells an anonymous visitor whether the link still works.
//
// It answers with the address and role only. Every failure is the same 404 for
// the same reason the accept endpoint has one error: an endpoint that
// distinguishes "expired" from "never existed" is an endpoint that confirms
// guesses.
func (s *Server) handleShowInvitation(w http.ResponseWriter, r *http.Request) error {
	inv, err := s.auth.PendingInvitation(r.Context(), r.PathValue("token"))
	if err != nil {
		return notFound("this invitation link is not valid; ask for a new one")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email":      inv.Email,
		"role":       string(inv.Role),
		"expires_at": inv.ExpiresAt,
	})
	return nil
}

func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) error {
	var req acceptInvitationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}

	user, err := s.auth.AcceptInvitation(r.Context(), r.PathValue("token"), req.DisplayName, req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			return badRequest("%s", err.Error())
		}
		return notFound("this invitation link is not valid; ask for a new one")
	}

	// Deliberately no session: the new account signs in through the login form
	// like every other, so there is one path that mints a session and one place
	// where a failed sign-in is counted.
	writeJSON(w, http.StatusCreated, map[string]any{
		"email": user.Email,
		"role":  string(user.Role),
		"note":  "the account is ready; sign in with the password you just chose",
	})
	return nil
}
