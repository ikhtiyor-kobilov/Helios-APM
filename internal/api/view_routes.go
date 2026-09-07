package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/storage/postgres"
)

// Saved views.
//
// A view is a filter set the person at the screen keeps retyping, so the
// permission is the one every reader already has: nothing here exposes
// telemetry, and a view carrying a service filter reveals nothing the caller's
// scope does not already allow — the page it opens is scoped as it always was.
//
// Every handler is scoped to the caller's own user id, taken from the session
// and never from the request. A saved view is private, and the only way to
// keep that true is for the owner never to be an input.

// Views is the persistence the saved-view endpoints need.
type Views interface {
	ListViews(ctx context.Context, userID int64, route string) ([]model.SavedView, error)
	SaveView(ctx context.Context, view model.SavedView) (model.SavedView, error)
	DeleteView(ctx context.Context, userID, id int64) error
}

func (s *Server) viewRoutes(mux *http.ServeMux) {
	if s.views == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/views", auth.PermTelemetryRead, s.handleViews)
	s.route(mux, http.MethodPost, "/api/v1/views", auth.PermTelemetryRead, s.handleSaveView)
	s.route(mux, http.MethodDelete, "/api/v1/views/{id}", auth.PermTelemetryRead, s.handleDeleteView)
}

func (s *Server) handleViews(w http.ResponseWriter, r *http.Request) error {
	userID := principal(r).UserID
	if userID <= 0 {
		return viewsNeedAPerson()
	}
	views, err := s.views.ListViews(r.Context(), userID, r.URL.Query().Get("route"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"views": views})
	return nil
}

func (s *Server) handleSaveView(w http.ResponseWriter, r *http.Request) error {
	userID := principal(r).UserID
	if userID <= 0 {
		return viewsNeedAPerson()
	}
	var view model.SavedView
	if err := decodeJSON(w, r, &view); err != nil {
		return err
	}
	// The owner is the session's, never the body's.
	view.UserID = userID

	saved, err := s.views.SaveView(r.Context(), view)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleDeleteView(w http.ResponseWriter, r *http.Request) error {
	userID := principal(r).UserID
	if userID <= 0 {
		return viewsNeedAPerson()
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return badRequest("view id must be a positive integer")
	}
	if err := s.views.DeleteView(r.Context(), userID, id); err != nil {
		if errors.Is(err, postgres.ErrViewNotFound) {
			// Somebody else's view answers the same way a missing one does: a
			// 403 here would confirm the id exists.
			return notFound("no saved view with id %d", id)
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// viewsNeedAPerson is the answer for an API key. A saved view belongs to a
// human at a screen; a machine principal has no screen and no views, and
// saying so is clearer than an empty list it can never add to.
func viewsNeedAPerson() error {
	return badRequest("saved views belong to a user; this is an API key")
}
