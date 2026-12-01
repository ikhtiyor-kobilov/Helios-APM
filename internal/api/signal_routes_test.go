package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeLogs struct {
	filter        model.LogFilter
	patternFilter model.LogPatternFilter
	step          time.Duration

	lines    []model.LogLine
	patterns []model.LogPattern
	volume   model.LogVolume
	err      error
}

func (f *fakeLogs) Logs(_ context.Context, filter model.LogFilter) ([]model.LogLine, error) {
	f.filter = filter
	return f.lines, f.err
}

func (f *fakeLogs) LogVolume(_ context.Context, filter model.LogFilter, step time.Duration) (model.LogVolume, error) {
	f.filter, f.step = filter, step
	return f.volume, f.err
}

func (f *fakeLogs) LogPatterns(_ context.Context, filter model.LogPatternFilter) ([]model.LogPattern, error) {
	f.patternFilter = filter
	return f.patterns, f.err
}

type fakeMetrics struct {
	seriesFilter model.MetricSeriesFilter
	query        model.MetricQuery

	names  []string
	series []model.MetricSeriesInfo
	result model.MetricResult
	err    error
}

func (f *fakeMetrics) MetricNames(_ context.Context, filter model.MetricSeriesFilter) ([]string, error) {
	f.seriesFilter = filter
	return f.names, f.err
}

func (f *fakeMetrics) MetricSeries(_ context.Context, filter model.MetricSeriesFilter) ([]model.MetricSeriesInfo, error) {
	f.seriesFilter = filter
	return f.series, f.err
}

func (f *fakeMetrics) Metric(_ context.Context, q model.MetricQuery) (model.MetricResult, error) {
	f.query = q
	return f.result, f.err
}

func newSignalServer(t *testing.T, logs api.LogStore, metrics api.MetricStore) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{},
		Logs:    logs,
		Metrics: metrics,
		Logger:  slog.New(slog.DiscardHandler),
		Version: "test",
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestLogs_FilterCarriesLevelSearchAndTrace(t *testing.T) {
	logs := &fakeLogs{lines: []model.LogLine{{Body: "boom", Level: "error"}}}
	srv := newSignalServer(t, logs, nil)

	rec := get(t, srv, "/api/v1/logs?service=checkout&level=warn&q=boom"+
		"&trace_id=0123456789abcdef0123456789abcdef&attr=pod%3Dcheckout-7")

	assertStatus(t, rec, http.StatusOK)

	// "warn and above" must reach the store as the band's floor, so an emitter
	// sending warn3 still matches.
	if logs.filter.MinSeverity != model.SeverityWarn {
		t.Errorf("MinSeverity = %d, want %d", logs.filter.MinSeverity, model.SeverityWarn)
	}
	if logs.filter.Search != "boom" {
		t.Errorf("Search = %q", logs.filter.Search)
	}
	if logs.filter.TraceID.IsZero() {
		t.Error("trace_id did not reach the store; correlation would be silently ignored")
	}
	if logs.filter.Attributes["pod"] != "checkout-7" {
		t.Errorf("Attributes = %v", logs.filter.Attributes)
	}
}

func TestLogs_ATypedSearchBecomesTheFilter(t *testing.T) {
	logs := &fakeLogs{}
	srv := newSignalServer(t, logs, nil)

	query := url.QueryEscape(`service:checkout level:error @http.status:500 "connection refused" -healthcheck -@region:eu`)
	assertStatus(t, get(t, srv, "/api/v1/logs?query="+query), http.StatusOK)

	f := logs.filter
	if f.Service != "checkout" || f.MinSeverity != model.SeverityError {
		t.Errorf("service/level = %q/%d", f.Service, f.MinSeverity)
	}
	if len(f.Terms) != 1 || f.Terms[0] != "connection refused" || len(f.Excludes) != 1 || f.Excludes[0] != "healthcheck" {
		t.Errorf("terms = %q, excludes = %q", f.Terms, f.Excludes)
	}
	if f.Attributes["http.status"] != "500" || f.ExcludeAttributes["region"] != "eu" {
		t.Errorf("attributes = %v, excluded = %v", f.Attributes, f.ExcludeAttributes)
	}
}

// A search and a parameter that ask for different things have no answer.
func TestLogs_ATypedSearchThatDisagreesIs400(t *testing.T) {
	srv := newSignalServer(t, &fakeLogs{}, nil)
	for _, target := range []string{
		"/api/v1/logs?service=payment&query=service%3Acheckout",
		"/api/v1/logs?level=warn&query=level%3Aerror",
		"/api/v1/logs?query=%22unclosed",
	} {
		assertStatus(t, get(t, srv, target), http.StatusBadRequest)
	}
}

