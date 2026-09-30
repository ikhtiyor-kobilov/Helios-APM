package otlp

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	collogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	metricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

type captureLogs struct {
	records []model.LogRecord
	err     error
}

func (c *captureLogs) Push(records []model.LogRecord) error {
	if c.err != nil {
		return c.err
	}
	c.records = append(c.records, records...)
	return nil
}

type captureMetrics struct {
	points []model.MetricPoint
	err    error
}

func (c *captureMetrics) Push(points []model.MetricPoint) error {
	if c.err != nil {
		return c.err
	}
	c.points = append(c.points, points...)
	return nil
}

func post(t *testing.T, handler http.Handler, path string, msg proto.Message) *httptest.ResponseRecorder {
	t.Helper()
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	r.Header.Set("Content-Type", contentTypeProtobuf)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func logsRequest() *collogsv1.ExportLogsServiceRequest {
	return &collogsv1.ExportLogsServiceRequest{
		ResourceLogs: resourceLogs(&logsv1.LogRecord{
			TimeUnixNano:   1_700_000_000_000_000_000,
			SeverityNumber: logsv1.SeverityNumber_SEVERITY_NUMBER_ERROR,
			SeverityText:   "ERROR",
			Body:           stringValue("payment 42 declined"),
		}),
	}
}

func TestHTTPHandler_AcceptsLogs(t *testing.T) {
	consumer := &captureLogs{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}, LogConsumer: consumer})

	w := post(t, handler, "/v1/logs", logsRequest())

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", w.Code, w.Body.String())
	}
	if len(consumer.records) != 1 {
		t.Fatalf("consumer received %d records, want 1", len(consumer.records))
	}
	if consumer.records[0].ServiceName != "checkout" {
		t.Errorf("service = %q, want checkout", consumer.records[0].ServiceName)
	}
	// The template is computed at ingest, not at query time; without it the
	// pattern view would have to read every body it ever stored.
	if consumer.records[0].PatternTemplate != "payment <num> declined" {
		t.Errorf("template = %q", consumer.records[0].PatternTemplate)
	}
}

func TestHTTPHandler_DoesNotServeLogsWithoutAConsumer(t *testing.T) {
	// A collector with logs turned off must refuse the endpoint rather than
	// answer 200 for telemetry nothing stored.
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	w := post(t, handler, "/v1/logs", logsRequest())

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when logs are disabled", w.Code)
	}
}

func TestHTTPHandler_LogsBackpressureIsRetryable(t *testing.T) {
	consumer := &captureLogs{err: errors.New("pipeline is overloaded")}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}, LogConsumer: consumer})

	w := post(t, handler, "/v1/logs", logsRequest())

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After: the agent has nothing to back off by")
	}
}

func TestHTTPHandler_AcceptsMetricsAndReportsRefusedPoints(t *testing.T) {
	consumer := &captureMetrics{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}, MetricConsumer: consumer})

	req := &colmetricsv1.ExportMetricsServiceRequest{
		ResourceMetrics: resourceMetrics(
			&metricsv1.Metric{
				Name: "process.memory.usage",
				Unit: "By",
				Data: &metricsv1.Metric_Gauge{Gauge: &metricsv1.Gauge{
					DataPoints: []*metricsv1.NumberDataPoint{{
						TimeUnixNano: 1_700_000_000_000_000_000,
						Value:        &metricsv1.NumberDataPoint_AsDouble{AsDouble: 512},
					}},
				}},
			},
			// A summary cannot be re-aggregated, so it is refused rather than
			// stored as something that charts and is wrong.
			&metricsv1.Metric{
				Name: "legacy.latency",
				Data: &metricsv1.Metric_Summary{Summary: &metricsv1.Summary{
					DataPoints: []*metricsv1.SummaryDataPoint{{TimeUnixNano: 1}},
				}},
			},
		),
	}

	w := post(t, handler, "/v1/metrics", req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", w.Code, w.Body.String())
	}
	if len(consumer.points) != 1 {
		t.Fatalf("consumer received %d points, want 1", len(consumer.points))
	}

	var resp colmetricsv1.ExportMetricsServiceResponse
	if err := proto.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got := resp.GetPartialSuccess().GetRejectedDataPoints(); got != 1 {
		t.Errorf("rejected data points = %d, want 1: the sender must learn the size of the loss", got)
	}
}

func TestServicesOf_ListsDistinctServicesInOrder(t *testing.T) {
	records := []model.LogRecord{
		{ServiceName: "checkout", DeploymentEnv: "production"},
		{ServiceName: ""},
		{ServiceName: "cart", DeploymentEnv: "production"},
		{ServiceName: "checkout", DeploymentEnv: "production"},
		// The same name in another environment is not the same service.
		{ServiceName: "checkout", DeploymentEnv: "staging"},
	}
	got := servicesOf(records, func(r model.LogRecord) ServiceRef {
		return ServiceRef{Name: r.ServiceName, Environment: r.DeploymentEnv}
	})

	want := []ServiceRef{
		{Name: "checkout", Environment: "production"},
		{Name: "cart", Environment: "production"},
		{Name: "checkout", Environment: "staging"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("services = %v, want %v", got, want)
	}
}

// Discovery provisions request objectives only for what sent spans, so the
// observer has to be told which pillar a request carried: a host or a database
// container reporting metrics is not a service with requests to fail.
func TestHTTPHandler_TellsTheObserverWhichSignalArrived(t *testing.T) {
	observer := &fakeObserver{}
	handler := NewHTTPHandler(ReceiverOptions{
		Consumer:       &captureConsumer{},
		LogConsumer:    &captureLogs{},
		MetricConsumer: &captureMetrics{},
		Observer:       observer,
	})

	traces := &coltracev1.ExportTraceServiceRequest{ResourceSpans: resourceSpans(
		[]*commonv1.KeyValue{strAttr("service.name", "checkout")}, basicSpan())}
	metrics := &colmetricsv1.ExportMetricsServiceRequest{ResourceMetrics: resourceMetrics(&metricsv1.Metric{
		Name: "process.memory.usage",
		Data: &metricsv1.Metric_Gauge{Gauge: &metricsv1.Gauge{
			DataPoints: []*metricsv1.NumberDataPoint{{
				TimeUnixNano: 1_700_000_000_000_000_000,
				Value:        &metricsv1.NumberDataPoint_AsDouble{AsDouble: 1},
			}},
		}},
	})}
	for path, msg := range map[string]proto.Message{"/v1/traces": traces, "/v1/logs": logsRequest(), "/v1/metrics": metrics} {
		if w := post(t, handler, path, msg); w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body %q", path, w.Code, w.Body.String())
		}
	}

	got := map[Signal]bool{}
	for _, s := range observer.signals {
		got[s] = true
	}
	for _, want := range []Signal{SignalTraces, SignalLogs, SignalMetrics} {
		if !got[want] {
			t.Errorf("observer was never told of %q; it heard %v", want, observer.signals)
		}
	}
}
