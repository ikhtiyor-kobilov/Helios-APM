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
// request wrote to its own log. Shaped as production sent it: billing-api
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

// A line that names a network code says it in words, with only the address
// the line itself recorded. Production: billing-web answered 503 and logged
// "[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED".
func TestQueries_ALogLineWithANetworkCodeIsSaidInWords(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	failed := serverSpanAt(service, at, trace, 1, 5_000_000, model.StatusError)
	failed.HTTPStatusCode = 503
	writeSpans(t, client, []model.Span{failed})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{{
		Timestamp: at.Add(time.Millisecond), ObservedTimestamp: at.Add(time.Millisecond), TraceID: trace, SpanID: failed.SpanID,
		SeverityNumber: model.SeverityError, ServiceName: service, DeploymentEnv: "itest",
		Body: "[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED 10.0.3.9:4000",
	}}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	classes, err := chstore.NewQueries(client).Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(classes) != 1 || classes[0].Advice != "connection_refused" {
		t.Fatalf("classes = %+v, want one connection_refused row", classes)
	}
	plain := classes[0].Plain
	if plain == nil || plain.Key != "say.failure.refused" || plain.Args["target"] != "10.0.3.9:4000" {
		t.Fatalf("plain = %+v, want the refused sentence with the logged address", plain)
	}
	// The incident pages read issues: the same line, the same sentence.
	issues, err := chstore.NewQueries(client).Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 || issues[0].Plain == nil || issues[0].Plain.Key != "say.failure.refused" {
		t.Fatalf("issues = %+v, want the refused sentence", issues)
	}
}

// An exception raised with no message, whose span status is only its name
// ("ConnectTimeout: ", as Python's OpenTelemetry writes it), has no message.
func TestQueries_AnIssueWhoseMessageIsItsTypeHasNone(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	call := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	call.Kind = model.KindClient
	call.Name = "GET"
	call.StatusMessage = "ConnectTimeout: "
	call.Events = []model.Event{{Timestamp: at, Name: "exception", Attributes: map[string]string{
		"exception.type": "httpx.ConnectTimeout", "exception.message": "",
	}}}
	writeSpans(t, client, []model.Span{call})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	issues, err := chstore.NewQueries(client).Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 || issues[0].Exception != "httpx.ConnectTimeout" || issues[0].Message != "" || issues[0].SampleMessage != "" {
		t.Fatalf("issues = %+v, want the type and no message", issues)
	}
}

// An issue is read by its real message and in words, not by its shape with
// `?` for every number: the incident pages showed "connect ECONNREFUSED ?.?.?.?:?".
func TestQueries_AnIssueSaysItsRealMessageInWords(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	call := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	call.Kind = model.KindClient
	call.Name = "GET"
	call.NetPeerName = "api"
	call.StatusMessage = "connect ECONNREFUSED 10.0.3.9:4000"
	writeSpans(t, client, []model.Span{call})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	issues, err := chstore.NewQueries(client).Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("issues = %+v, want one", issues)
	}
	issue := issues[0]
	if issue.SampleMessage != "connect ECONNREFUSED 10.0.3.9:4000" {
		t.Fatalf("sample message = %q (shape %q), want the real one", issue.SampleMessage, issue.Message)
	}
	if issue.Plain == nil || issue.Plain.Key != "say.failure.refused.at" || issue.Plain.Args["target"] != "api" || issue.Plain.Args["address"] != "10.0.3.9:4000" {
		t.Fatalf("plain = %+v, want api (10.0.3.9:4000) refused", issue.Plain)
	}
}

// The trace's span panel says what the errors page says about the same span:
// its request's log line, in words when it names a network code, and with no
// line, why there is none.
func TestQueries_ATraceSpanWithNoMessageShowsTheRequestsOwnLogLine(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	logged := uniqueTraceID(t)
	failed := serverSpanAt(service, at, logged, 1, 5_000_000, model.StatusError)
	failed.HTTPStatusCode = 503
	quiet := uniqueTraceID(t)
	unlogged := serverSpanAt(service, at, quiet, 2, 5_000_000, model.StatusError)
	unlogged.HTTPStatusCode = 503
	writeSpans(t, client, []model.Span{failed, unlogged})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{{
		Timestamp: at.Add(time.Millisecond), ObservedTimestamp: at.Add(time.Millisecond), TraceID: logged, SpanID: failed.SpanID,
		SeverityNumber: model.SeverityError, ServiceName: service, DeploymentEnv: "itest",
		Body: "[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED 10.0.3.9:4000",
	}}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	queries := chstore.NewQueries(client)
	trace, err := queries.Trace(ctx, logged)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if len(trace.Spans) != 1 || trace.Spans[0].Failure == nil {
		t.Fatalf("spans = %+v, want one failed span", trace.Spans)
	}
	failure := trace.Spans[0].Failure
	if failure.LogMessage != "[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED 10.0.3.9:4000" || failure.Logs != "" {
		t.Fatalf("failure = %+v, want the span's ERROR line", failure)
	}
	if failure.Plain == nil || failure.Plain.Key != "say.failure.refused" || failure.Plain.Args["target"] != "10.0.3.9:4000" {
		t.Fatalf("plain = %+v, want the refused sentence with the logged address", failure.Plain)
	}

	other, err := queries.Trace(ctx, quiet)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if len(other.Spans) != 1 || other.Spans[0].Failure == nil || other.Spans[0].Failure.LogMessage != "" || other.Spans[0].Failure.Logs != model.FailureLogsNoError {
		t.Fatalf("failure = %+v, want no line and logs %q", other.Spans[0].Failure, model.FailureLogsNoError)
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
		// The untraced line is an error of its own too, a logged one: it is
		// not this span's, nothing ties them.
		var spans, logged int
		for _, class := range classes {
			if class.Source == chstore.SourceLog {
				logged++
				continue
			}
			spans++
			if class.Logs != want || class.LogMessage != "" {
				t.Errorf("%s: class = %+v, want logs %q", service, class, want)
			}
		}
		wantLogged := 0
		if service == untraced {
			wantLogged = 1
		}
		if spans != 1 || logged != wantLogged {
			t.Errorf("%s: classes = %+v, want 1 span row and %d logged", service, classes, wantLogged)
		}
	}
}