func TestLogs_RejectsAnUnknownLevel(t *testing.T) {
	// A typo must be a 400, not an empty stream that reads as "nothing logged".
	srv := newSignalServer(t, &fakeLogs{}, nil)

	rec := get(t, srv, "/api/v1/logs?level=warning")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestLogPatterns_NewOnlyAsksForADayOfAbsence(t *testing.T) {
	logs := &fakeLogs{}
	srv := newSignalServer(t, logs, nil)

	assertStatus(t, get(t, srv, "/api/v1/logs/patterns?new=true"), http.StatusOK)
	if logs.patternFilter.Lookback != 24*time.Hour {
		t.Errorf("Lookback = %s, want a day", logs.patternFilter.Lookback)
	}
	assertStatus(t, get(t, srv, "/api/v1/logs/patterns"), http.StatusOK)
	if logs.patternFilter.Lookback != 0 {
		t.Errorf("a plain list asked for a lookback of %s", logs.patternFilter.Lookback)
	}
}

func TestLogs_RejectsAPatternHashThatIsNotOne(t *testing.T) {
	srv := newSignalServer(t, &fakeLogs{}, nil)

	rec := get(t, srv, "/api/v1/logs?pattern=abc")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestLogPatterns_ReadsTheRollupWindow(t *testing.T) {
	logs := &fakeLogs{patterns: []model.LogPattern{{Hash: "17", Template: "user <num> logged in", Count: 900}}}
	srv := newSignalServer(t, logs, nil)

	rec := get(t, srv, "/api/v1/logs/patterns?service=checkout&limit=10")

	assertStatus(t, rec, http.StatusOK)
	if logs.patternFilter.Service != "checkout" || logs.patternFilter.Limit != 10 {
		t.Errorf("filter = %+v", logs.patternFilter)
	}

	body := decode[struct {
		Patterns []model.LogPattern `json:"patterns"`
	}](t, rec)
	if len(body.Patterns) != 1 || body.Patterns[0].Hash != "17" {
		t.Errorf("patterns = %+v", body.Patterns)
	}
}

func TestLogRoutes_AreAbsentWithoutALogStore(t *testing.T) {
	// An API pointed at an instance that stores no logs must 404 rather than
	// answer "no logs found", which reads as "your service is quiet".
	srv := newSignalServer(t, nil, nil)

	rec := get(t, srv, "/api/v1/logs")

	assertStatus(t, rec, http.StatusNotFound)
}

func TestMetricQuery_RequiresAName(t *testing.T) {
	srv := newSignalServer(t, nil, &fakeMetrics{})

	rec := get(t, srv, "/api/v1/metrics/query")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestMetricQuery_RejectsAnUnknownAggregation(t *testing.T) {
	srv := newSignalServer(t, nil, &fakeMetrics{})

	rec := get(t, srv, "/api/v1/metrics/query?name=cpu&agg=median")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestMetricQuery_PassesGroupingAndQuantile(t *testing.T) {
	metrics := &fakeMetrics{result: model.MetricResult{Name: "http.server.duration"}}
	srv := newSignalServer(t, nil, metrics)

	rec := get(t, srv, "/api/v1/metrics/query?name=http.server.duration"+
		"&agg=quantile&quantile=0.95&group_by=http.route,%20host.name&attr=env%3Dprod&step=60")

	assertStatus(t, rec, http.StatusOK)

	if got := metrics.query.GroupBy; len(got) != 2 || got[0] != "http.route" || got[1] != "host.name" {
		t.Errorf("GroupBy = %v", got)
	}
	if metrics.query.Quantile != 0.95 {
		t.Errorf("Quantile = %v", metrics.query.Quantile)
	}
	if metrics.query.Attributes["env"] != "prod" {
		t.Errorf("Attributes = %v", metrics.query.Attributes)
	}
	if metrics.query.Step != time.Minute {
		t.Errorf("Step = %v", metrics.query.Step)
	}
}

func TestMetricQuery_NarrowsToOneInstance(t *testing.T) {
	metrics := &fakeMetrics{result: model.MetricResult{Name: "jvm.memory.used"}}
	srv := newSignalServer(t, nil, metrics)

	rec := get(t, srv, "/api/v1/metrics/query?name=jvm.memory.used&service=orders&instance=orders-7f9")

	assertStatus(t, rec, http.StatusOK)
	if metrics.query.Instance != "orders-7f9" {
		t.Errorf("Instance = %q", metrics.query.Instance)
	}
}

func TestMetricQuery_RejectsAQuantileOutOfRange(t *testing.T) {
	srv := newSignalServer(t, nil, &fakeMetrics{})

	rec := get(t, srv, "/api/v1/metrics/query?name=cpu&agg=quantile&quantile=95")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestMetricNames_ReachTheStore(t *testing.T) {
	metrics := &fakeMetrics{names: []string{"system.cpu.utilization"}}
	srv := newSignalServer(t, nil, metrics)

	rec := get(t, srv, "/api/v1/metrics/names?q=cpu")

	assertStatus(t, rec, http.StatusOK)
	if metrics.seriesFilter.Search != "cpu" {
		t.Errorf("Search = %q", metrics.seriesFilter.Search)
	}

	body := decode[struct {
		Names []string `json:"names"`
	}](t, rec)
	if len(body.Names) != 1 {
		t.Errorf("names = %v", body.Names)
	}
}

// Production: the logs page asked for seven days of volume with no step; the
// default minute made 10080 points and the chart failed with "widen the step".
// A step left out is widened to fit the window; one given is kept as it is.
func TestLogVolume_AStepLeftOutFitsTheWindow(t *testing.T) {
	logs := &fakeLogs{}
	srv := newSignalServer(t, logs, nil)
	to := now.UTC()
	week := "from=" + to.Add(-7*24*time.Hour).Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)

	assertStatus(t, get(t, srv, "/api/v1/logs/volume?"+week), http.StatusOK)
	if logs.step != 10*time.Minute {
		t.Fatalf("step over a week = %s, want 10m", logs.step)
	}

	hour := "from=" + to.Add(-time.Hour).Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)
	assertStatus(t, get(t, srv, "/api/v1/logs/volume?"+hour), http.StatusOK)
	if logs.step != time.Minute {
		t.Fatalf("step over an hour = %s, want the default minute", logs.step)
	}

	assertStatus(t, get(t, srv, "/api/v1/logs/volume?step=60&"+week), http.StatusBadRequest)
}
