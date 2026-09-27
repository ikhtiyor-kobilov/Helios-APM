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
