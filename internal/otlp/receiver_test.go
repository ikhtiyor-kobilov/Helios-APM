package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

// captureConsumer records what the receiver pushed.
type captureConsumer struct {
	mu    sync.Mutex
	spans []model.Span
	err   error
}

func (c *captureConsumer) Push(spans []model.Span) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.spans = append(c.spans, spans...)
	return nil
}

func (c *captureConsumer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.spans)
}

func buildRequest(spans ...*tracev1.Span) *coltracev1.ExportTraceServiceRequest {
	rs := &tracev1.ResourceSpans{
		ScopeSpans: []*tracev1.ScopeSpans{{Spans: spans}},
	}
	return &coltracev1.ExportTraceServiceRequest{ResourceSpans: []*tracev1.ResourceSpans{rs}}
}

func postProtobuf(t *testing.T, handler http.Handler, req *coltracev1.ExportTraceServiceRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := proto.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestHTTPHandler_AcceptsProtobufSpans(t *testing.T) {
	consumer := &captureConsumer{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer})

	w := postProtobuf(t, handler, buildRequest(basicSpan(), basicSpan()))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if got := consumer.count(); got != 2 {
		t.Errorf("consumer received %d spans, want 2", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/x-protobuf" {
		t.Errorf("response Content-Type = %q", ct)
	}
}

func TestHTTPHandler_AcceptsGzippedBodies(t *testing.T) {
	consumer := &captureConsumer{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer})

	body, err := proto.Marshal(buildRequest(basicSpan()))
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodPost, "/v1/traces", &compressed)
	r.Header.Set("Content-Type", "application/x-protobuf")
	r.Header.Set("Content-Encoding", "gzip")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if consumer.count() != 1 {
		t.Errorf("consumer received %d spans, want 1", consumer.count())
	}
}

func TestHTTPHandler_AcceptsJSON(t *testing.T) {
	consumer := &captureConsumer{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer})

	// OTLP/JSON encodes ids as hex strings and timestamps as strings.
	body := `{"resourceSpans":[{"resource":{"attributes":[
		{"key":"service.name","value":{"stringValue":"checkout"}}]},
		"scopeSpans":[{"spans":[{
			"traceId":"0123456789abcdef0123456789abcdef",
			"spanId":"1111111111111111",
			"name":"POST /checkout","kind":2,
			"startTimeUnixNano":"1756563730000000000",
			"endTimeUnixNano":"1756563730310000000"}]}]}]}`

	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte(body)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if consumer.count() != 1 {
		t.Fatalf("consumer received %d spans, want 1", consumer.count())
	}
	if got := consumer.spans[0].ServiceName; got != "checkout" {
		t.Errorf("ServiceName = %q", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("response Content-Type = %q, want it to mirror the request", ct)
	}
}

func TestHTTPHandler_RejectsUnsupportedMediaType(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte("hello")))
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", w.Code)
	}
}

func TestHTTPHandler_RejectsMalformedPayloads(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader([]byte("not protobuf")))
	r.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestHTTPHandler_RejectsNonPOST(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	r := httptest.NewRequest(http.MethodGet, "/v1/traces", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", w.Code)
	}
}

func TestHTTPHandler_SignalsBackpressureWithRetryAfter(t *testing.T) {
	// An agent must be told to retry, not told it succeeded. A 200 here means
	// silently lost telemetry, which is the worst possible failure for this
	// system.
	consumer := &captureConsumer{err: errors.New("overloaded")}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer})

	w := postProtobuf(t, handler, buildRequest(basicSpan()))

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After header; agents need a backoff hint")
	}
}

func TestHTTPHandler_ReportsRejectedSpansAsPartialSuccess(t *testing.T) {
	consumer := &captureConsumer{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer})

	good := basicSpan()
	bad := basicSpan()
	bad.TraceId = nil // undecodable

	body, err := proto.Marshal(buildRequest(good, bad))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}

	var resp coltracev1.ExportTraceServiceResponse
	if err := proto.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.PartialSuccess == nil || resp.PartialSuccess.RejectedSpans != 1 {
		t.Errorf("partial success = %+v, want 1 rejected span", resp.PartialSuccess)
	}
	if consumer.count() != 1 {
		t.Errorf("consumer received %d spans, want the 1 decodable one", consumer.count())
	}
}

