//go:build integration

package clickhouse_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// cleanupRollups removes the rows a query test leaves behind, including the
// materialized-view targets the writer tests do not touch.
func cleanupRollups(t *testing.T, client *chstore.Client, service string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		for _, q := range []struct{ table, column string }{
			{"spans", "service_name"},
			{"service_ops_1m", "service_name"},
			{"service_edges_raw", "client_service"},
			{"service_edges_1m", "client_service"},
		} {
			_ = client.Conn.Exec(ctx, fmt.Sprintf("ALTER TABLE %s.%s DELETE WHERE %s = ?",
				client.Database, q.table, q.column), service)
		}
	})
}

// bucketStart is a stable minute boundary in the recent past, so a test's rows
// always land in a bucket the query window covers.
func bucketStart() time.Time {
	return time.Now().UTC().Add(-3 * time.Minute).Truncate(time.Minute)
}

func testRange(around time.Time) model.TimeRange {
	return model.TimeRange{From: around.Add(-5 * time.Minute), To: around.Add(10 * time.Minute)}
}

func writeSpans(t *testing.T, client *chstore.Client, spans []model.Span) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, spans); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}
}

func serverSpanAt(service string, ts time.Time, trace model.TraceID, span byte, dur uint64, status model.StatusCode) model.Span {
	s := model.Span{
		Timestamp:      ts,
		TraceID:        trace,
		ServiceName:    service,
		ServiceVersion: "v1.0.0",
		DeploymentEnv:  "itest",
		Name:           "GET /probe",
		Kind:           model.KindServer,
		DurationNS:     dur,
		StatusCode:     status,
		HTTPMethod:     "GET",
		HTTPRoute:      "/probe",
	}
	s.SpanID[0] = span
	return s
}

func TestQueries_ServicesRollUpWhatWasWritten(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	var spans []model.Span
	for i := 0; i < 10; i++ {
		status := model.StatusOK
		if i < 2 {
			status = model.StatusError
		}
		spans = append(spans, serverSpanAt(service, at.Add(time.Duration(i)*time.Second), trace, byte(i+1), uint64(i+1)*1_000_000, status))
	}
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	services, err := chstore.NewQueries(client).Services(ctx, model.ServiceFilter{Range: testRange(at)})
	if err != nil {
		t.Fatalf("Services: %v", err)
	}

	var got *model.ServiceSummary
	for i := range services {
		if services[i].Name == service {
			got = &services[i]
		}
	}
	if got == nil {
		t.Fatalf("service %q missing from %d results", service, len(services))
	}
	if got.Calls != 10 || got.Errors != 2 {
		t.Errorf("calls/errors = %d/%d, want 10/2", got.Calls, got.Errors)
	}
	if got.ErrorRate != 0.2 {
		t.Errorf("ErrorRate = %v, want 0.2", got.ErrorRate)
	}
	if got.Latency.P99 == 0 {
		t.Error("Latency.P99 = 0, want the merged t-digest value")
	}
	if len(got.Environments) != 1 || got.Environments[0] != "itest" {
		t.Errorf("Environments = %v", got.Environments)
	}
	if len(got.Versions) != 1 || got.Versions[0] != "v1.0.0" {
		t.Errorf("Versions = %v", got.Versions)
	}
}

