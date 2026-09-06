package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeProfiles struct {
	filter model.ProfileFilter
	graph  model.Flamegraph
	types  []model.ProfileTypeSummary
	err    error
}

func (f *fakeProfiles) Flamegraph(_ context.Context, filter model.ProfileFilter) (model.Flamegraph, error) {
	f.filter = filter
	return f.graph, f.err
}

func (f *fakeProfiles) ProfileTypes(_ context.Context, filter model.ProfileFilter) ([]model.ProfileTypeSummary, error) {
	f.filter = filter
	return f.types, f.err
}

type fakeProfileWriter struct {
	samples []model.ProfileSample
	err     error
}

func (f *fakeProfileWriter) WriteProfiles(_ context.Context, samples []model.ProfileSample) error {
	f.samples = append(f.samples, samples...)
	return f.err
}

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

func newAnalysisServer(t *testing.T, profiles api.ProfileStore, writer api.ProfileIngest, analysis api.Analysis) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:         &fakeStore{},
		Profiles:      profiles,
		ProfileWriter: writer,
		Analysis:      analysis,
		Logger:        slog.New(slog.DiscardHandler),
		Version:       "test",
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestFlamegraph_RequiresAService(t *testing.T) {
	// Every service's stacks in one picture is a picture of nothing, and the
	// query behind it reads the whole window.
	srv := newAnalysisServer(t, &fakeProfiles{}, nil, nil)

	rec := get(t, srv, "/api/v1/profiles/flamegraph")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestFlamegraph_PassesTheProfileAndSampleType(t *testing.T) {
	profiles := &fakeProfiles{graph: model.Flamegraph{
		Service: "checkout", ProfileType: "heap", SampleType: "inuse_space", Unit: "bytes",
		Total: 900, Shown: 900,
		Rows: []model.FlameRow{{Stack: []string{"main.run", "main.parse"}, Value: 900}},
	}}
	srv := newAnalysisServer(t, profiles, nil, nil)

	rec := get(t, srv, "/api/v1/profiles/flamegraph?service=checkout&type=heap&sample_type=inuse_space&limit=50")

	assertStatus(t, rec, http.StatusOK)
	if profiles.filter.ProfileType != "heap" || profiles.filter.SampleType != "inuse_space" {
		t.Errorf("filter = %+v", profiles.filter)
	}
	if profiles.filter.Limit != 50 {
		t.Errorf("Limit = %d, want 50", profiles.filter.Limit)
	}

	body := decode[model.Flamegraph](t, rec)
	if len(body.Rows) != 1 || body.Rows[0].Value != 900 {
		t.Errorf("rows = %+v", body.Rows)
	}
}

func TestProfileRoutes_AreAbsentWithoutAProfileStore(t *testing.T) {
	srv := newAnalysisServer(t, nil, nil, nil)

	assertStatus(t, get(t, srv, "/api/v1/profiles/types"), http.StatusNotFound)
	assertStatus(t, post(t, srv, "/api/v1/ingest/profiles?service=checkout", ""), http.StatusNotFound)
}

// The ingest path is exercised with a real profile rather than a fixture: the
// point of the endpoint is that what runtime/pprof writes is accepted.
func TestIngestProfile_StoresWhatAProfilerWrote(t *testing.T) {
	writer := &fakeProfileWriter{}
	srv := newAnalysisServer(t, &fakeProfiles{}, writer, nil)

	var buf bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&buf, 0); err != nil {
		t.Fatalf("write goroutine profile: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/ingest/profiles?service=checkout&env=prod&type=goroutine&version=1.4.0", &buf)
	srv.ServeHTTP(rec, req)

	assertStatus(t, rec, http.StatusAccepted)
	if len(writer.samples) == 0 {
		t.Fatal("nothing was written")
	}

	got := writer.samples[0]
	if got.ServiceName != "checkout" || got.DeploymentEnv != "prod" || got.ProfileType != "goroutine" {
		t.Errorf("sample = %+v", got)
	}
	if got.ServiceVersion != "1.4.0" {
		t.Errorf("version = %q", got.ServiceVersion)
	}
	if len(got.Stack) == 0 || got.Value == 0 {
		t.Errorf("sample carries no stack or no weight: %+v", got)
	}
	// A snapshot profile has no time of its own, so the server's clock is
	// what keeps the rows out of ClickHouse's epoch partition.
	if got.Timestamp.IsZero() {
		t.Error("sample has no timestamp")
	}
}

func TestIngestProfile_RejectsMissingServiceAndBrokenPayloads(t *testing.T) {
	writer := &fakeProfileWriter{}
	srv := newAnalysisServer(t, &fakeProfiles{}, writer, nil)

	assertStatus(t, post(t, srv, "/api/v1/ingest/profiles", "anything"), http.StatusBadRequest)
	assertStatus(t, post(t, srv, "/api/v1/ingest/profiles?service=checkout", ""), http.StatusBadRequest)
	assertStatus(t, post(t, srv, "/api/v1/ingest/profiles?service=checkout", "not a profile"), http.StatusBadRequest)

	if len(writer.samples) != 0 {
		t.Errorf("a rejected upload still wrote %d samples", len(writer.samples))
	}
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
	srv := newAnalysisServer(t, nil, nil, analysis)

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
	srv := newAnalysisServer(t, nil, nil, analysis)

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap?service=checkout"), http.StatusOK)
	if analysis.heatmapFilter.Step != 0 {
		t.Errorf("Step = %s, want the store's own choice", analysis.heatmapFilter.Step)
	}

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap?service=checkout&status=warning"), http.StatusBadRequest)
}

func TestHeatmap_EmptyResultIsAnEmptyArray(t *testing.T) {
	srv := newAnalysisServer(t, nil, nil, &fakeAnalysis{})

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
	srv := newAnalysisServer(t, nil, nil, analysis)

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
	srv := newAnalysisServer(t, nil, nil, &fakeAnalysis{})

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
	srv := newAnalysisServer(t, nil, nil, nil)

	assertStatus(t, get(t, srv, "/api/v1/analysis/heatmap"), http.StatusNotFound)
	assertStatus(t, post(t, srv, "/api/v1/analysis/attributes", "{}"), http.StatusNotFound)
}
