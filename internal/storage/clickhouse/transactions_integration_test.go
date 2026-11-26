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

// A transaction's own page, read back from what the span writer stored: the
// series from the rollup, the flow and the failures from its traces. The
// shapes of these queries — a self-join on the parent span, a UNION of two
// kinds of hop — are the kind of SQL a unit test can bind but only ClickHouse
// can parse.
func TestQueries_ATransactionHasASeriesAFlowAndItsFailures(t *testing.T) {
	client := connect(t)
	entry := uniqueService(t)
	callee := entry + "_payments"
	cleanupRollups(t, client, entry)
	cleanupRollups(t, client, callee)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s.transactions_1m DELETE WHERE service = ?", client.Database), entry)
	})

	at := bucketStart()
	var spans []model.Span
	for i := 0; i < 3; i++ {
		trace := uniqueTraceID(t)
		root := serverSpanAt(entry, at.Add(time.Duration(i)*time.Second), trace, 1, 300_000_000, model.StatusOK)
		root.Name = "POST /checkout/42"

		call := serverSpanAt(entry, root.Timestamp.Add(time.Millisecond), trace, 2, 200_000_000, model.StatusOK)
		call.Kind, call.Name, call.ParentSpanID[0] = model.KindClient, "POST /charge", 1

		charge := serverSpanAt(callee, root.Timestamp.Add(2*time.Millisecond), trace, 3, 180_000_000, model.StatusOK)
		charge.Name, charge.ParentSpanID[0] = "POST /charge", 2
		if i == 0 {
			charge.StatusCode, charge.StatusMessage = model.StatusError, "card declined"
		}

		query := serverSpanAt(callee, root.Timestamp.Add(3*time.Millisecond), trace, 4, 20_000_000, model.StatusOK)
		query.Kind, query.Name, query.ParentSpanID[0] = model.KindClient, "SELECT ledger", 3
		query.DBSystem = "postgresql"

		spans = append(spans, root, call, charge, query)
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)
	window := testRange(at)
	name := "POST /checkout/{id}"

	series, err := queries.TransactionSeries(ctx, model.TransactionSeriesFilter{
		Range: window, Service: entry, Name: name, Environment: "itest", Step: time.Minute,
	})
	if err != nil {
		t.Fatalf("TransactionSeries: %v", err)
	}
	var calls uint64
	for _, point := range series.Points {
		calls += point.Calls
		if graded := point.Normal + point.Slow + point.VerySlow + point.Stalled + point.Failed; graded != point.Calls {
			t.Errorf("a bucket of %d calls graded %d of them", point.Calls, graded)
		}
	}
	if calls != 3 {
		t.Errorf("series counted %d calls, want 3", calls)
	}
	if series.Health == nil || series.Health.BaselineNs == 0 {
		t.Errorf("no baseline to draw the thresholds from: %+v", series.Health)
	}

	detail, err := queries.TransactionDetail(ctx, model.TransactionDetailFilter{
		Range: window, Service: entry, Name: name, Environment: "itest",
	})
	if err != nil {
		t.Fatalf("TransactionDetail: %v", err)
	}
	if detail.Sampled != 3 {
		t.Fatalf("sampled %d traces, want 3", detail.Sampled)
	}
	// The sample is the newest traces, not the window: the page says when
	// they started, or a breakdown of the last ten minutes reads as the day's.
	if detail.SampleFrom == nil || detail.SampleTo == nil ||
		!detail.SampleFrom.Equal(at) || !detail.SampleTo.Equal(at.Add(2*time.Second)) {
		t.Errorf("sample span = %v..%v, want %v..%v", detail.SampleFrom, detail.SampleTo, at, at.Add(2*time.Second))
	}

	hops := map[string]model.TransactionEdge{}
	for _, edge := range detail.Flow {
		hops[edge.From+">"+edge.To] = edge
	}
	if hop, ok := hops[entry+">"+callee]; !ok || hop.Backend || hop.Calls != 3 || hop.Errors != 1 {
		t.Errorf("service hop = %+v (present %v), want 3 calls and 1 failure", hop, ok)
	}
	if hop, ok := hops[callee+">postgresql"]; !ok || !hop.Backend || hop.PerTransaction != 1 {
		t.Errorf("backend hop = %+v (present %v), want one call per transaction", hop, ok)
	}

	if len(detail.Errors) != 1 || detail.Errors[0].Service != callee || detail.Errors[0].Occurrences != 1 {
		t.Errorf("errors = %+v, want the one declined card", detail.Errors)
	}

	one, err := queries.Transactions(ctx, model.TransactionFilter{Range: window, Service: entry, Name: name, Environment: "itest"})
	if err != nil {
		t.Fatalf("Transactions: %v", err)
	}
	if len(one) != 1 || one[0].Status == nil {
		t.Fatalf("one transaction = %+v", one)
	}
	// Three calls is under the traffic a verdict is given on.
	if one[0].Status.Level != model.TransactionUnknown {
		t.Errorf("level = %s, want unknown on three calls", one[0].Status.Level)
	}
}

