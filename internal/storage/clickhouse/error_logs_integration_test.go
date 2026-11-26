//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// A failure with no exception and no message is shown with the line the
// request wrote to its own log. Shaped as production sent it: runbook-api
// answered 502 with nothing on the span, and logged why.
func TestQueries_AFailureWithNoMessageShowsTheRequestsOwnLogLine(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	// A trailing zero byte is where FixedString and String part ways.
	trace[15] = 0
	failed := serverSpanAt(service, at, trace, 1, 5_000_000, model.StatusError)
	failed.HTTPStatusCode = 502
	writeSpans(t, client, []model.Span{failed})

	line := func(span model.SpanID, offset time.Duration, severity model.Severity, body string) model.LogRecord {
		return model.LogRecord{
			Timestamp: at.Add(offset), ObservedTimestamp: at.Add(offset), TraceID: trace, SpanID: span,
			SeverityNumber: severity, ServiceName: service, DeploymentEnv: "itest", Body: body,
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{
		line(failed.SpanID, time.Millisecond, model.SeverityInfo, "GET /probe started"),
		line(failed.SpanID, 2*time.Millisecond, model.SeverityError, "upstream 203.0.113.50 answered 502 after 10012 ms"),
		line(failed.SpanID, 3*time.Millisecond, model.SeverityError, "request failed"),
	}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	queries := chstore.NewQueries(client)
	classes, err := queries.Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(classes) != 1 || classes[0].LogMessage != "upstream 203.0.113.50 answered 502 after 10012 ms" || classes[0].Logs != "" {
		t.Fatalf("classes = %+v, want the span's first ERROR line", classes)
	}
	issues, err := queries.Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 || issues[0].LogMessage != "upstream 203.0.113.50 answered 502 after 10012 ms" {
		t.Fatalf("issues = %+v, want the same line", issues)
	}
}

// With no line to show, the row says why: no logs at all, or logs that carry
// no trace id. Each has its own fix.
func TestQueries_AFailureWithNoLogLineSaysWhy(t *testing.T) {
	client := connect(t)
	silent, untraced := uniqueService(t)+"_silent", uniqueService(t)+"_untraced"
	cleanup(t, client, silent)
	cleanup(t, client, untraced)

	at := bucketStart()
	writeSpans(t, client, []model.Span{
		serverSpanAt(silent, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError),
		serverSpanAt(untraced, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{{
		Timestamp: at, ObservedTimestamp: at, SeverityNumber: model.SeverityError,
		ServiceName: untraced, DeploymentEnv: "itest", Body: "something failed",
	}}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	queries := chstore.NewQueries(client)
	for service, want := range map[string]model.FailureLogs{silent: model.FailureLogsNone, untraced: model.FailureLogsUntraced} {
		classes, err := queries.Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
		if err != nil {
			t.Fatalf("Errors: %v", err)
		}
		if len(classes) != 1 || classes[0].Logs != want || classes[0].LogMessage != "" {
			t.Errorf("%s: classes = %+v, want logs %q", service, classes, want)
		}
	}
}