func TestQueries_ServiceDetailCarriesOperationsAndDependencies(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	inbound := serverSpanAt(service, at, trace, 1, 20_000_000, model.StatusOK)
	outbound := inbound
	outbound.SpanID[0] = 2
	outbound.Kind = model.KindClient
	outbound.Name = "SELECT carts"
	writeSpans(t, client, []model.Span{inbound, outbound})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	edge := model.Edge{
		Timestamp:       at,
		ClientService:   service,
		ServerService:   "postgresql",
		ClientOperation: "SELECT carts",
		ServerOperation: "SELECT",
		ConnectionType:  "db",
		DeploymentEnv:   "itest",
		DurationNS:      4_000_000,
		TraceID:         trace,
	}
	if err := chstore.NewEdgeWriter(client).WriteEdges(ctx, []model.Edge{edge}); err != nil {
		t.Fatalf("WriteEdges: %v", err)
	}

	detail, err := chstore.NewQueries(client).Service(ctx, service, model.ServiceFilter{Range: testRange(at)})
	if err != nil {
		t.Fatalf("Service: %v", err)
	}

	kinds := map[string]bool{}
	for _, op := range detail.Operations {
		kinds[op.Kind] = true
	}
	if !kinds["server"] || !kinds["client"] {
		t.Errorf("operations = %+v, want both a server and a client operation", detail.Operations)
	}

	if len(detail.Downstreams) != 1 || detail.Downstreams[0].Service != "postgresql" {
		t.Errorf("Downstreams = %+v, want one edge to postgresql", detail.Downstreams)
	}
	if detail.Downstreams[0].ConnectionType != "db" {
		t.Errorf("ConnectionType = %q, want db", detail.Downstreams[0].ConnectionType)
	}
}

func TestQueries_ServiceIsNotFoundWhenItReportedNothing(t *testing.T) {
	client := connect(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err := chstore.NewQueries(client).Service(ctx, uniqueService(t), model.ServiceFilter{Range: testRange(bucketStart())})
	if !errors.Is(err, chstore.ErrNotFound) {
		t.Errorf("Service error = %v, want ErrNotFound", err)
	}
}

func TestQueries_TraceReturnsEverySpanOfTheTrace(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)

	root := serverSpanAt(service, at, trace, 1, 300_000_000, model.StatusOK)
	child := serverSpanAt(service, at.Add(10*time.Millisecond), trace, 2, 40_000_000, model.StatusError)
	child.ParentSpanID[0] = 1
	child.Kind = model.KindClient
	child.Name = "SELECT carts"
	child.DBSystem = "postgresql"
	child.DBStatement = "SELECT * FROM carts"
	writeSpans(t, client, []model.Span{root, child})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	got, err := chstore.NewQueries(client).Trace(ctx, trace)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}

	if got.TraceID != trace {
		t.Errorf("TraceID = %s, want %s", got.TraceID, trace)
	}
	if got.RootService != service {
		t.Errorf("RootService = %q, want %q", got.RootService, service)
	}
	if got.SpanCount != 2 || got.ErrorCount != 1 {
		t.Errorf("span/error count = %d/%d, want 2/1", got.SpanCount, got.ErrorCount)
	}
	if len(got.Spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(got.Spans))
	}

	var db *model.TraceSpan
	for i := range got.Spans {
		if got.Spans[i].DBSystem == "postgresql" {
			db = &got.Spans[i]
		}
	}
	if db == nil {
		t.Fatal("the database span did not come back")
	}
	if db.ParentSpanID != root.SpanID {
		t.Errorf("ParentSpanID = %s, want %s", db.ParentSpanID, root.SpanID)
	}
	if db.Status != "error" || db.DBStatement == "" {
		t.Errorf("db span = %+v", db)
	}
}