func TestHTTPHandler_EnforcesTheRequestSizeLimit(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{
		Consumer: &captureConsumer{}, MaxRequestBytes: 32,
	})

	r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(make([]byte, 1024)))
	r.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", w.Code)
	}
}

func TestHTTPHandler_ServesAHealthEndpoint(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("health body is not JSON: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("health body = %v", body)
	}
}

func TestHTTPHandler_UnknownPathIs404(t *testing.T) {
	handler := NewHTTPHandler(ReceiverOptions{Consumer: &captureConsumer{}})

	r := httptest.NewRequest(http.MethodPost, "/v1/logs", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

// --- gRPC ------------------------------------------------------------------

func startGRPC(t *testing.T, consumer Consumer) coltracev1.TraceServiceClient {
	t.Helper()

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	NewGRPCReceiver(ReceiverOptions{Consumer: consumer}).Register(server)

	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return coltracev1.NewTraceServiceClient(conn)
}

func TestGRPCReceiver_AcceptsSpans(t *testing.T) {
	consumer := &captureConsumer{}
	client := startGRPC(t, consumer)

	resp, err := client.Export(context.Background(), buildRequest(basicSpan(), basicSpan()))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if resp.PartialSuccess != nil && resp.PartialSuccess.RejectedSpans != 0 {
		t.Errorf("rejected %d spans unexpectedly", resp.PartialSuccess.RejectedSpans)
	}
	if consumer.count() != 2 {
		t.Errorf("consumer received %d spans, want 2", consumer.count())
	}
}

func TestGRPCReceiver_ReportsBackpressureAsResourceExhausted(t *testing.T) {
	client := startGRPC(t, &captureConsumer{err: errors.New("overloaded")})

	_, err := client.Export(context.Background(), buildRequest(basicSpan()))
	if err == nil {
		t.Fatal("Export succeeded while the pipeline was overloaded")
	}
	if got := status.Code(err); got != codes.ResourceExhausted {
		t.Errorf("code = %v, want ResourceExhausted", got)
	}
}

func TestGRPCReceiver_ReportsRejectedSpans(t *testing.T) {
	consumer := &captureConsumer{}
	client := startGRPC(t, consumer)

	bad := basicSpan()
	bad.SpanId = []byte{1}

	resp, err := client.Export(context.Background(), buildRequest(basicSpan(), bad))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if resp.PartialSuccess == nil || resp.PartialSuccess.RejectedSpans != 1 {
		t.Errorf("partial success = %+v, want 1 rejected", resp.PartialSuccess)
	}
}

func TestGRPCReceiver_EmptyRequestIsAccepted(t *testing.T) {
	consumer := &captureConsumer{}
	client := startGRPC(t, consumer)

	if _, err := client.Export(context.Background(), &coltracev1.ExportTraceServiceRequest{}); err != nil {
		t.Fatalf("Export of an empty request: %v", err)
	}
	if consumer.count() != 0 {
		t.Errorf("consumer received %d spans from an empty request", consumer.count())
	}
}

// fakeObserver records what the receiver reported about each request.
type fakeObserver struct {
	mu       sync.Mutex
	accepted [][]ServiceRef
	signals  []Signal
}

func (o *fakeObserver) IngestAccepted(_ string, signal Signal, services []ServiceRef, _ int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.accepted = append(o.accepted, services)
	o.signals = append(o.signals, signal)
}

func (o *fakeObserver) IngestRejected(string, string) {}

func (o *fakeObserver) last() []ServiceRef {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.accepted) == 0 {
		return nil
	}
	return o.accepted[len(o.accepted)-1]
}

func TestHTTPHandler_ReportsTheEnvironmentBesideTheServiceName(t *testing.T) {
	consumer := &captureConsumer{}
	observer := &fakeObserver{}
	handler := NewHTTPHandler(ReceiverOptions{Consumer: consumer, Observer: observer})

	req := &coltracev1.ExportTraceServiceRequest{ResourceSpans: resourceSpans(
		[]*commonv1.KeyValue{
			strAttr("service.name", "checkout"),
			strAttr("deployment.environment", "staging"),
		}, basicSpan())}

	if w := postProtobuf(t, handler, req); w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}

	got := observer.last()
	want := []ServiceRef{{Name: "checkout", Environment: "staging"}}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("observer was told %+v, want %+v: a service is one name in one environment", got, want)
	}
}
