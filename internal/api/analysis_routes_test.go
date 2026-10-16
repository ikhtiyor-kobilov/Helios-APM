package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeAnalysis struct {
	heatmapFilter model.HeatmapFilter
	diffFilter    model.AttributeDiffFilter

	heatmap model.Heatmap
	diff    model.AttributeDiffResult
	err     error
}

func (f *fakeAnalysis) Heatmap(_ context.Context, filter model.HeatmapFilter) (model.Heatmap, error) {
	f.heatmapFilter = filter
	return f.heatmap, f.err
}

func (f *fakeAnalysis) AttributeDiff(_ context.Context, filter model.AttributeDiffFilter) (model.AttributeDiffResult, error) {
	f.diffFilter = filter
	return f.diff, f.err
}

func newAnalysisServer(t *testing.T, analysis api.Analysis) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:    &fakeStore{},
		Analysis: analysis,
		Logger:   slog.New(slog.DiscardHandler),
		Version:  "test",
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestHeatmap_PassesTheWindowStepAndExemplars(t *testing.T) {
	analysis := &fakeAnalysis{heatmap: model.Heatmap{
		StepSeconds: 60,
		MaxCount:    12,
		Cells: []model.HeatmapCell{{
			Bucket: 12, LowNS: 1_000_000, HighNS: 3_162_278, Count: 12,
			Exemplars: []model.Exemplar{{TraceID: "abc", DurationNS: 1_500_000}},
		}},
	}}
	srv := newAnalysisServer(t, analysis)

	rec := get(t, srv, "/api/v1/analysis/heatmap?service=checkout&operation=GET+%2Fcart&step=60&exemplars=5&status=error")

	assertStatus(t, rec, http.StatusOK)
	if analysis.heatmapFilter.Service != "checkout" || analysis.heatmapFilter.Operation != "GET /cart" {
		t.Errorf("filter = %+v", analysis.heatmapFilter)
	}
	if analysis.heatmapFilter.Step != time.Minute || analysis.heatmapFilter.Exemplars != 5 {
		t.Errorf("step = %s, exemplars = %d", analysis.heatmapFilter.Step, analysis.heatmapFilter.Exemplars)
	}
	if !analysis.heatmapFilter.OnlyErrors {
		t.Error("status=error did not narrow to failures")
	}

	body := decode[model.Heatmap](t, rec)
	if len(body.Cells) != 1 || body.Cells[0].Exemplars[0].TraceID != "abc" {
		t.Errorf("cells = %+v", body.Cells)
	}
}

// Without a step the server picks one, which is a drawing decision rather than
// a query the caller made.
func TestHeatmap_StepIsOptional(t *testing.T) {
	analysis := &fakeAnalysis{}
	srv := newAnalysisServer(t, analysis)

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap?service=checkout"), http.StatusOK)
	if analysis.heatmapFilter.Step != 0 {
		t.Errorf("Step = %s, want the store's own choice", analysis.heatmapFilter.Step)
	}

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap?service=checkout&status=warning"), http.StatusBadRequest)
}

func TestHeatmap_EmptyResultIsAnEmptyArray(t *testing.T) {
	srv := newAnalysisServer(t, &fakeAnalysis{})

	rec := get(t, srv, "/api/v1/analysis/heatmap?service=checkout")

	assertStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); !contains(got, `"cells":[]`) {
		t.Errorf("body = %s, want an empty array", got)
	}
}

func TestAttributeDiff_SplitsOnePopulationByDuration(t *testing.T) {
	analysis := &fakeAnalysis{diff: model.AttributeDiffResult{
		SelectionTotal: 1000, BaselineTotal: 10000,
		Attributes: []model.AttributeDiff{{Key: "tenant", Value: "acme", Score: 0.6, Summary: "tenant=acme covers 80%"}},
	}}
	srv := newAnalysisServer(t, analysis)

	rec := post(t, srv, "/api/v1/analysis/attributes", `{
		"service": "checkout",
		"selection": {"min_duration_ns": 2000000000},
		"baseline": {"max_duration_ns": 2000000000},
		"limit": 20
	}`)

	assertStatus(t, rec, http.StatusOK)
	if analysis.diffFilter.Selection.MinDurationNS != 2_000_000_000 {
		t.Errorf("selection = %+v", analysis.diffFilter.Selection)
	}
	if analysis.diffFilter.Baseline.MaxDurationNS != 2_000_000_000 {
		t.Errorf("baseline = %+v", analysis.diffFilter.Baseline)
	}
	// Both sides inherit the top-level service and window.
	if analysis.diffFilter.Selection.Service != "checkout" || analysis.diffFilter.Baseline.Service != "checkout" {
		t.Errorf("service did not reach both populations: %+v", analysis.diffFilter)
	}
	if !analysis.diffFilter.Selection.Range.To.Equal(now) {
		t.Errorf("range = %+v, want it to end at the request time", analysis.diffFilter.Selection.Range)
	}

	body := decode[model.AttributeDiffResult](t, rec)
	if len(body.Attributes) != 1 || body.Attributes[0].Key != "tenant" {
		t.Errorf("attributes = %+v", body.Attributes)
	}
}

func TestAttributeDiff_RefusesInputThatCannotExplainAnything(t *testing.T) {
	srv := newAnalysisServer(t, &fakeAnalysis{})

	cases := map[string]string{
		"identical populations": `{"service":"checkout","selection":{},"baseline":{}}`,
		"inverted band":         `{"selection":{"min_duration_ns":5,"max_duration_ns":2},"baseline":{"only_errors":true}}`,
		"negative duration":     `{"selection":{"min_duration_ns":-1},"baseline":{"only_errors":true}}`,
		"unknown field":         `{"selection":{},"baseline":{},"sort":"lift"}`,
		"empty body":            ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			assertStatus(t, post(t, srv, "/api/v1/analysis/attributes", body), http.StatusBadRequest)
		})
	}
}

func TestAnalysisRoutes_AreAbsentWithoutAnAnalyzer(t *testing.T) {
	srv := newAnalysisServer(t, nil)

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap"), http.StatusNotFound)
	assertStatus(t, post(t, srv, "/api/v1/analysis/attributes", "{}"), http.StatusNotFound)
}
