package api

import (
	"context"
	"net/http"
	"time"

	"github.com/helios-io/helios/internal/auth"
)

// The instance's security posture for the admin home page: who could change
// who gets in yet signs in with one password, and how many sign-ins are
// still valid though nobody has used them for a week. API keys are not here:
// the page already holds the key list and judges it (keyHealth.ts).

// idleSession is how long a valid session may go unused before it is counted
// as one somebody forgot: a laptop left signed in, a script's login.
const idleSession = 7 * 24 * time.Hour

type securityUser struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type securityResponse struct {
	Without2FA []securityUser `json:"without_2fa"`
	Sessions   struct {
		Active int `json:"active"`
		Idle   int `json:"idle"`
	} `json:"sessions"`
}

func (s *Server) handleAdminSecurity(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	users, err := s.directory.ListUsers(ctx)
	if err != nil {
		return err
	}
	out := securityResponse{Without2FA: []securityUser{}}
	idleBefore := s.now().Add(-idleSession)
	// shortcut: two reads per active account; fine for the tens of accounts an
	// instance has, move to one aggregate query if that reaches thousands.
	for _, user := range users {
		if !user.IsActive {
			continue
		}
		if user.Role.AtLeast(auth.RoleAdmin) {
			status, err := s.auth.TOTPStatus(ctx, user.ID)
			if err != nil {
				return err
			}
			if !status.Enabled {
				out.Without2FA = append(out.Without2FA, securityUser{ID: user.ID, Email: user.Email, Role: string(user.Role)})
			}
		}
		active, idle, err := s.liveSessions(ctx, user.ID, idleBefore)
		if err != nil {
			return err
		}
		out.Sessions.Active += len(active)
		out.Sessions.Idle += len(idle)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// handleSignOutIdle ends every session unused for idleSession, on every
// account. The caller's own is kept whatever its age: signing yourself out
// from the button you just pressed is not what anyone meant.
func (s *Server) handleSignOutIdle(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	users, err := s.directory.ListUsers(ctx)
	if err != nil {
		return err
	}
	var own int64
	if token, _ := auth.TokenFromRequest(r); token != "" {
		if session, _, err := s.directory.SessionByTokenHash(ctx, auth.HashToken(token)); err == nil {
			own = session.ID
		}
	}
	idleBefore := s.now().Add(-idleSession)
	ended := 0
	for _, user := range users {
		_, idle, err := s.liveSessions(ctx, user.ID, idleBefore)
		if err != nil {
			return err
		}
		for _, session := range idle {
			if session.ID == own {
				continue
			}
			if err := s.directory.RevokeSession(ctx, session.ID); err != nil {
				return err
			}
			ended++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"signed_out": ended})
	return nil
}

// liveSessions is an account's sessions that still sign somebody in, and
// those of them nobody has used since idleBefore.
func (s *Server) liveSessions(ctx context.Context, userID int64, idleBefore time.Time) (active, idle []auth.Session, err error) {
	sessions, err := s.directory.ListSessions(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	for _, session := range sessions {
		if session.RevokedAt != nil || (!session.ExpiresAt.IsZero() && !session.ExpiresAt.After(now)) {
			continue
		}
		active = append(active, session)
		if session.LastSeenAt.Before(idleBefore) {
			idle = append(idle, session)
		}
	}
	return active, idle, nil
}
