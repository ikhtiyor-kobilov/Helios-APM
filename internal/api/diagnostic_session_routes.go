package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Diagnostic sessions: every trace of one transaction, for a while.
//
// A session belongs to the service whose transaction it keeps, so a scoped
// caller sees and starts sessions only for their services. Starting one is
// services:write rather than telemetry:read: it overrides the sampler's
// budget, which is a decision about the pipeline's capacity, not a read.
// The collector's sampler applies them (sampler.SetDiagnosticSessions); with
// sampling off every trace is kept already, and the list says so, so nobody
// starts a session and waits for a difference that cannot come.

// DiagnosticSessions is the persistence the session endpoints need.
type DiagnosticSessions interface {
	DiagnosticSessions(ctx context.Context, since time.Time) ([]model.DiagnosticSession, error)
	StartDiagnosticSession(ctx context.Context, session model.DiagnosticSession) (model.DiagnosticSession, error)
	StopDiagnosticSession(ctx context.Context, id int64) error
}

// recentSessions is how far back the list reaches: what ran today.
const recentSessions = 24 * time.Hour

func (s *Server) diagnosticSessionRoutes(mux *http.ServeMux) {
	if s.diagnosticSessions == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/diagnostic-sessions", auth.PermServicesRead, s.handleDiagnosticSessions)
	s.route(mux, http.MethodPost, "/api/v1/diagnostic-sessions", auth.PermServicesWrite, s.handleStartDiagnosticSession)
	s.route(mux, http.MethodDelete, "/api/v1/diagnostic-sessions/{id}", auth.PermServicesWrite, s.handleStopDiagnosticSession)
}

func (s *Server) visibleSessions(r *http.Request) ([]model.DiagnosticSession, error) {
	sessions, err := s.diagnosticSessions.DiagnosticSessions(r.Context(), time.Now().Add(-recentSessions))
	if err != nil {
		return nil, err
	}
	allowed := principal(r).AllowedServices()
	if allowed == nil {
		return sessions, nil
	}
	return slices.DeleteFunc(sessions, func(session model.DiagnosticSession) bool {
		return !slices.Contains(allowed, session.Service)
	}), nil
}

func (s *Server) handleDiagnosticSessions(w http.ResponseWriter, r *http.Request) error {
	sessions, err := s.visibleSessions(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions, "sampling": s.samplingEnabled})
	return nil
}

func (s *Server) handleStartDiagnosticSession(w http.ResponseWriter, r *http.Request) error {
	var session model.DiagnosticSession
	if err := decodeJSON(w, r, &session); err != nil {
		return err
	}
	session.Normalize()
	// The window is the server's: a body cannot backdate a session or start
	// one that never ends.
	session.ID, session.StartsAt, session.EndsAt = 0, time.Time{}, time.Time{}
	if err := session.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	if err := requireServiceInScope(r, session.Service); err != nil {
		return err
	}
	session.CreatedBy = nil
	if id := principal(r).UserID; id > 0 {
		session.CreatedBy = &id
	}
	saved, err := s.diagnosticSessions.StartDiagnosticSession(r.Context(), session)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleStopDiagnosticSession(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("session id must be a positive integer")
	}
	sessions, err := s.visibleSessions(r)
	if err != nil {
		return err
	}
	// A session the caller may not see answers the way a missing one does.
	if !slices.ContainsFunc(sessions, func(session model.DiagnosticSession) bool { return session.ID == id }) {
		return notFound("no running diagnostic session with id %d", id)
	}
	if err := s.diagnosticSessions.StopDiagnosticSession(r.Context(), id); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return notFound("no running diagnostic session with id %d", id)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