func TestQueries_TraceIsNotFoundForAnUnknownID(t *testing.T) {
	client := connect(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err := chstore.NewQueries(client).Trace(ctx, uniqueTraceID(t))
	if !errors.Is(err, chstore.ErrNotFound) {
		t.Errorf("Trace error = %v, want ErrNotFound", err)
	}
}

// A queue cuts a flow into two traces; the links join them again, from both
// ends: the consumer's span names the producer's, and the producer's trace
// finds the consumer that named it.
func TestQueries_SpanLinksJoinAProducerToItsConsumer(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	producerTrace := uniqueTraceID(t)
	consumerTrace := uniqueTraceID(t)

	producer := serverSpanAt(service, at, producerTrace, 1, 20_000_000, model.StatusOK)
	consumer := serverSpanAt(service, at.Add(2*time.Second), consumerTrace, 7, 50_000_000, model.StatusOK)
	consumer.Kind = model.KindConsumer
	consumer.Name = "orders process"
	consumer.Links = []model.Link{{TraceID: producerTrace, SpanID: producer.SpanID}}
	writeSpans(t, client, []model.Span{producer, consumer})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	queries := chstore.NewQueries(client)

	got, err := queries.Trace(ctx, consumerTrace)
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if len(got.Spans) != 1 || len(got.Spans[0].Links) != 1 {
		t.Fatalf("consumer spans = %+v, want one span with one link", got.Spans)
	}
	if link := got.Spans[0].Links[0]; link.TraceID != producerTrace || link.SpanID != producer.SpanID {
		t.Errorf("link = %s/%s, want %s/%s", link.TraceID, link.SpanID, producerTrace, producer.SpanID)
	}

	window := model.TimeRange{From: at, To: at.Add(model.LinkedFromWindow)}
	linked, err := queries.LinkedFrom(ctx, producerTrace, window)
	if err != nil {
		t.Fatalf("LinkedFrom: %v", err)
	}
	if len(linked) != 1 {
		t.Fatalf("linked = %+v, want the consumer's span", linked)
	}
	if linked[0].TraceID != consumerTrace || linked[0].SpanID != consumer.SpanID || linked[0].Target != producer.SpanID {
		t.Errorf("linked = %+v, want consumer %s/%s pointing at %s", linked[0], consumerTrace, consumer.SpanID, producer.SpanID)
	}
	if linked[0].Operation != "orders process" || linked[0].Service != service {
		t.Errorf("linked span named %q on %q", linked[0].Operation, linked[0].Service)
	}
}

func TestQueries_TracesFilterByServiceStatusAndDuration(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	fast, slow := uniqueTraceID(t), uniqueTraceID(t)

	writeSpans(t, client, []model.Span{
		serverSpanAt(service, at, fast, 1, 10_000_000, model.StatusOK),
		serverSpanAt(service, at.Add(time.Second), slow, 1, 900_000_000, model.StatusError),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := chstore.NewQueries(client)
	window := testRange(at)

	all, err := q.Traces(ctx, model.TraceFilter{Range: window, Service: service})
	if err != nil {
		t.Fatalf("Traces: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("got %d traces for the service, want 2", len(all))
	}
	// Newest first.
	if all[0].TraceID != slow {
		t.Errorf("first trace = %s, want the newer one %s", all[0].TraceID, slow)
	}

	errored, err := q.Traces(ctx, model.TraceFilter{Range: window, Service: service, Status: model.StatusFilterError})
	if err != nil {
		t.Fatalf("Traces(error): %v", err)
	}
	if len(errored) != 1 || errored[0].TraceID != slow {
		t.Errorf("error filter returned %d traces, want just %s", len(errored), slow)
	}

	healthy, err := q.Traces(ctx, model.TraceFilter{Range: window, Service: service, Status: model.StatusFilterOK})
	if err != nil {
		t.Fatalf("Traces(ok): %v", err)
	}
	if len(healthy) != 1 || healthy[0].TraceID != fast {
		t.Errorf("ok filter returned %d traces, want just %s", len(healthy), fast)
	}

	long, err := q.Traces(ctx, model.TraceFilter{Range: window, Service: service, MinDurationNS: 500_000_000})
	if err != nil {
		t.Fatalf("Traces(min duration): %v", err)
	}
	if len(long) != 1 || long[0].TraceID != slow {
		t.Errorf("duration filter returned %d traces, want just %s", len(long), slow)
	}
}

func TestQueries_TopologyPutsUninstrumentedPeersOnTheMap(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	trace := uniqueTraceID(t)
	writeSpans(t, client, []model.Span{serverSpanAt(service, at, trace, 1, 20_000_000, model.StatusOK)})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The peer name is unique too, or a parallel run's postgresql node would
	// merge with this one.
	peer := service + "_db"
	err := chstore.NewEdgeWriter(client).WriteEdges(ctx, []model.Edge{{
		Timestamp:      at,
		ClientService:  service,
		ServerService:  peer,
		ConnectionType: "db",
		DeploymentEnv:  "itest",
		DurationNS:     4_000_000,
		TraceID:        trace,
	}})
	if err != nil {
		t.Fatalf("WriteEdges: %v", err)
	}

	topo, err := chstore.NewQueries(client).Topology(ctx, model.TopologyFilter{Range: testRange(at)})
	if err != nil {
		t.Fatalf("Topology: %v", err)
	}

	kinds := map[string]string{}
	for _, n := range topo.Nodes {
		kinds[n.Name] = n.Kind
	}
	if kinds[service] != model.NodeService {
		t.Errorf("node %q kind = %q, want %q", service, kinds[service], model.NodeService)
	}
	if kinds[peer] != model.NodeInfrastructure {
		t.Errorf("node %q kind = %q, want %q; a database only exists on the map because something called it",
			peer, kinds[peer], model.NodeInfrastructure)
	}

	found := false
	for _, e := range topo.Edges {
		if e.Client == service && e.Server == peer {
			found = true
			if e.Calls != 1 || e.ConnectionType != "db" {
				t.Errorf("edge = %+v", e)
			}
		}
	}
	if !found {
		t.Errorf("edge %s -> %s missing from %d edges", service, peer, len(topo.Edges))
	}
}

func TestQueries_REDSeriesBucketsAtTheRequestedStep(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	// The two spans are a minute apart and hour buckets start on the clock's
	// hour, so the first at :59 put them in two hours: pipeline 353 ran at
	// 03:02, wrote 02:59 and 03:00, and read two points.
	at := bucketStart()
	if at.Minute() == 59 {
		at = at.Add(-time.Minute)
	}
	trace := uniqueTraceID(t)
	writeSpans(t, client, []model.Span{
		serverSpanAt(service, at, trace, 1, 20_000_000, model.StatusOK),
		serverSpanAt(service, at.Add(time.Minute), trace, 2, 30_000_000, model.StatusError),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := chstore.NewQueries(client)
	window := testRange(at)

	perMinute, err := q.RED(ctx, model.REDFilter{Range: window, Service: service, Step: time.Minute})
	if err != nil {
		t.Fatalf("RED: %v", err)
	}
	if len(perMinute.Points) != 2 {
		t.Fatalf("got %d points at a one-minute step, want 2", len(perMinute.Points))
	}
	if perMinute.StepSeconds != 60 {
		t.Errorf("StepSeconds = %d, want 60", perMinute.StepSeconds)
	}
	if perMinute.Points[1].Errors != 1 {
		t.Errorf("second bucket errors = %d, want 1", perMinute.Points[1].Errors)
	}

	// A step wider than the data collapses it into one bucket.
	coarse, err := q.RED(ctx, model.REDFilter{Range: window, Service: service, Step: time.Hour})
	if err != nil {
		t.Fatalf("RED(1h): %v", err)
	}
	if len(coarse.Points) != 1 {
		t.Fatalf("got %d points at a one-hour step, want 1", len(coarse.Points))
	}
	if coarse.Points[0].Calls != 2 {
		t.Errorf("calls = %d, want 2", coarse.Points[0].Calls)
	}
}

// A FixedString cast to String loses its trailing zero bytes, so a trace id
// ending in 0x00 (one in 256) once found no consumer at all. This was the
// "flaky" TestQueries_SpanLinksJoinAProducerToItsConsumer: it failed whenever
// the random producer id happened to end in zero.
func TestQueries_SpanLinksFindAnIdEndingInZero(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	producerTrace := uniqueTraceID(t)
	producerTrace[15], producerTrace[14] = 0, 0
	producer := serverSpanAt(service, at, producerTrace, 1, 20_000_000, model.StatusOK)
	consumer := serverSpanAt(service, at.Add(time.Second), uniqueTraceID(t), 7, 50_000_000, model.StatusOK)
	consumer.Kind = model.KindConsumer
	consumer.Links = []model.Link{{TraceID: producerTrace, SpanID: producer.SpanID}}
	writeSpans(t, client, []model.Span{producer, consumer})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	linked, err := chstore.NewQueries(client).LinkedFrom(ctx, producerTrace,
		model.TimeRange{From: at, To: at.Add(model.LinkedFromWindow)})
	if err != nil {
		t.Fatalf("LinkedFrom: %v", err)
	}
	if len(linked) != 1 || linked[0].Target != producer.SpanID {
		t.Fatalf("linked = %+v, want the consumer pointing at %s", linked, producer.SpanID)
	}
}
