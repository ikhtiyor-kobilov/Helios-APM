package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Business reads a service's window in customers and money. Optional.
type Business interface {
	Business(ctx context.Context, f model.BusinessFilter) (model.BusinessReport, error)
}

func (s *Server) businessRoutes(mux *http.ServeMux) {
	if s.business == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/services/{name}/business", auth.PermTelemetryRead, s.handleServiceBusiness)
}

// handleServiceBusiness answers "who did this touch, and what was it worth"
// for one service's window — the line an incident's impact is written from.
func (s *Server) handleServiceBusiness(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	values, users := s.businessValueAttrs, s.businessUserAttrs
	if len(values) == 0 {
		values = model.DefaultValueAttributes
	}
	if len(users) == 0 {
		users = model.DefaultUserAttributes
	}
	report, err := s.business.Business(r.Context(), model.BusinessFilter{
		Range: window, Service: name, Environment: q.Get("env"),
		ValueAttributes: values, UserAttributes: users,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "report": report})
	return nil
}
