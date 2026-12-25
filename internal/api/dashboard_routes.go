package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// Dashboards people build from their own choice of charts.
//
// Any signed-in person may build one: what a dashboard holds is a list of
// charts, and every chart is read through the endpoints that already decide
// what that person may see, so a dashboard grants nothing. A shared one is
// read by everybody and changed by its owner; an administrator may also
// delete one, so a dashboard left behind by somebody who left is not stuck.

// Dashboards is the persistence the dashboard endpoints need.
type Dashboards interface {
	Dashboards(ctx context.Context, viewerID int64) ([]model.Dashboard, error)
	Dashboard(ctx context.Context, id int64) (model.Dashboard, error)
	CreateDashboard(ctx context.Context, d model.Dashboard) (model.Dashboard, error)
	UpdateDashboard(ctx context.Context, d model.Dashboard) (model.Dashboard, error)
	DeleteDashboard(ctx context.Context, id int64) error
}

// maxDashboardBody bounds a dashboard: two dozen panels of short strings.
const maxDashboardBody = 64 << 10

func (s *Server) dashboardRoutes(mux *http.ServeMux) {
	if s.dashboards == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/dashboards", permAny, s.handleDashboards)
	s.route(mux, http.MethodPost, "/api/v1/dashboards", permAny, s.handleCreateDashboard)
	s.route(mux, http.MethodGet, "/api/v1/dashboards/{id}", permAny, s.handleDashboard)
	s.route(mux, http.MethodPut, "/api/v1/dashboards/{id}", permAny, s.handleUpdateDashboard)
	s.route(mux, http.MethodDelete, "/api/v1/dashboards/{id}", permAny, s.handleDeleteDashboard)
}

// dashboardPrincipal is a person: a dashboard has an owner, and an API key
// is nobody's.
func dashboardPrincipal(r *http.Request) (*auth.Principal, error) {
	p := principal(r)
	if p.Kind != auth.KindUser || p.UserID == 0 {
		return nil, &httpError{status: http.StatusForbidden, code: codeForbidden, message: "only a signed-in person has dashboards"}
	}
	return p, nil
}

func (s *Server) handleDashboards(w http.ResponseWriter, r *http.Request) error {
	p, err := dashboardPrincipal(r)
	if err != nil {
		return err
	}
	list, err := s.dashboards.Dashboards(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	for i := range list {
		list[i] = visibleDashboard(list[i], p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboards": list})
	return nil
}

// visibleDashboard is a shared dashboard without the panels of services this
// person may not see: the chart would be empty, but the service, the metric and
// the title are names they were never given. The panel goes whole, because one
// with its service blanked means every service. The owner keeps their own, or
// their next save would delete what they could not see.
func visibleDashboard(d model.Dashboard, p *auth.Principal) model.Dashboard {
	allowed := p.AllowedServices()
	if allowed == nil || d.OwnerID == p.UserID {
		return d
	}
	panels := make([]model.DashboardPanel, 0, len(d.Panels))
	for _, panel := range d.Panels {
		if panel.Service == "" || slices.Contains(allowed, panel.Service) {
			panels = append(panels, panel)
		}
	}
	d.Panels = panels
	return d
}

// readable is a dashboard this person may open. Somebody else's private one
// is answered as not found: saying it exists is saying something about it.
func (s *Server) readable(r *http.Request) (model.Dashboard, *auth.Principal, error) {
	p, err := dashboardPrincipal(r)
	if err != nil {
		return model.Dashboard{}, nil, err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return model.Dashboard{}, nil, err
	}
	d, err := s.dashboards.Dashboard(r.Context(), id)
	if err != nil {
		return model.Dashboard{}, nil, dashboardError(nil, err)
	}
	if d.OwnerID != p.UserID && !d.Shared {
		return model.Dashboard{}, nil, dashboardError(model.ErrNotFound, nil)
	}
	return d, p, nil
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) error {
	d, p, err := s.readable(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, visibleDashboard(d, p))
	return nil
}

func (s *Server) handleCreateDashboard(w http.ResponseWriter, r *http.Request) error {
	p, err := dashboardPrincipal(r)
	if err != nil {
		return err
	}
	var d model.Dashboard
	if err := decodeJSONUpTo(w, r, &d, maxDashboardBody); err != nil {
		return err
	}
	d.Normalize()
	if err := d.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	// The owner is the session's, never the body's.
	d.OwnerID = p.UserID
	saved, err := s.dashboards.CreateDashboard(r.Context(), d)
	if err != nil {
		return dashboardError(nil, err)
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleUpdateDashboard(w http.ResponseWriter, r *http.Request) error {
	current, p, err := s.readable(r)
	if err != nil {
		return err
	}
	if current.OwnerID != p.UserID {
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: "only its owner changes a dashboard; copy it to make your own"}
	}
	var d model.Dashboard
	if err := decodeJSONUpTo(w, r, &d, maxDashboardBody); err != nil {
		return err
	}
	d.Normalize()
	if err := d.Validate(); err != nil {
		return badRequest("%s", err.Error())
	}
	d.ID, d.OwnerID = current.ID, current.OwnerID
	saved, err := s.dashboards.UpdateDashboard(r.Context(), d)
	if err != nil {
		return dashboardError(nil, err)
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) handleDeleteDashboard(w http.ResponseWriter, r *http.Request) error {
	current, p, err := s.readable(r)
	if err != nil {
		return err
	}
	if current.OwnerID != p.UserID && !p.Role.AtLeast(auth.RoleAdmin) {
		return &httpError{status: http.StatusForbidden, code: codeForbidden, message: "only its owner or an administrator deletes a dashboard"}
	}
	if err := s.dashboards.DeleteDashboard(r.Context(), current.ID); err != nil {
		return dashboardError(nil, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// dashboardError turns a store error into an answer; `as` overrides it.
func dashboardError(as, err error) error {
	if as == nil {
		as = err
	}
	switch {
	case errors.Is(as, model.ErrNotFound):
		return &httpError{status: http.StatusNotFound, code: codeNotFound, message: "no such dashboard"}
	case errors.Is(as, model.ErrInvalid):
		return badRequest("%s", as.Error())
	}
	return as
}
