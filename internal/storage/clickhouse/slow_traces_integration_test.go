//go:build integration

package clickhouse_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// The slow-methods panel's read: the slowest traces of a transaction, each
// with the spans a call graph needs, in two queries. And migration 020: a
// profiler-made span is in the trace but not an operation.
func TestQueries_SlowTracesComeWithTheirSpansAndInferredSpansAreNoOperation(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	var spans []model.Span
	var slowest model.TraceID
	for i, dur := range []uint64{100_000_000, 900_000_000, 300_000_000} {
		trace := uniqueTraceID(t)
		if i == 1 {
			slowest = trace
		}
		root := serverSpanAt(service, at.Add(time.Duration(i)*time.Second), trace, 1, dur, model.StatusOK)
		root.Name = "GET /orders"

		load := serverSpanAt(service, root.Timestamp.Add(time.Millisecond), trace, 2, dur*8/10, model.StatusOK)
		load.Kind, load.Name, load.ParentSpanID[0] = model.KindInternal, "OrderService#load", 1
		load.Attributes = map[string]string{"is_inferred": "true", "code.namespace": "com.example.OrderService",
			"unrelated": "not read"}
		load.Links = []model.Link{{TraceID: trace, SpanID: model.SpanID{3}}}

		query := serverSpanAt(service, root.Timestamp.Add(2*time.Millisecond), trace, 3, dur/10, model.StatusOK)
		query.Kind, query.Name, query.ParentSpanID[0] = model.KindClient, "SELECT orders", 1

		spans = append(spans, root, load, query)
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	traces, err := chstore.NewQueries(client).SlowTraces(ctx, model.TransactionDetailFilter{
		Range: testRange(at), Service: service, Name: "GET /orders", Environment: "itest", Sample: 2,
	})
	if err != nil {
		t.Fatalf("SlowTraces: %v", err)
	}
	if len(traces) != 2 || traces[0].TraceID != slowest {
		t.Fatalf("got %d traces, first %s; want 2, slowest first (%s)", len(traces), traces[0].TraceID, slowest)
	}
	if n := len(traces[0].Spans); n != 3 {
		t.Fatalf("slowest trace came with %d spans, want 3", n)
	}
	for _, s := range traces[0].Spans {
		if s.Operation != "OrderService#load" {
			continue
		}
		if s.Attributes["is_inferred"] != "true" || s.Attributes["code.namespace"] == "" {
			t.Errorf("call-graph attributes missing: %v", s.Attributes)
		}
		if _, read := s.Attributes["unrelated"]; read {
			t.Errorf("an attribute the call graph does not read was read: %v", s.Attributes)
		}
		if len(s.Links) != 1 {
			t.Errorf("links = %+v, want the adopted span", s.Links)
		}
	}

	var operations uint64
	if err := client.Conn.QueryRow(ctx, fmt.Sprintf(
		"SELECT countIf(span_name = 'OrderService#load') FROM %s.service_ops_1m WHERE service_name = ?",
		client.Database), service).Scan(&operations); err != nil {
		t.Fatal(err)
	}
	if operations != 0 {
		t.Errorf("the inferred span became an operation in %d rollup rows", operations)
	}
}
