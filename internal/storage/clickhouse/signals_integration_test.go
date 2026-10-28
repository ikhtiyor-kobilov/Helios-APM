//go:build integration

package clickhouse_test

import (
	"context"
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
