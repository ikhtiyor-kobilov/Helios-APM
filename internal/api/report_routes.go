package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/report"
)

// ReportSender delivers the weekly report now. Optional.
type ReportSender interface {
	Enabled() bool
	Send(ctx context.Context) error
}

// The weekly report reads every service and every incident, unscoped, so it
// is an administrator's view: a scoped reader would learn about services it
// may not see.
func (s *Server) reportRoutes(mux *http.ServeMux) {
	if s.reportSources == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/reports/weekly", auth.PermSettingsRead, s.handleWeeklyReport)
	if s.reportSender != nil {
		s.route(mux, http.MethodPost, "/api/v1/reports/weekly/send", auth.PermSettingsWrite, s.handleSendWeeklyReport)
	}
}

func (s *Server) handleWeeklyReport(w http.ResponseWriter, r *http.Request) error {
	rep, err := report.Build(r.Context(), *s.reportSources, s.now())
	if err != nil {
		return err
	}
	sends := s.reportSender != nil && s.reportSender.Enabled()
	writeJSON(w, http.StatusOK, map[string]any{"report": rep, "text": rep.Text(), "scheduled": sends})
	return nil
}

func (s *Server) handleSendWeeklyReport(w http.ResponseWriter, r *http.Request) error {
	if !s.reportSender.Enabled() {
		return badRequest("no report channels are configured: set HELIOS_REPORT_CHANNELS to the names of notification channels")
	}
	if err := s.reportSender.Send(r.Context()); err != nil {
		return &httpError{status: http.StatusBadGateway, code: "report_not_sent", message: err.Error()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
	return nil
}
