package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/report"
)

type stubSender struct {
	enabled bool
	sent    int
	err     error
}

func (s *stubSender) Enabled() bool { return s.enabled }
func (s *stubSender) Send(context.Context) error {
	s.sent++
	return s.err
}

func reportHarness(t *testing.T, sender *stubSender) *authHarness {
	t.Helper()
	sources := &report.Sources{
		Services: func(context.Context, model.ServiceFilter) ([]model.ServiceSummary, error) {
			return []model.ServiceSummary{{Name: "checkout", RED: model.RED{Calls: 500}}}, nil
		},
	}
	return newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.ReportSources = sources
		o.ReportSender = sender
	})
}

func TestWeeklyReport_AdminReadsAndSends(t *testing.T) {
	sender := &stubSender{enabled: true}
	h := reportHarness(t, sender)
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/reports/weekly", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1 services answered 500 calls") {
		t.Fatalf("read: status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodPost, "/api/v1/reports/weekly/send", "", withSession(token, csrf))
	if rec.Code != http.StatusOK || sender.sent != 1 {
		t.Fatalf("send: status = %d, sent = %d", rec.Code, sender.sent)
	}

	sender.err = errors.New("smtp refused")
	rec = request(t, h.handler, http.MethodPost, "/api/v1/reports/weekly/send", "", withSession(token, csrf))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "smtp refused") {
		t.Fatalf("a failed send: status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestWeeklyReport_IsNotForAScopedReader(t *testing.T) {
	h := reportHarness(t, &stubSender{enabled: true})
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/reports/weekly", "", withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d for a viewer, want 403: the report is unscoped", rec.Code)
	}
}

func TestWeeklyReport_SendNeedsChannels(t *testing.T) {
	h := reportHarness(t, &stubSender{enabled: false})
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/reports/weekly/send", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "HELIOS_REPORT_CHANNELS") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}
