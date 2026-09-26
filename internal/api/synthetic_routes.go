package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/synthetic"
)

// Synthetics is the control-plane half of synthetic checks. Optional: without
// it the routes are not registered.
type Synthetics interface {
	Checks(ctx context.Context) ([]synthetic.Check, error)
	Check(ctx context.Context, id int64) (synthetic.Check, error)
	CreateCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error)
	UpdateCheck(ctx context.Context, c synthetic.Check) (synthetic.Check, error)
	DeleteCheck(ctx context.Context, id int64) error
}

// SyntheticRunner runs one check now, for the "run now" button.
type SyntheticRunner interface {
	RunOne(ctx context.Context, c synthetic.Check) synthetic.Result
}

// Reading the list is reading telemetry. Writing one is an instance setting:
// a check makes this server send requests to an address somebody typed, which
// is the kind of power that belongs to whoever administers the instance.
func (s *Server) syntheticRoutes(mux *http.ServeMux) {
	if s.synthetics == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/synthetics", auth.PermTelemetryRead, s.handleSynthetics)
	s.route(mux, http.MethodPost, "/api/v1/synthetics", auth.PermSettingsWrite, s.handleCreateSynthetic)
	s.route(mux, http.MethodPut, "/api/v1/synthetics/{id}", auth.PermSettingsWrite, s.handleUpdateSynthetic)
	s.route(mux, http.MethodDelete, "/api/v1/synthetics/{id}", auth.PermSettingsWrite, s.handleDeleteSynthetic)
	if s.syntheticRunner != nil {
		s.route(mux, http.MethodPost, "/api/v1/synthetics/{id}/run", auth.PermSettingsWrite, s.handleRunSynthetic)
	}
}

func (s *Server) handleSynthetics(w http.ResponseWriter, r *http.Request) error {
	checks, err := s.synthetics.Checks(r.Context())
	if err != nil {
		return err
	}
	// A scoped caller sees the checks filed under services it may see; a
	// check is a source of spans like any other.
	visible := checks[:0]
	for _, c := range checks {
		if requireServiceInScope(r, c.Service) == nil {
			visible = append(visible, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": visible})
	return nil
}

func (s *Server) handleCreateSynthetic(w http.ResponseWriter, r *http.Request) error {
	var req synthetic.Check
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	saved, err := s.synthetics.CreateCheck(r.Context(), req)
	if err != nil {
		return syntheticError(err)
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) handleUpdateSynthetic(w http.ResponseWriter, r *http.Request) error {
	id, err := syntheticID(r)
	if err != nil {
		return err
	}
	var req synthetic.Check
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	req.ID = id
	saved, err := s.synthetics.UpdateCheck(r.Context(), req)
	if err != nil {
		return syntheticError(err)
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) handleDeleteSynthetic(w http.ResponseWriter, r *http.Request) error {
	id, err := syntheticID(r)
	if err != nil {
		return err
	}
	if err := s.synthetics.DeleteCheck(r.Context(), id); err != nil {
		return syntheticError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleRunSynthetic runs a check once, now, and answers with the result. The
// run is written like a scheduled one, so it is on the charts too.
func (s *Server) handleRunSynthetic(w http.ResponseWriter, r *http.Request) error {
	id, err := syntheticID(r)
	if err != nil {
		return err
	}
	check, err := s.synthetics.Check(r.Context(), id)
	if err != nil {
		return syntheticError(err)
	}
	writeJSON(w, http.StatusOK, s.syntheticRunner.RunOne(r.Context(), check))
	return nil
}

func syntheticID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("the check id must be a positive integer")
	}
	return id, nil
}

func syntheticError(err error) error {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return badRequest("%s", err.Error())
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such synthetic check")
	case errors.Is(err, model.ErrConflict):
		return &httpError{status: http.StatusConflict, code: "conflict", message: "a check with that name already exists"}
	}
	return err
}
