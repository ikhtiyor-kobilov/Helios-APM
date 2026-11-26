package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/profiles"
)

// maxProfileBody bounds one pprof upload. A 30-second CPU profile of a busy
// service is a few hundred KiB compressed; a heap profile with every
// allocation site a few MiB.
const maxProfileBody = 32 << 20

// Profiles stores and reads the profiling pillar. Optional: without it the
// routes are not registered.
type Profiles interface {
	WriteProfiles(ctx context.Context, rows []model.ProfileSample) error
	ProfileTop(ctx context.Context, f model.ProfileFilter) (model.ProfileTop, error)
}

func (s *Server) profileRoutes(mux *http.ServeMux) {
	if s.profiles == nil {
		return
	}
	s.route(mux, http.MethodPost, "/api/v1/ingest/profiles", auth.PermIngestWrite, s.handleIngestProfile)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}/profiles", auth.PermTelemetryRead, s.handleServiceProfiles)
}

// handleIngestProfile stores one pprof file. The query says whose it is and
// what kind: pprof records what was measured, not why it was collected.
func (s *Server) handleIngestProfile(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	meta := profiles.Meta{Service: q.Get("service"), Environment: q.Get("env"), Version: q.Get("version"), Type: q.Get("type")}
	if err := meta.Validate(); err != nil {
		return badRequest("%s", err)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProfileBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return badRequest("the profile is larger than %d MiB", maxProfileBody>>20)
		}
		return badRequest("body: %s", err)
	}
	if len(body) == 0 {
		return badRequest("a pprof profile is required in the request body")
	}
	rows, err := profiles.Parse(body, meta, s.now())
	if err != nil {
		return badRequest("%s", err)
	}
	if err := s.profiles.WriteProfiles(r.Context(), rows); err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"service": meta.Service, "type": meta.Type, "rows": len(rows)})
	return nil
}

// handleServiceProfiles is a service's profiles of one kind in the window:
// the kinds it sent, its functions by own and total value, its hot lines.
func (s *Server) handleServiceProfiles(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 0 {
			return badRequest("limit: %q is not a positive number", raw)
		}
	}
	top, err := s.profiles.ProfileTop(r.Context(), model.ProfileFilter{
		Range: window, Service: name, Environment: q.Get("env"),
		ProfileType: q.Get("type"), SampleType: q.Get("sample_type"), Limit: limit,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, top)
	return nil
}
