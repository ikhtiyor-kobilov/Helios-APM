//go:build integration

package clickhouse_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// dbCallAt is a client span from service to a PostgreSQL called orders.
func dbCallAt(service string, ts time.Time, trace model.TraceID, span byte, dur uint64, status model.StatusCode, statement string) model.Span {
	s := serverSpanAt(service, ts, trace, span, dur, status)
	s.Name = "SELECT orders"
	s.Kind = model.KindClient
	s.HTTPMethod, s.HTTPRoute = "", ""
	s.DBSystem = "postgresql"
	s.DBName = "orders"
	s.DBStatement = statement
	return s
}

// A slow or failing database call on the timeline has to say which statement
// it was. "orders was slow" sends somebody to pg_stat_statements to guess;
// the statement, with its literals collapsed, is the answer itself.
func TestQueries_FailureEventsCarryTheStatementShape(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	writeSpans(t, client, []model.Span{
		dbCallAt(service, at, uniqueTraceID(t), 1, 2_000_000_000, model.StatusOK,
			"SELECT * FROM orders WHERE customer_id = 8412 AND status = 'open'"),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	events, err := chstore.NewQueries(client).FailureEvents(ctx, model.SignalFilter{
		Range: testRange(at), Service: service, SlowThresholdNS: 1_000_000_000,
	})
	if err != nil {
		t.Fatalf("FailureEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want the one slow call", len(events))
	}
	want := "SELECT * FROM orders WHERE customer_id = ? AND status = ?"
	if got := events[0].Attributes["db.statement"]; got != want {
		t.Fatalf("db.statement = %q, want %q", got, want)
	}
}

// The investigation joins events to the topology by name, and the map names a
// database by peer.service, then by its engine — never by db.name. An event
// named after db.name was a component the graph had never heard of, so a
// failing database could not be reached from the service that called it.
// The fingerprint keeps the name it always had, or every database issue
// would change identity.
func TestQueries_FailureEventsNameADatabaseAsTheMapDoes(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	failed := dbCallAt(service, at, uniqueTraceID(t), 1, 2_000_000, model.StatusError, "SELECT 1")
	failed.StatusMessage = "relation does not exist"
	writeSpans(t, client, []model.Span{failed})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	events, err := chstore.NewQueries(client).FailureEvents(ctx, model.SignalFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("FailureEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if got := events[0].Dependency; got != "postgresql" {
		t.Errorf("dependency = %q, want the map's name postgresql", got)
	}
	want := causal.Fingerprint(causal.FingerprintInput{
		Service: service, Message: "relation does not exist", Dependency: "orders",
	})
	if events[0].Fingerprint != want {
		t.Errorf("fingerprint = %s, want %s: the issue's identity must not move", events[0].Fingerprint, want)
	}
}

// An ORM writes statements of several kilobytes, and every sampled event
// carries one: the timeline keeps enough of it to recognise, not all of it.
func TestQueries_FailureEventsBoundTheStatement(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	long := "SELECT " + strings.Repeat("orders.a_rather_long_column_name, ", 200) + "1 FROM orders"
	writeSpans(t, client, []model.Span{
		dbCallAt(service, at, uniqueTraceID(t), 1, 2_000_000_000, model.StatusOK, long),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	events, err := chstore.NewQueries(client).FailureEvents(ctx, model.SignalFilter{
		Range: testRange(at), Service: service, SlowThresholdNS: 1_000_000_000,
	})
	if err != nil {
		t.Fatalf("FailureEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	got := events[0].Attributes["db.statement"]
	if !strings.HasPrefix(got, "SELECT orders.a_rather_long_column_name") || len(got) > 1024 {
		t.Fatalf("db.statement is %d bytes, want a prefix of at most 1024", len(got))
	}
}

// Each statement is read twice — in the window and in the baseline before it —
// so the engine can judge it against itself rather than against a constant.
func TestQueries_StatementShiftsCompareTheWindowWithItsBaseline(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	const lookup = "SELECT * FROM orders WHERE customer_id = 1"
	var spans []model.Span
	for i := 0; i < 10; i++ {
		spans = append(spans, dbCallAt(service, at.Add(-30*time.Minute+time.Duration(i)*time.Second),
			uniqueTraceID(t), byte(i), 5_000_000, model.StatusOK, lookup))
	}
	// Retired before the window: nothing to say about it now.
	spans = append(spans, dbCallAt(service, at.Add(-30*time.Minute), uniqueTraceID(t), 50, 5_000_000,
		model.StatusOK, "DELETE FROM carts WHERE id = 3"))
	traces := []model.TraceID{uniqueTraceID(t), uniqueTraceID(t)}
	for i := 0; i < 10; i++ {
		status := model.StatusOK
		if i == 9 {
			status = model.StatusError
		}
		spans = append(spans, dbCallAt(service, at.Add(time.Duration(i)*time.Second),
			traces[i%2], byte(100+i), 400_000_000, status, lookup))
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	window := testRange(at)
	shifts, err := chstore.NewQueries(client).StatementShifts(ctx, model.StatementFilter{
		Range:      window,
		Baseline:   model.TimeRange{From: window.From.Add(-time.Hour), To: window.From},
		Services:   []string{service},
		SlowFactor: 3,
	})
	if err != nil {
		t.Fatalf("StatementShifts: %v", err)
	}
	if len(shifts) != 1 {
		t.Fatalf("shifts = %+v, want the one statement made in the window", shifts)
	}
	s := shifts[0]
	want := model.StatementShift{
		Service: service, Dependency: "postgresql", DBSystem: "postgresql",
		Statement: "SELECT * FROM orders WHERE customer_id = ?",
		Calls:     10, Errors: 1, Traces: 2, P95NS: 400_000_000,
		BaselineCalls: 10, BaselineTraces: 10, BaselineP95NS: 5_000_000,
		// 400ms against a 5ms baseline median is past ten times: every call
		// that succeeded is stalled, the failed one counts only as a failure.
		Stalled: 9,
	}
	got := s
	got.FirstAt, got.FirstSlowAt, got.SampleTrace = time.Time{}, time.Time{}, ""
	if got != want {
		t.Fatalf("shift =\n%+v\nwant\n%+v", got, want)
	}
	if !s.FirstAt.Equal(at) || !s.FirstSlowAt.Equal(at) {
		t.Errorf("first %v, first slow %v, want both %v", s.FirstAt, s.FirstSlowAt, at)
	}
	if s.SampleTrace == "" {
		t.Error("no sample trace to open")
	}
}

// sdkFailure is a failed server span the way an OpenTelemetry SDK writes one:
// the exception as a span event (span.recordException), not as attributes.
// The stack is a real Flask one from the bugshop, cut down.
func sdkFailure(service string, ts time.Time, trace model.TraceID, span byte) model.Span {
	s := serverSpanAt(service, ts, trace, span, 5_000_000, model.StatusError)
	s.StatusMessage = "ResponseError: WRONGTYPE Operation against a key holding the wrong kind of value"
	s.Events = []model.Event{{
		Timestamp: ts,
		Name:      "exception",
		Attributes: map[string]string{
			"exception.type":    "redis.exceptions.ResponseError",
			"exception.message": "WRONGTYPE Operation against a key holding the wrong kind of value",
			"exception.stacktrace": `Traceback (most recent call last):
  File "/usr/local/lib/python3.12/site-packages/flask/app.py", line 902, in dispatch_request
    return self.ensure_sync(self.view_functions[rule.endpoint])(**view_args)
  File "/app/app.py", line 48, in product
    cached = cache.hgetall(f"product:{pid}")
  File "/usr/local/lib/python3.12/site-packages/redis/commands/core.py", line 4978, in hgetall
    return self.execute_command("HGETALL", name, keys=[name])
  File "/usr/local/lib/python3.12/site-packages/redis/connection.py", line 616, in read_response
    raise response
redis.exceptions.ResponseError: WRONGTYPE Operation against a key holding the wrong kind of value
`,
		},
	}}
	return s
}

// The issue behind an RCA has to name the line the code failed on. SDKs put
// the exception on an event, and reading only span attributes left every
// bugshop issue with no exception type, no stack and the route as its
// "location".
func TestQueries_IssuesReadTheExceptionEvent(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	writeSpans(t, client, []model.Span{sdkFailure(service, at, uniqueTraceID(t), 1)})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	issues, err := chstore.NewQueries(client).Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("issues = %d, want 1", len(issues))
	}
	got := issues[0]
	if got.Exception != "redis.exceptions.ResponseError" {
		t.Errorf("exception = %q, want the event's type", got.Exception)
	}
	if got.Location != "app.py:48 · product" || got.File != "/app/app.py" || got.Line != 48 || got.InLibrary {
		t.Errorf("place = %q %q:%d library=%v, want app.py:48 · product, the application's own frame",
			got.Location, got.File, got.Line, got.InLibrary)
	}
}

// An issue with no stack and no code attributes has no code position. The
// route is where the request went, and showing it as the place the code failed
// sends somebody to the wrong file.
func TestQueries_IssuesWithoutAStackHaveNoLocation(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	s := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	s.StatusMessage = "upstream returned 502"
	writeSpans(t, client, []model.Span{s})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	issues, err := chstore.NewQueries(client).Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("issues = %d, want 1", len(issues))
	}
	if issues[0].Location != "" || issues[0].Endpoint != "/probe" {
		t.Errorf("location = %q endpoint = %q, want no location and the route as the endpoint", issues[0].Location, issues[0].Endpoint)
	}
}

// The trace waterfall, the replay and the log root cause read a span's
// exception from its attributes, so the trace query folds the event in.
func TestQueries_TraceSpansCarryTheExceptionEvent(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	failed := sdkFailure(service, at, trace, 1)
	failed.Attributes = map[string]string{"exception.type": "set.by.hand"}
	writeSpans(t, client, []model.Span{failed})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	got, err := chstore.NewQueries(client).Trace(ctx, trace)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if len(got.Spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(got.Spans))
	}
	attrs := got.Spans[0].Attributes
	if !strings.Contains(attrs["exception.stacktrace"], `File "/app/app.py", line 48, in product`) {
		t.Errorf("stacktrace = %q, want the event's stack", attrs["exception.stacktrace"])
	}
	if attrs["exception.type"] != "set.by.hand" {
		t.Errorf("exception.type = %q, want the span's own attribute to win", attrs["exception.type"])
	}
}

// A failed span in a trace opens the problem card the errors page has for it,
// so it must carry that row's key exactly as the errors query builds it, and
// the place the code failed the way the errors page names it.
func TestQueries_TraceFailureNamesItsErrorClass(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	failed := sdkFailure(service, at, trace, 1)
	failed.Name = "GET /product/8412"
	ok := serverSpanAt(service, at, trace, 2, 1_000_000, model.StatusOK)
	ok.ParentSpanID = failed.SpanID
	writeSpans(t, client, []model.Span{failed, ok})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)
	got, err := queries.Trace(ctx, trace)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	classes, err := queries.Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(classes) != 1 {
		t.Fatalf("error classes = %d, want 1", len(classes))
	}
	class := classes[0]

	var failure *model.SpanFailure
	for _, span := range got.Spans {
		switch span.SpanID {
		case failed.SpanID:
			failure = span.Failure
		case ok.SpanID:
			if span.Failure != nil {
				t.Errorf("a span that did not fail has a failure: %+v", span.Failure)
			}
		}
	}
	if failure == nil {
		t.Fatal("the failed span has no failure")
	}
	want := model.ProblemKey{Operation: class.Operation, Type: class.Type, Message: class.Message}
	if failure.Problem != want {
		t.Errorf("problem = %+v, want the errors row's key %+v", failure.Problem, want)
	}
	if failure.Problem.Operation != "GET /product/{id}" {
		t.Errorf("operation = %q, want the name the errors page groups by", failure.Problem.Operation)
	}
	if failure.Type != "redis.exceptions.ResponseError" || failure.Location != "app.py:48 · product" ||
		failure.File != "/app/app.py" || failure.Line != 48 || failure.InLibrary {
		t.Errorf("failure = %+v, want the exception's type and the application's own frame", failure)
	}
}

// A refused connection reads as a sentence on the errors page and in the
// trace alike, naming the side called as it was recorded: its name is in the
// net_peer_name column, not in the span's attributes.
func TestQueries_ARefusedConnectionIsSaidTheSameOnBothPages(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	call := serverSpanAt(service, at, trace, 1, 2_000_000, model.StatusError)
	call.Name, call.Kind, call.HTTPRoute = "GET", model.KindClient, ""
	call.NetPeerName = "api"
	call.Attributes = map[string]string{"server.port": "4000", "url.path": "/api/health/report"}
	call.Events = []model.Event{{Timestamp: at, Name: "exception", Attributes: map[string]string{
		"exception.type":    "ECONNREFUSED",
		"exception.message": "connect ECONNREFUSED 10.0.3.9:4000",
	}}}
	writeSpans(t, client, []model.Span{call})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)
	classes, err := queries.Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil || len(classes) != 1 {
		t.Fatalf("Errors: %v, %d rows", err, len(classes))
	}
	got, err := queries.Trace(ctx, trace)
	if err != nil || len(got.Spans) != 1 || got.Spans[0].Failure == nil {
		t.Fatalf("Trace: %v, %+v", err, got.Spans)
	}

	want := model.Say("say.failure.refused.at", "target", "api:4000", "address", "10.0.3.9:4000")
	if !reflect.DeepEqual(classes[0].Plain, want) {
		t.Errorf("errors page plain = %+v, want %+v", classes[0].Plain, want)
	}
	if !reflect.DeepEqual(got.Spans[0].Failure.Plain, want) {
		t.Errorf("trace plain = %+v, want %+v", got.Spans[0].Failure.Plain, want)
	}
}

// A WRONGTYPE leaves the write that caused it to be found: the cache writes
// of the service, under the request that made each one, with the type each
// command stores.
func TestQueries_CacheWritersNameTheRequestAndTheType(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	checkout := serverSpanAt(service, at, trace, 1, 5_000_000, model.StatusOK)
	checkout.Name, checkout.HTTPMethod, checkout.HTTPRoute = "POST /checkout", "POST", "/checkout"
	set := serverSpanAt(service, at, trace, 2, 1_000_000, model.StatusOK)
	set.Name, set.Kind, set.HTTPMethod, set.HTTPRoute = "SET", model.KindClient, "", ""
	set.DBSystem = "redis"
	set.ParentSpanID = checkout.SpanID
	read := set
	read.SpanID[0], read.Name = 3, "GET"
	writeSpans(t, client, []model.Span{checkout, set, read})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	writers, err := chstore.NewQueries(client).CacheWriters(ctx, model.CacheWriterFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("CacheWriters: %v", err)
	}
	if len(writers) != 1 || writers[0].Command != "SET" || writers[0].Operation != "POST /checkout" ||
		writers[0].Type != "string" || writers[0].Calls != 1 {
		t.Fatalf("writers = %+v, want one SET string write under POST /checkout and no read", writers)
	}
}

// A Node fetch that timed out is recorded with type "23", DOMException's
// legacy code. The errors page and the issue name it as its stack does.
func TestQueries_ANumericExceptionCodeIsNamedFromItsStack(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	s := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	s.Kind, s.Name = model.KindClient, "GET"
	s.Events = []model.Event{{Timestamp: at, Name: "exception", Attributes: map[string]string{
		"exception.type":       "23",
		"exception.message":    "The operation was aborted due to timeout",
		"exception.stacktrace": "TimeoutError: The operation was aborted due to timeout\n    at new DOMException (node:internal/per_context/domexception:76:18)",
	}}}
	writeSpans(t, client, []model.Span{s})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)
	classes, err := queries.Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(classes) != 1 || classes[0].Type != "TimeoutError" {
		t.Fatalf("classes = %+v, want one TimeoutError", classes)
	}
	issues, err := queries.Issues(ctx, model.IssueFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 1 || issues[0].Exception != "TimeoutError" {
		t.Fatalf("issues = %+v, want one TimeoutError", issues)
	}
}

// Spans that failed with no exception, shaped as they arrived on production:
// a client that recorded only the 503 it got back and where it sent the
// request, and one whose instrumentation set error.type. The row says what
// each recorded, and calls neither an error in the code.
func TestQueries_AFailureWithNoExceptionSaysWhatTheSpanRecorded(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	at := bucketStart()
	answered := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	answered.Kind, answered.Name, answered.HTTPStatusCode = model.KindClient, "GET", 503
	answered.Attributes = map[string]string{
		"network.peer.address": "203.0.113.50", "server.port": "443", "url.path": "/api/health",
	}
	named := serverSpanAt(service, at, uniqueTraceID(t), 1, 5_000_000, model.StatusError)
	named.Kind, named.Name = model.KindClient, "POST"
	named.Attributes = map[string]string{"error.type": "java.net.SocketTimeoutException"}
	writeSpans(t, client, []model.Span{answered, named})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	classes, err := chstore.NewQueries(client).Errors(ctx, model.ErrorFilter{Range: testRange(at), Service: service})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	byOp := map[string]model.ErrorClass{}
	for _, class := range classes {
		byOp[class.Operation] = class
	}
	got := byOp["GET"]
	if got.Type != "" || len(got.HTTPStatuses) != 1 || got.HTTPStatuses[0] != 503 ||
		got.Target != "203.0.113.50:443/api/health" || got.Advice != "error_response" {
		t.Errorf("status-only row = %+v, want no type, 503, target 203.0.113.50:443/api/health, advice error_response", got)
	}
	got = byOp["POST"]
	if got.Type != "java.net.SocketTimeoutException" || got.Advice != "timeout" {
		t.Errorf("error.type row = %+v, want type java.net.SocketTimeoutException, advice timeout", got)
	}
}
