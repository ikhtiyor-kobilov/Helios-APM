package otlp

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

/*
 * The receive path, measured.
 *
 * These exist to be compared against themselves after a change, not to produce
 * a number for a README: decode is the one piece of HELIOS that runs once per
 * span at whatever rate the fleet emits, so a regression here is a regression
 * in the maximum ingest rate of the whole system.
 *
 * Run with `make bench`.
 */

// discardConsumer is the cheapest possible sink, so a benchmark measures the
// receiver rather than whatever is behind it.
type discardConsumer struct{}

func (discardConsumer) Push([]model.Span) error { return nil }

// benchPayload builds one export request holding spans spans, shaped like a
// real service's: a resource with the usual identity attributes, and spans
// carrying HTTP semantics.
func benchPayload(spans int) []*tracev1.ResourceSpans {
	batch := make([]*tracev1.Span, spans)
	for i := range batch {
		span := basicSpan()
		span.Attributes = []*commonv1.KeyValue{
			stringAttr("http.request.method", "POST"),
			stringAttr("url.path", "/checkout"),
			stringAttr("http.response.status_code", "200"),
			stringAttr("server.address", "payment"),
		}
		batch[i] = span
	}

	return []*tracev1.ResourceSpans{{
		Resource: &resourcev1.Resource{Attributes: []*commonv1.KeyValue{
			stringAttr("service.name", "checkout"),
			stringAttr("service.version", "v2.4.1"),
			stringAttr("deployment.environment.name", "production"),
			stringAttr("host.name", "node-7"),
		}},
		ScopeSpans: []*tracev1.ScopeSpans{{
			Scope: &commonv1.InstrumentationScope{Name: "bench", Version: "1.0"},
			Spans: batch,
		}},
	}}
}

func stringAttr(key, value string) *commonv1.KeyValue {
	return &commonv1.KeyValue{
		Key:   key,
		Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: value}},
	}
}

func BenchmarkDecode(b *testing.B) {
	payload := benchPayload(200)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := Decode(payload); len(got) != 200 {
			b.Fatalf("decoded %d spans", len(got))
		}
	}
	b.ReportMetric(float64(b.N*200)/b.Elapsed().Seconds(), "spans/s")
}

func BenchmarkHTTPHandler_Protobuf(b *testing.B) {
	handler := NewHTTPHandler(ReceiverOptions{
		Consumer: discardConsumer{},
		Logger:   slog.New(slog.DiscardHandler),
	})
	body, err := proto.Marshal(&coltracev1.ExportTraceServiceRequest{ResourceSpans: benchPayload(200)})
	if err != nil {
		b.Fatalf("marshal: %v", err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := httptest.NewRequest(http.MethodPost, "/v1/traces", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/x-protobuf")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			b.Fatalf("status %d", w.Code)
		}
	}
}

// BenchmarkDecodeLogs is the log side of the receive path, with bodies shaped
// like real ones: most carry a timestamp or a key=value pair, so they reach the
// redaction patterns rather than skipping them.
func BenchmarkDecodeLogs(b *testing.B) {
	bodies := []string{
		"GET /api/orders/8812 200 12ms",
		"2026-12-02T06:48:29Z INFO order=8812 user=4410 status=paid amount=129.90",
		"prisma:error Error in PostgreSQL connection: Error { kind: Io, cause: Some(Os { code: 111 }) }",
		"cache miss for key orders:8812, loading from database",
	}
	records := make([]*logsv1.LogRecord, 200)
	for i := range records {
		records[i] = &logsv1.LogRecord{Body: stringValue(bodies[i%len(bodies)])}
	}
	payload := resourceLogs(records...)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := DecodeLogs(payload); len(got) != 200 {
			b.Fatalf("decoded %d records", len(got))
		}
	}
	b.ReportMetric(float64(b.N*200)/b.Elapsed().Seconds(), "records/s")
}
