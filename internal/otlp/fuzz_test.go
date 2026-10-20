package otlp

import (
	"bytes"
	"compress/gzip"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

type discardLogs struct{}

func (discardLogs) Push([]model.LogRecord) error { return nil }

type discardMetrics struct{}

func (discardMetrics) Push([]model.MetricPoint) error { return nil }

// FuzzHTTPReceiver throws arbitrary bodies at every OTLP/HTTP endpoint, as
// protobuf and as JSON, plain and gzipped.
//
// The receiver is the one part of HELIOS that parses bytes from anybody who
// can reach port 4318. Whatever arrives, it must answer with a status an
// exporter knows what to do with — never panic, never a 5xx for a body that
// is merely wrong — and every span it accepts must carry the identity the
// rest of the pipeline keys on.
func FuzzHTTPReceiver(f *testing.F) {
	valid, err := proto.Marshal(buildRequest(basicSpan()))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid, uint8(0))
	f.Add(valid, uint8(4)) // gzipped protobuf
	f.Add([]byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"x"}]}]}]}`), uint8(1))
	f.Add([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"hi"}}]}]}]}`), uint8(3))
	f.Add([]byte(`{"resourceMetrics":[{"scopeMetrics":[{"metrics":[{"name":"m","gauge":{"dataPoints":[{"asDouble":1}]}}]}]}]}`), uint8(5))
	f.Add([]byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f}, uint8(0))
	f.Add([]byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"zz"}]}]}]}`), uint8(1))

	consumer := &captureConsumer{}
	handler := NewHTTPHandler(ReceiverOptions{
		Consumer: consumer, LogConsumer: discardLogs{}, MetricConsumer: discardMetrics{},
		Logger: slog.New(slog.DiscardHandler), MaxRequestBytes: 1 << 20,
	})
	paths := []string{"/v1/traces", "/v1/logs", "/v1/metrics"}

	f.Fuzz(func(t *testing.T, body []byte, mode uint8) {
		path := paths[int(mode/2)%len(paths)]
		contentType := "application/x-protobuf"
		if mode%2 == 1 {
			contentType = "application/json"
		}
		payload := body
		gzipped := mode&4 != 0 && mode%2 == 0
		if gzipped {
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write(body)
			_ = zw.Close()
			payload = buf.Bytes()
		}

		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
		req.Header.Set("Content-Type", contentType)
		if gzipped {
			req.Header.Set("Content-Encoding", "gzip")
		}
		rec := httptest.NewRecorder()
		before := consumer.count()
		handler.ServeHTTP(rec, req)

		switch rec.Code {
		case http.StatusOK, http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		default:
			t.Fatalf("%s %s: status %d for a malformed body; want 200/400/413/415", path, contentType, rec.Code)
		}

		consumer.mu.Lock()
		accepted := consumer.spans[before:]
		consumer.mu.Unlock()
		for _, span := range accepted {
			if span.TraceID.IsZero() || span.SpanID.IsZero() {
				t.Fatalf("accepted a span without a trace or span id: %+v", span)
			}
		}
	})
}
