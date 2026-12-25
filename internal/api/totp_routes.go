package api

import (
	"errors"
	"net/http"

	"github.com/sirius-io/sirius/internal/auth"
)

// Two-step sign-in, for the signed-in person's own account. See auth/totp.go.

type totpCodeRequest struct {
	Code string `json:"code"`
}

type totpDisableRequest struct {
	Password string `json:"password"`
}

// totpPrincipal is the person whose second factor this is: a key signs in
// with nothing to add a step to.
func totpPrincipal(r *http.Request) (*auth.Principal, error) {
	p := principal(r)
	if p.Kind != auth.KindUser || p.UserID == 0 {
		return nil, &httpError{status: http.StatusForbidden, code: codeForbidden,
			message: "only a signed-in person has two-step sign-in"}
	}
	return p, nil
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) error {
	p, err := totpPrincipal(r)
	if err != nil {
		return err
	}
	status, err := s.auth.TOTPStatus(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, status)
	return nil
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) error {
	p, err := totpPrincipal(r)
	if err != nil {
		return err
	}
	secret, uri, err := s.auth.BeginTOTP(r.Context(), p.UserID, p.Email)
	if errors.Is(err, auth.ErrTOTPAlreadyOn) {
		return conflict("two-step sign-in is already on; turn it off first")
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": uri})
	return nil
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) error {
	p, err := totpPrincipal(r)
	if err != nil {
		return err
	}
	var req totpCodeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	codes, err := s.auth.EnableTOTP(r.Context(), p.UserID, req.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidSecondFactor):
		return badRequest("that code does not match; check the phone's clock and type the newest one")
	case errors.Is(err, auth.ErrTOTPNotPending):
		return badRequest("start the setup first")
	case errors.Is(err, auth.ErrTOTPAlreadyOn):
		return conflict("two-step sign-in is already on")
	case err != nil:
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
	return nil
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) error {
	p, err := totpPrincipal(r)
	if err != nil {
		return err
	}
	var req totpDisableRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := s.auth.DisableTOTP(r.Context(), p.UserID, req.Password); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			return badRequest("the password is wrong")
		}
		if errors.Is(err, auth.ErrAccountLocked) {
			return accountLocked()
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleResetUserTOTP is an administrator turning somebody's second factor
// off after they lost the phone and the recovery codes. Same rank rule as
// signing them out: nobody resets an account above their own.
func (s *Server) handleResetUserTOTP(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	actor := principal(r)
	if id == actor.UserID {
		return badRequest("to turn off your own two-step sign-in, use your account page")
	}
	target, err := s.directory.UserByID(r.Context(), id)
	if err != nil {
		return adminError(err)
	}
	if !actor.Role.AtLeast(target.Role) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: "this account outranks yours"}
	}
	if err := s.directory.DeleteTOTP(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
