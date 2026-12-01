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

// A line that names a network code is said in words, as the failure card says
// it. Production: billing-web logged its call to api refused, with no trace.
func TestLogRootCause_SaysALinesNetworkCodeInWords(t *testing.T) {
	srv := newSignalServer(t, &fakeLogs{}, nil)
	rec := post(t, srv, "/api/v1/logs/root-cause", `{"service":"billing-web","pattern_hash":"42",
		"body":"[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED 10.0.3.9:4000","timestamp":"`+now.Format(time.RFC3339)+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var got struct {
		Verdict struct {
			Plain *model.Phrase
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Verdict.Plain == nil || got.Verdict.Plain.Key != "say.failure.refused" || got.Verdict.Plain.Args["target"] != "10.0.3.9:4000" {
		t.Fatalf("plain = %+v, want the refused sentence", got.Verdict.Plain)
	}
}

func TestLogRootCause_RequiresAService(t *testing.T) {
	srv := newSignalServer(t, &fakeLogs{}, nil)
	if rec := post(t, srv, "/api/v1/logs/root-cause", `{"body":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}
