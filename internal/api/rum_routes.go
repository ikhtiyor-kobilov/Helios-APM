package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/rum"
)

// RUMReader is the ClickHouse side of the Experience pages.
type RUMReader interface {
	Summaries(ctx context.Context, apps []string, from, to time.Time) (map[string]rum.Summary, error)
	Overview(ctx context.Context, f rum.Filter) (rum.Overview, error)
	Pages(ctx context.Context, f rum.Filter, mobile bool, limit int) ([]rum.PageRow, error)
	Errors(ctx context.Context, f rum.Filter, limit int) ([]rum.ErrorGroup, error)
	ErrorDetail(ctx context.Context, f rum.Filter, fingerprint uint64) (rum.ErrorDetail, bool, error)
	Requests(ctx context.Context, f rum.Filter, limit int) ([]rum.RequestRow, error)
	Sessions(ctx context.Context, f rum.Filter, withErrors bool, limit int) ([]rum.SessionRow, error)
	Session(ctx context.Context, f rum.Filter, id string) (rum.Session, bool, error)
	Environments(ctx context.Context, f rum.Filter) (rum.Environments, error)
	AppStarts(ctx context.Context, f rum.Filter) ([]rum.AppStartRow, error)
}

// The Experience section: what an app's users lived through. Every route
// below names its app with ?app=, the app's name, because the app list is
// /api/v1/rum/apps/{id} and a second {name} at the same depth would make the
// two patterns ambiguous.
func (s *Server) rumReadRoutes(mux *http.ServeMux) {
	if s.rumApps == nil || s.rumReader == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/rum/summary", auth.PermTelemetryRead, s.handleRUMSummary)
	s.route(mux, http.MethodGet, "/api/v1/rum/overview", auth.PermTelemetryRead, s.handleRUMOverview)
	s.route(mux, http.MethodGet, "/api/v1/rum/pages", auth.PermTelemetryRead, s.handleRUMPages)
	s.route(mux, http.MethodGet, "/api/v1/rum/errors", auth.PermTelemetryRead, s.handleRUMErrors)
	s.route(mux, http.MethodGet, "/api/v1/rum/errors/{fingerprint}", auth.PermTelemetryRead, s.handleRUMError)
	s.route(mux, http.MethodGet, "/api/v1/rum/requests", auth.PermTelemetryRead, s.handleRUMRequests)
	s.route(mux, http.MethodGet, "/api/v1/rum/sessions", auth.PermTelemetryRead, s.handleRUMSessions)
	s.route(mux, http.MethodGet, "/api/v1/rum/sessions/{id}", auth.PermTelemetryRead, s.handleRUMSession)
	s.route(mux, http.MethodGet, "/api/v1/rum/environments", auth.PermTelemetryRead, s.handleRUMEnvironments)
	s.route(mux, http.MethodGet, "/api/v1/rum/app-starts", auth.PermTelemetryRead, s.handleRUMAppStarts)
}

// summaryRow is an app on the Experience list: its setup and its window.
type summaryRow struct {
	rum.Summary
	ID      int64 `json:"id"`
	Enabled bool  `json:"enabled"`
}

func (s *Server) handleRUMSummary(w http.ResponseWriter, r *http.Request) error {
	window, err := parseTimeRange(r.URL.Query(), s.now())
	if err != nil {
		return err
	}
	apps, err := s.rumApps.RUMApps(r.Context())
	if err != nil {
		return err
	}
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		if requireServiceInScope(r, app.Name) == nil {
			names = append(names, app.Name)
		}
	}
	sums, err := s.rumReader.Summaries(r.Context(), names, window.From, window.To)
	if err != nil {
		return err
	}
	rows := make([]summaryRow, 0, len(names))
	for _, app := range apps {
		if requireServiceInScope(r, app.Name) != nil {
			continue
		}
		sum := sums[app.Name]
		sum.App, sum.Platform = app.Name, app.Platform
		rows = append(rows, summaryRow{Summary: sum, ID: app.ID, Enabled: app.Enabled})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Sessions > rows[j].Sessions })
	writeJSON(w, http.StatusOK, map[string]any{"apps": rows, "from": window.From, "to": window.To})
	return nil
}