// Next.js makes three parentless spans for one request: the server span that
// answered it, middleware as an internal span in a trace of its own, and a
// server span for a pass that handed the request on (next.bubble). Only the
// first is a transaction; the rollup used to list all three.
func TestQueries_OnlyAnEntryPointIsATransaction(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s.transactions_1m DELETE WHERE service = ?", client.Database), service)
	})

	at := bucketStart()
	served := serverSpanAt(service, at, uniqueTraceID(t), 1, 15_000_000, model.StatusOK)
	served.Name = "GET /api/health"

	middleware := serverSpanAt(service, at, uniqueTraceID(t), 1, 300_000, model.StatusOK)
	middleware.Kind, middleware.Name = model.KindInternal, "middleware GET"

	// Stored the way the collector stored it before it learned to demote one.
	bubbled := serverSpanAt(service, at, uniqueTraceID(t), 1, 2_000_000, model.StatusOK)
	bubbled.Name = "GET"
	bubbled.Attributes = map[string]string{"next.bubble": "true"}

	writeSpans(t, client, []model.Span{served, middleware, bubbled})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	got, err := chstore.NewQueries(client).Transactions(ctx, model.TransactionFilter{
		Range: testRange(at), Service: service, Environment: "itest",
	})
	if err != nil {
		t.Fatalf("Transactions: %v", err)
	}
	if len(got) != 1 || got[0].Name != "GET /api/health" || got[0].Calls != 1 {
		names := make([]string, 0, len(got))
		for _, tx := range got {
			names = append(names, fmt.Sprintf("%s (%d)", tx.Name, tx.Calls))
		}
		t.Errorf("transactions = %v, want only GET /api/health with 1 call", names)
	}
}

// An exclusion rule is a LIKE predicate built from a glob; only ClickHouse can
// say whether the escaping it writes means what the glob meant.
func TestQueries_ExcludedTransactionsAreLeftOutOfTheList(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s.transactions_1m DELETE WHERE service = ?", client.Database), service)
	})

	at := bucketStart()
	var spans []model.Span
	for i, name := range []string{"GET /api/health", "POST /checkout", "GET /internal/cache_stats"} {
		span := serverSpanAt(service, at.Add(time.Duration(i)*time.Second), uniqueTraceID(t), 1, 5_000_000, model.StatusOK)
		span.Name = name
		spans = append(spans, span)
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)
	got, err := queries.Transactions(ctx, model.TransactionFilter{
		Range: testRange(at), Service: service, Environment: "itest",
		Exclude: []model.TransactionRule{
			{Pattern: "GET /api/health"},
			// `_` is literal in a glob and a wildcard in LIKE.
			{Service: service, Pattern: "GET /internal/cache_*"},
			// Another service's rule leaves this one's transactions alone.
			{Service: service + "_other", Pattern: "POST *"},
		},
	})
	if err != nil {
		t.Fatalf("Transactions: %v", err)
	}
	if len(got) != 1 || got[0].Name != "POST /checkout" {
		names := make([]string, 0, len(got))
		for _, tx := range got {
			names = append(names, tx.Name)
		}
		t.Errorf("transactions = %v, want only POST /checkout", names)
	}

	one, err := queries.Transactions(ctx, model.TransactionFilter{
		Range: testRange(at), Service: service, Environment: "itest", Name: "GET /api/health",
		Exclude: []model.TransactionRule{{Pattern: "GET /api/health"}},
	})
	if err != nil {
		t.Fatalf("Transactions by name: %v", err)
	}
	if len(one) != 1 {
		t.Errorf("an excluded transaction asked for by name returned %d rows, want 1", len(one))
	}
}