// An ERROR line with no failed span behind it is an error of its own, like
// a classic APM's logged errors: one in a request that answered 200, one with no
// trace at all. The failed span's own line stays that span's.
func TestQueries_AnErrorOnlyALogSaidIsListed(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".logs DELETE WHERE service_name = ?", service)
	})

	at := bucketStart()
	okTrace, failedTrace := uniqueTraceID(t), uniqueTraceID(t)
	failedTrace[0] ^= 0xff
	ok := serverSpanAt(service, at, okTrace, 1, 5_000_000, model.StatusOK)
	failed := serverSpanAt(service, at, failedTrace, 2, 5_000_000, model.StatusError)
	failed.HTTPStatusCode = 502
	writeSpans(t, client, []model.Span{ok, failed})

	line := func(trace model.TraceID, span model.SpanID, body string) model.LogRecord {
		return model.LogRecord{
			Timestamp: at.Add(time.Millisecond), ObservedTimestamp: at.Add(time.Millisecond), TraceID: trace, SpanID: span,
			SeverityNumber: model.SeverityError, ServiceName: service, DeploymentEnv: "itest", ScopeName: "billing", Body: body,
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{
		line(okTrace, ok.SpanID, "charge 8412 declined by bank"),
		line(model.TraceID{}, model.SpanID{}, "charge 8413 declined by bank"),
		line(failedTrace, failed.SpanID, "upstream answered 502"),
	}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	classes, err := chstore.NewQueries(client).Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	var logged, spans []model.ErrorClass
	for _, class := range classes {
		if class.Source == chstore.SourceLog {
			logged = append(logged, class)
		} else {
			spans = append(spans, class)
		}
	}
	if len(spans) != 1 || spans[0].LogMessage != "upstream answered 502" {
		t.Fatalf("span rows = %+v, want the 502 with its own line", spans)
	}
	if len(logged) != 1 || logged[0].Occurrences != 2 || logged[0].Operation != "billing" || logged[0].SampleMessage == "" {
		t.Fatalf("logged rows = %+v, want one row of the two declined lines, by logger billing", logged)
	}
}

// The Exceptions view: one row per type and service over every endpoint, a
// status-only failure by its status, a logged error by its logger.
func TestQueries_ExceptionsGroupByTypeAndService(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".logs DELETE WHERE service_name = ?", service)
	})

	at := bucketStart()
	thrown := func(span byte, name string) model.Span {
		s := serverSpanAt(service, at, uniqueTraceID(t), span, 5_000_000, model.StatusError)
		s.Name = name
		s.Events = []model.Event{{Timestamp: at, Name: "exception", Attributes: map[string]string{
			"exception.type": "TimeoutError", "exception.message": "deadline exceeded",
		}}}
		return s
	}
	status := serverSpanAt(service, at, uniqueTraceID(t), 3, 5_000_000, model.StatusError)
	status.HTTPStatusCode = 503
	// A rule said this one is not an error: still listed, counted as ignored.
	ignored := thrown(4, "GET /c")
	ignored.StatusCode = model.StatusUnset
	ignored.Attributes = map[string]string{model.ErrorRuleAttribute: "7"}
	writeSpans(t, client, []model.Span{thrown(1, "GET /a"), thrown(2, "GET /b"), status, ignored})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{{
		Timestamp: at, ObservedTimestamp: at, SeverityNumber: model.SeverityError,
		ServiceName: service, DeploymentEnv: "itest", ScopeName: "billing", Body: "charge declined",
	}}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	groups, err := chstore.NewQueries(client).Exceptions(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Exceptions: %v", err)
	}
	byKey := map[string]model.ExceptionGroup{}
	for _, group := range groups {
		byKey[group.Type+"|"+group.Logger] = group
	}
	if g := byKey["TimeoutError|"]; g.Occurrences != 3 || g.Ignored != 1 || g.Operations != 3 || g.SampleMessage != "deadline exceeded" {
		t.Errorf("TimeoutError = %+v, want 3 over 3 endpoints, 1 of them ignored by a rule", g)
	}
	if g := byKey["HTTP 503|"]; g.Occurrences != 1 {
		t.Errorf("HTTP 503 = %+v, want 1", g)
	}
	if g := byKey["|billing"]; g.Occurrences != 1 || g.Source != chstore.SourceLog {
		t.Errorf("billing = %+v, want the logged line", g)
	}
	if len(groups) != 3 {
		t.Errorf("groups = %+v, want 3", groups)
	}
}