// rumFilter reads ?app= and the window and slices, and resolves the app.
func (s *Server) rumFilter(r *http.Request) (rum.Filter, rum.App, error) {
	q := r.URL.Query()
	name := q.Get("app")
	if name == "" {
		return rum.Filter{}, rum.App{}, badRequest("app is required")
	}
	if err := requireServiceInScope(r, name); err != nil {
		return rum.Filter{}, rum.App{}, err
	}
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return rum.Filter{}, rum.App{}, err
	}
	apps, err := s.rumApps.RUMApps(r.Context())
	if err != nil {
		return rum.Filter{}, rum.App{}, err
	}
	var app rum.App
	found := false
	for _, a := range apps {
		if a.Name == name {
			app, found = a, true
			break
		}
	}
	if !found {
		return rum.Filter{}, rum.App{}, notFound("no such RUM app")
	}
	return rum.Filter{
		App: name, Range: window, Env: q.Get("env"), Route: q.Get("route"), Browser: q.Get("browser"),
		OS: q.Get("os"), DeviceType: q.Get("device_type"), AppVersion: q.Get("version"),
	}, app, nil
}

func rumLimit(r *http.Request, def int) (int, error) {
	n, err := parseInt(r.URL.Query(), "limit")
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return def, nil
	}
	if n > maxLimit {
		n = maxLimit
	}
	return n, nil
}

func (s *Server) handleRUMOverview(w http.ResponseWriter, r *http.Request) error {
	f, app, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	ov, err := s.rumReader.Overview(r.Context(), f)
	if err != nil {
		return err
	}
	ov.Summary.Platform = app.Platform
	writeJSON(w, http.StatusOK, ov)
	return nil
}

func (s *Server) handleRUMPages(w http.ResponseWriter, r *http.Request) error {
	f, app, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	limit, err := rumLimit(r, 100)
	if err != nil {
		return err
	}
	pages, err := s.rumReader.Pages(r.Context(), f, app.Platform.Mobile(), limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": pages})
	return nil
}

func (s *Server) handleRUMErrors(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	limit, err := rumLimit(r, 100)
	if err != nil {
		return err
	}
	groups, err := s.rumReader.Errors(r.Context(), f, limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"errors": groups})
	return nil
}

func (s *Server) handleRUMError(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	fingerprint, err := strconv.ParseUint(r.PathValue("fingerprint"), 10, 64)
	if err != nil {
		return badRequest("fingerprint must be the number the error list gives")
	}
	detail, found, err := s.rumReader.ErrorDetail(r.Context(), f, fingerprint)
	if err != nil {
		return err
	}
	if !found {
		return notFound("this error did not happen in the window")
	}
	writeJSON(w, http.StatusOK, detail)
	return nil
}

func (s *Server) handleRUMRequests(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	limit, err := rumLimit(r, 100)
	if err != nil {
		return err
	}
	rows, err := s.rumReader.Requests(r.Context(), f, limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": rows})
	return nil
}

func (s *Server) handleRUMSessions(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	limit, err := rumLimit(r, 100)
	if err != nil {
		return err
	}
	rows, err := s.rumReader.Sessions(r.Context(), f, r.URL.Query().Get("errors") == "true", limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": rows})
	return nil
}

func (s *Server) handleRUMSession(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if id == "" || len(id) > 128 {
		return badRequest("id must be a session id")
	}
	session, found, err := s.rumReader.Session(r.Context(), f, id)
	if err != nil {
		return err
	}
	if !found {
		return notFound("this session has nothing in the window")
	}
	writeJSON(w, http.StatusOK, session)
	return nil
}

func (s *Server) handleRUMEnvironments(w http.ResponseWriter, r *http.Request) error {
	f, _, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	envs, err := s.rumReader.Environments(r.Context(), f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, envs)
	return nil
}

func (s *Server) handleRUMAppStarts(w http.ResponseWriter, r *http.Request) error {
	f, app, err := s.rumFilter(r)
	if err != nil {
		return err
	}
	if !app.Platform.Mobile() {
		return badRequest("app starts are measured on phones; %s is a web app", app.Name)
	}
	rows, err := s.rumReader.AppStarts(r.Context(), f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"starts": rows})
	return nil
}
