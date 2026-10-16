package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/helios-io/helios/internal/analytics"
	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
)

type recordingAnalytics struct {
	query  *analytics.Query
	filter analytics.Filter
}

func (a *recordingAnalytics) Analytics(_ context.Context, q *analytics.Query, f analytics.Filter) (analytics.Result, error) {
	a.query, a.filter = q, f
	return analytics.Result{Columns: []analytics.Column{{Name: "count(*)", Kind: "number"}}, Rows: [][]any{{3.0}}}, nil
}

func newAnalyticsServer(t *testing.T) (*authHarness, *recordingAnalytics) {
	t.Helper()
	a := &recordingAnalytics{}
	h := newAuthServerWith(t, authTestConfig(), func(opts *api.Options) { opts.Analytics = a })
	return h, a
}

func TestAnalytics_RunsAQueryInTheCallersWindowAndScope(t *testing.T) {
	h, a := newAnalyticsServer(t)
	token, csrf := h.scopedEditor(t, "team@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/analytics/query?range=1h&env=production",
		`{"query":"SELECT count(*) WHERE service = 'payment'"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if a.filter.Environment != "production" || len(a.filter.AllowedServices) != 1 || a.filter.AllowedServices[0] != "checkout" {
		t.Errorf("filter = %+v; the scope must be the caller's whatever the query says", a.filter)
	}
	var body struct {
		Result analytics.Result `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Result.Rows) != 1 {
		t.Fatalf("body = %s (%v)", rec.Body, err)
	}
}

func TestAnalytics_AQueryThatDoesNotParseSaysWhere(t *testing.T) {
	h, _ := newAnalyticsServer(t)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/analytics/query", `{"query":"SELECT nope"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Pos     int    `json:"pos"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "invalid_query" || body.Error.Pos != 7 {
		t.Errorf("error = %+v", body.Error)
	}
}
