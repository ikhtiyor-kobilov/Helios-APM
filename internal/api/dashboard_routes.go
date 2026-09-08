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

// Dashboards.
//
// The permission is telemetry:read, like saved views, and for the same reason:
// a dashboard exposes no telemetry of its own. Its panels open the endpoints
// that already exist, each of which applies the caller's scope, so a dashboard
// naming a service the caller may not see renders an empty panel rather than a
// leak. Making this its own permission would mean an operator could be denied
// the list while still being able to open every query on it.
//
// The owner comes from the session on every path, never from the body or the
// query string. Reading is wider than writing — a team member may open a
// dashboard shared with their team — and that asymmetry lives in the store,
// where the predicate is, rather than being re-derived here.

// Dashboards is the persistence the dashboard endpoints need.
type Dashboards interface {
	ListDashboards(ctx context.Context, userID int64) ([]model.Dashboard, error)
	Dashboard(ctx context.Context, userID, id int64) (model.Dashboard, error)
	CreateDashboard(ctx context.Context, dashboard model.Dashboard) (model.Dashboard, error)
	UpdateDashboard(ctx context.Context, userID, id int64, patch model.DashboardPatch) (model.Dashboard, error)
	DeleteDashboard(ctx context.Context, userID, id int64) error
}

func (s *Server) dashboardRoutes(mux *http.ServeMux) {
	if s.dashboards == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/dashboards", auth.PermTelemetryRead, s.handleListDashboards)
	s.route(mux, http.MethodPost, "/api/v1/dashboards", auth.PermTelemetryRead, s.handleCreateDashboard)
	// A sibling of /dashboards rather than a child: the method fallbacks
	// register each path once without a method, and a literal under
	// /dashboards/{id} would be a pattern the router cannot order.
	s.route(mux, http.MethodGet, "/api/v1/panel-sources", auth.PermTelemetryRead, s.handlePanelSources)
	s.route(mux, http.MethodGet, "/api/v1/dashboards/{id}", auth.PermTelemetryRead, s.handleGetDashboard)
	s.route(mux, http.MethodPatch, "/api/v1/dashboards/{id}", auth.PermTelemetryRead, s.handleUpdateDashboard)
	s.route(mux, http.MethodDelete, "/api/v1/dashboards/{id}", auth.PermTelemetryRead, s.handleDeleteDashboard)
}

func (s *Server) handleListDashboards(w http.ResponseWriter, r *http.Request) error {
	userID, err := dashboardOwner(r)
	if err != nil {
		return err
	}
	dashboards, err := s.dashboards.ListDashboards(r.Context(), userID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboards": dashboards})
	return nil
}

// handlePanelSources publishes the closed set of panel sources: which
// parameters each takes and which charts it can be drawn as. The console builds
// its panel form from this rather than from its own copy, so the two cannot
// disagree about what a valid panel is.
func (s *Server) handlePanelSources(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{"sources": model.PanelSourceCatalogue()})
	return nil
}

func (s *Server) handleGetDashboard(w http.ResponseWriter, r *http.Request) error {
	userID, err := dashboardOwner(r)
	if err != nil {
		return err
	}
	id, err := dashboardID(r)
	if err != nil {
		return err
	}
	dashboard, err := s.dashboards.Dashboard(r.Context(), userID, id)
	if err != nil {
		return dashboardError(err, id)
	}
	writeJSON(w, http.StatusOK, dashboard)
	return nil
}

func (s *Server) handleCreateDashboard(w http.ResponseWriter, r *http.Request) error {
	userID, err := dashboardOwner(r)
	if err != nil {
		return err
	}
	var dashboard model.Dashboard
	if err := decodeJSON(w, r, &dashboard); err != nil {
		return err
	}
	// The owner is the session's, never the body's.
	dashboard.UserID = userID

	created, err := s.dashboards.CreateDashboard(r.Context(), dashboard)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) handleUpdateDashboard(w http.ResponseWriter, r *http.Request) error {
	userID, err := dashboardOwner(r)
	if err != nil {
		return err
	}
	id, err := dashboardID(r)
	if err != nil {
		return err
	}
	var patch model.DashboardPatch
	if err := decodeJSON(w, r, &patch); err != nil {
		return err
	}

	updated, err := s.dashboards.UpdateDashboard(r.Context(), userID, id, patch)
	if errors.Is(err, model.ErrInvalid) {
		return badRequest("%s", err.Error())
	}
	if err != nil {
		return dashboardError(err, id)
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) handleDeleteDashboard(w http.ResponseWriter, r *http.Request) error {
	userID, err := dashboardOwner(r)
	if err != nil {
		return err
	}
	id, err := dashboardID(r)
	if err != nil {
		return err
	}
	if err := s.dashboards.DeleteDashboard(r.Context(), userID, id); err != nil {
		return dashboardError(err, id)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// dashboardOwner is the caller's user id, and the refusal an API key gets.
// A dashboard belongs to a human at a screen; a machine principal has no
// screen, and saying so is clearer than an empty list it can never add to.
func dashboardOwner(r *http.Request) (int64, error) {
	caller := principal(r)
	// The kind is checked, not only the id: a key's principal carries the id
	// of the person who minted it, so an id test alone would quietly file a
	// collector's dashboards under their account.
	if caller.Kind != auth.KindUser || caller.UserID <= 0 {
		return 0, badRequest("dashboards belong to a user; this is an API key")
	}
	return caller.UserID, nil
}

func dashboardID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("dashboard id must be a positive integer")
	}
	return id, nil
}

// dashboardError maps the store's one expected failure. Somebody else's
// dashboard answers exactly as a missing one does: a 403 would confirm the id.
func dashboardError(err error, id int64) error {
	if errors.Is(err, postgres.ErrDashboardNotFound) {
		return notFound("no dashboard with id %d", id)
	}
	return err
}
