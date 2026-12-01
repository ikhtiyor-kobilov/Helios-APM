//go:build integration

package clickhouse_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// A span an error rule cleared is stored with an unset status and the rule's
// mark; the request grading reads its HTTP code too, and must take the mark
// over the code — and must not call its expected exception suspicious.
func TestQueries_ARequestAnErrorRuleClearedIsNotAFailure(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	cleanupRollups(t, client, service)

	at := bucketStart()
	failed := serverSpanAt(service, at, uniqueTraceID(t), 1, 10_000_000, model.StatusUnset)
	failed.HTTPStatusCode = 503

	cleared := serverSpanAt(service, at.Add(time.Second), uniqueTraceID(t), 1, 10_000_000, model.StatusUnset)
	cleared.HTTPStatusCode = 503
	cleared.Attributes = map[string]string{model.ErrorRuleAttribute: "1"}
	cleared.Events = []model.Event{{Timestamp: cleared.Timestamp, Name: "exception",
		Attributes: map[string]string{"exception.type": "UpstreamBusy"}}}
	writeSpans(t, client, []model.Span{failed, cleared})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	summary, err := chstore.NewQueries(client).RequestSummary(ctx, model.RequestFilter{
		Range: testRange(at), Services: []string{service},
	})
	if err != nil {
		t.Fatalf("RequestSummary: %v", err)
	}
	got := summary.Totals
	if got.Calls != 2 || got.Errors != 1 || got.Suspicious != 0 {
		t.Fatalf("calls %d, errors %d, suspicious %d; want 2, 1, 0", got.Calls, got.Errors, got.Suspicious)
	}
}

// A span stored before ingest redacted its status message keeps its secret in
// the store; every page that reads it back redacts it: the trace, the request
// list and the problems on the overview.
func TestQueries_ErrorTextStoredBeforeIngestRedactedIsRedactedOnRead(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	cleanupRollups(t, client, service)

	const secret = "hunter2xyz"
	at := bucketStart()
	trace := uniqueTraceID(t)
	failed := serverSpanAt(service, at, trace, 1, 10_000_000, model.StatusError)
	failed.HTTPStatusCode = 500
	failed.StatusMessage = "connect failed: postgres://app:" + secret + "@db:5432/app"
	failed.Attributes = map[string]string{"exception.message": failed.StatusMessage}
	writeSpans(t, client, []model.Span{failed})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)

	got, err := queries.Trace(ctx, trace)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if len(got.Spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(got.Spans))
	}
	span := got.Spans[0]
	for _, text := range []string{span.StatusMessage, span.Attributes["exception.message"]} {
		if strings.Contains(text, secret) || !strings.Contains(text, "db:5432") {
			t.Errorf("trace text %q: want the secret out and the rest kept", text)
		}
	}

	filter := model.RequestFilter{Range: testRange(at), Services: []string{service}}
	summary, err := queries.RequestSummary(ctx, filter)
	if err != nil {
		t.Fatalf("RequestSummary: %v", err)
	}
	if len(summary.Problems) != 1 || strings.Contains(summary.Problems[0].Message, secret) {
		t.Errorf("problems = %+v, want one, redacted", summary.Problems)
	}
	samples, err := queries.Requests(ctx, filter)
	if err != nil {
		t.Fatalf("Requests: %v", err)
	}
	if len(samples) != 1 || strings.Contains(samples[0].Message, secret) {
		t.Errorf("requests = %+v, want one, redacted", samples)
	}
}
