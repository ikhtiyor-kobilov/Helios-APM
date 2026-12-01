package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/rum"
)

// RUMApps is the store behind the real-user-monitoring app endpoints.
type RUMApps interface {
	RUMApps(ctx context.Context) ([]rum.App, error)
	RUMApp(ctx context.Context, id int64) (rum.App, error)
	ConsoleRUMApp(ctx context.Context) (rum.App, error)
	CreateRUMApp(ctx context.Context, a rum.App) (rum.App, error)
	UpdateRUMApp(ctx context.Context, a rum.App) (rum.App, error)
	RotateRUMKey(ctx context.Context, id int64, key string) (rum.App, error)
	DeleteRUMApp(ctx context.Context, id int64) error
}

// Reading the apps needs only telemetry:read: a public key is printed in every
// page its app serves, so showing it to a viewer gives away nothing, and the
// Experience pages need the list. Changing them is an operator's job.
func (s *Server) rumAppRoutes(mux *http.ServeMux) {
	if s.rumApps == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/rum/apps", auth.PermTelemetryRead, s.handleRUMApps)
	s.route(mux, http.MethodPost, "/api/v1/rum/apps", auth.PermSettingsWrite, s.handleCreateRUMApp)
	s.route(mux, http.MethodGet, "/api/v1/rum/apps/{id}", auth.PermTelemetryRead, s.handleRUMApp)
	s.route(mux, http.MethodPatch, "/api/v1/rum/apps/{id}", auth.PermSettingsWrite, s.handleUpdateRUMApp)
	s.route(mux, http.MethodDelete, "/api/v1/rum/apps/{id}", auth.PermSettingsWrite, s.handleDeleteRUMApp)
	s.route(mux, http.MethodPost, "/api/v1/rum/apps/{id}/rotate-key", auth.PermSettingsWrite, s.handleRotateRUMKey)
	s.route(mux, http.MethodGet, "/api/v1/rum/console", auth.PermTelemetryRead, s.handleConsoleRUM)
}

func (s *Server) handleRUMApps(w http.ResponseWriter, r *http.Request) error {
	apps, err := s.rumApps.RUMApps(r.Context())
	if err != nil {
		return err
	}
	// An app is named like the service it reports for, so a caller scoped to
	// some services sees only their apps, as on every other read.
	visible := make([]rum.App, 0, len(apps))
	for _, app := range apps {
		if requireServiceInScope(r, app.Name) == nil {
			visible = append(visible, app)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": visible})
	return nil
}

func (s *Server) handleRUMApp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	app, err := s.rumApps.RUMApp(r.Context(), id)
	if err == nil && requireServiceInScope(r, app.Name) != nil {
		// Out of scope answers as missing: saying it is there but not yours
		// says it is there.
		err = model.ErrNotFound
	}
	if err != nil {
		return rumAppError(err)
	}
	writeJSON(w, http.StatusOK, app)
	return nil
}

// rumAppInput is what a person sends. The key, the id and the creation stamp
// are the server's to set.
type rumAppInput struct {
	Name           string       `json:"name"`
	Platform       rum.Platform `json:"platform"`
	AllowedOrigins []string     `json:"allowed_origins"`
	SampleRate     float64      `json:"sample_rate"`
	Enabled        *bool        `json:"enabled"`
	Console        bool         `json:"console"`
}

func (s *Server) handleCreateRUMApp(w http.ResponseWriter, r *http.Request) error {
	var in rumAppInput
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	app := rum.App{
		Name: in.Name, Platform: in.Platform, AllowedOrigins: in.AllowedOrigins,
		SampleRate: in.SampleRate, Enabled: in.Enabled == nil || *in.Enabled, Console: in.Console,
		CreatedBy: principal(r).Label(),
	}
	if err := app.Normalize(); err != nil {
		return badRequest("%s", err.Error())
	}
	key, err := rum.NewKey()
	if err != nil {
		return err
	}
	app.PublicKey = key
	created, err := s.rumApps.CreateRUMApp(r.Context(), app)
	if err != nil {
		return rumAppError(err)
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// rumAppPatch changes what may change after creation. A field left out keeps
// its value.
type rumAppPatch struct {
	AllowedOrigins *[]string `json:"allowed_origins"`
	SampleRate     *float64  `json:"sample_rate"`
	Enabled        *bool     `json:"enabled"`
	Console        *bool     `json:"console"`
}

func (s *Server) handleUpdateRUMApp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var patch rumAppPatch
	if err := decodeJSON(w, r, &patch); err != nil {
		return err
	}
	app, err := s.rumApps.RUMApp(r.Context(), id)
	if err != nil {
		return rumAppError(err)
	}
	if patch.AllowedOrigins != nil {
		app.AllowedOrigins = *patch.AllowedOrigins
	}
	if patch.SampleRate != nil {
		if *patch.SampleRate == 0 {
			return badRequest("sample_rate must be greater than 0 and at most 1")
		}
		app.SampleRate = *patch.SampleRate
	}
	if patch.Enabled != nil {
		app.Enabled = *patch.Enabled
	}
	if patch.Console != nil {
		app.Console = *patch.Console
	}
	if err := app.Normalize(); err != nil {
		return badRequest("%s", err.Error())
	}
	updated, err := s.rumApps.UpdateRUMApp(r.Context(), app)
	if err != nil {
		return rumAppError(err)
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) handleDeleteRUMApp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.rumApps.DeleteRUMApp(r.Context(), id); err != nil {
		return rumAppError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleRotateRUMKey(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	key, err := rum.NewKey()
	if err != nil {
		return err
	}
	app, err := s.rumApps.RotateRUMKey(r.Context(), id, key)
	if err != nil {
		return rumAppError(err)
	}
	writeJSON(w, http.StatusOK, app)
	return nil
}

// consoleRUM is what the console needs to report its own use: enough to start
// the agent, and nothing an operator would not print in a page anyway.
type consoleRUM struct {
	Enabled    bool    `json:"enabled"`
	App        string  `json:"app,omitempty"`
	Key        string  `json:"key,omitempty"`
	SampleRate float64 `json:"sample_rate,omitempty"`
}

func (s *Server) handleConsoleRUM(w http.ResponseWriter, r *http.Request) error {
	app, err := s.rumApps.ConsoleRUMApp(r.Context())
	if errors.Is(err, model.ErrNotFound) || (err == nil && !app.Enabled) {
		writeJSON(w, http.StatusOK, consoleRUM{})
		return nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, consoleRUM{Enabled: true, App: app.Name, Key: app.PublicKey, SampleRate: app.SampleRate})
	return nil
}

func rumAppError(err error) error {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return notFound("no such RUM app")
	case errors.Is(err, model.ErrConflict):
		return conflict("a RUM app with that name already exists")
	default:
		return err
	}
}
