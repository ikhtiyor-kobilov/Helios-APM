package api_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

func TestLogRootCause_FollowsTheTraceToTheDeepestFailure(t *testing.T) {
	traceID := "0123456789abcdef0123456789abcdef"
	id, _ := model.ParseTraceID(traceID)
	store := &fakeStore{trace: model.Trace{
		TraceSummary: model.TraceSummary{TraceID: id},
		Spans: []model.TraceSpan{
			{SpanID: model.SpanID{1}, Service: "checkout", Operation: "POST /pay", Status: "error", Start: now},
			{
				SpanID: model.SpanID{2}, ParentSpanID: model.SpanID{1}, Service: "payments", Operation: "charge",
				Status: "error", Start: now.Add(time.Millisecond),
				Attributes: map[string]string{
					"exception.type":       "CardDeclined",
					"exception.message":    "insufficient funds",
					"exception.stacktrace": "Error: x\n    at charge (/app/src/charge.js:41:7)",
				},
			},
		},
	}}
	logs := &fakeLogs{volume: model.LogVolume{Points: []model.LogVolumePoint{{Timestamp: now, Total: 3}}}}

	srv, err := api.NewServer(api.Options{
		Store: store, Logs: logs, Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := post(t, srv, "/api/v1/logs/root-cause", `{"service":"checkout","trace_id":"`+traceID+`",
		"span_id":"0100000000000000","pattern_hash":"42","body":"payment failed","timestamp":"`+now.Format(time.RFC3339)+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var got struct {
		Verdict struct{ Kind, Service, Operation, Message, Confidence string }
		Code    *struct {
			File string
			Line int
			App  bool
		}
		Chain []struct{ Service string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Verdict.Kind != "span" || got.Verdict.Service != "payments" || got.Verdict.Confidence != "high" {
		t.Fatalf("verdict = %+v", got.Verdict)
	}
	if got.Verdict.Message != "CardDeclined: insufficient funds" {
		t.Fatalf("message = %q", got.Verdict.Message)
	}
	if len(got.Chain) != 2 || got.Chain[1].Service != "payments" {
		t.Fatalf("chain = %+v", got.Chain)
	}
	if got.Code == nil || got.Code.File != "/app/src/charge.js" || got.Code.Line != 41 {
		t.Fatalf("code = %+v", got.Code)
	}
}

func TestLogRootCause_RequiresAService(t *testing.T) {
	srv := newSignalServer(t, &fakeLogs{}, nil)
	if rec := post(t, srv, "/api/v1/logs/root-cause", `{"body":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestPyroscopeIngest_ReadsFoldedStacksAsCPUTime(t *testing.T) {
	writer := &fakeProfileWriter{}
	srv := newAnalysisServer(t, nil, writer, nil)

	rec := post(t, srv, "/api/v1/ingest/pyroscope/ingest?name=web.cpu%7Benv%3Dprod%7D&format=folded&sampleRate=100",
		"main;handle 2\nmain;idle 1\n")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(writer.samples) != 2 {
		t.Fatalf("samples = %d", len(writer.samples))
	}
	first := writer.samples[0]
	if first.ServiceName != "web" || first.DeploymentEnv != "prod" || first.ProfileType != "cpu" ||
		first.SampleType != "cpu" || first.SampleUnit != "nanoseconds" || first.Value != 2*int64(10*time.Millisecond) {
		t.Fatalf("sample = %+v", first)
	}
}

func TestPyroscopeIngest_RequiresAName(t *testing.T) {
	srv := newAnalysisServer(t, nil, &fakeProfileWriter{}, nil)
	if rec := post(t, srv, "/api/v1/ingest/pyroscope/ingest?format=folded", "a 1\n"); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}
