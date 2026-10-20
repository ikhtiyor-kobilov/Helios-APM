//go:build integration

package clickhouse_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// connect dials the ClickHouse from deploy/docker-compose.yml. These tests are
// behind the `integration` build tag because they need it running.
func connect(t *testing.T) *chstore.Client {
	t.Helper()

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := chstore.Connect(ctx, cfg.ClickHouse)
	if err != nil {
		t.Fatalf("connect clickhouse: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// uniqueTraceID keeps reruns from aggregating into the same trace_index row.
// trace_index has no service_name to filter on, so identity has to come from
// the trace id itself.
func uniqueTraceID(t *testing.T) model.TraceID {
	t.Helper()
	var id model.TraceID
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatalf("random trace id: %v", err)
	}
	return id
}

// uniqueService keeps parallel runs and reruns from seeing each other's rows.
func uniqueService(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("itest_%s_%d", t.Name(), time.Now().UnixNano())
}

func cleanup(t *testing.T, client *chstore.Client, service string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, table := range []string{"spans", "service_edges_raw"} {
			_ = client.Conn.Exec(ctx,
				fmt.Sprintf("ALTER TABLE %s.%s DELETE WHERE service_name = ? OR client_service = ?",
					client.Database, table), service, service)
		}
	})
}

func TestSpanWriter_RoundTripsEveryField(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	start := time.Now().UTC().Truncate(time.Microsecond)
	span := model.Span{
		Timestamp:          start,
		ServiceName:        service,
		ServiceVersion:     "v2.4.1",
		ServiceInstanceID:  "pod-7d9",
		DeploymentEnv:      "production",
		ScopeName:          "helios/test",
		ScopeVersion:       "1.0",
		Name:               "POST /checkout",
		Kind:               model.KindServer,
		DurationNS:         310_000_000,
		StatusCode:         model.StatusError,
		StatusMessage:      "upstream timeout",
		HTTPMethod:         "POST",
		HTTPRoute:          "/checkout",
		HTTPURL:            "https://shop.example/checkout",
		HTTPStatusCode:     503,
		RPCSystem:          "grpc",
		RPCService:         "payment.v1.Payments",
		RPCMethod:          "Charge",
		DBSystem:           "postgresql",
		DBName:             "orders",
		DBOperation:        "SELECT",
		DBStatement:        "SELECT * FROM orders WHERE id = $1",
		MessagingSystem:    "kafka",
		MessagingOperation: "publish",
		PeerService:        "payment",
		NetPeerName:        "payment.internal",
		Attributes:         map[string]string{"user.tier": "gold", "cart.items": "3"},
		ResourceAttributes: map[string]string{"k8s.pod.name": "checkout-7d9-abc"},
		Events: []model.Event{{
			Timestamp:  start.Add(50 * time.Millisecond),
			Name:       "exception",
			Attributes: map[string]string{"exception.type": "TimeoutError"},
		}},
		Links: []model.Link{{TraceID: model.TraceID{9}, SpanID: model.SpanID{8}}},
	}
	span.TraceID = uniqueTraceID(t)
	span.SpanID[0] = 0xcc
	span.ParentSpanID[0] = 0xdd

	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, []model.Span{span}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}

	var got struct {
		TraceID        string            `ch:"trace_id_hex"`
		SpanID         string            `ch:"span_id_hex"`
		ParentSpanID   string            `ch:"parent_span_id_hex"`
		ServiceVersion string            `ch:"service_version"`
		SpanKind       string            `ch:"span_kind"`
		StatusCode     string            `ch:"status_code"`
		StatusMessage  string            `ch:"status_message"`
		DurationNS     uint64            `ch:"duration_ns"`
		HTTPStatus     uint16            `ch:"http_status_code"`
		DBStatement    string            `ch:"db_statement"`
		SpanAttrs      map[string]string `ch:"span_attrs"`
		ResourceAttrs  map[string]string `ch:"resource_attrs"`
		EventNames     []string          `ch:"event_name"`
		LinkCount      uint64            `ch:"link_count"`
	}

	query := fmt.Sprintf(`
		SELECT
			lower(hex(trace_id))        AS trace_id_hex,
			lower(hex(span_id))         AS span_id_hex,
			lower(hex(parent_span_id))  AS parent_span_id_hex,
			service_version,
			toString(span_kind)         AS span_kind,
			toString(status_code)       AS status_code,
			status_message,
			duration_ns,
			http_status_code,
			db_statement,
			span_attrs,
			resource_attrs,
			event_name,
			toUInt64(length(link_trace_id)) AS link_count
		FROM %s.spans WHERE service_name = ?`, client.Database)

	if err := client.Conn.QueryRow(ctx, query, service).ScanStruct(&got); err != nil {
		t.Fatalf("read back: %v", err)
	}

	if got.TraceID != span.TraceID.String() {
		t.Errorf("trace_id = %s, want %s", got.TraceID, span.TraceID)
	}
	if got.SpanID != span.SpanID.String() {
		t.Errorf("span_id = %s, want %s", got.SpanID, span.SpanID)
	}
	if got.ParentSpanID != span.ParentSpanID.String() {
		t.Errorf("parent_span_id = %s, want %s", got.ParentSpanID, span.ParentSpanID)
	}
	if got.SpanKind != "server" {
		t.Errorf("span_kind = %q, want server", got.SpanKind)
	}
	if got.StatusCode != "error" {
		t.Errorf("status_code = %q, want error", got.StatusCode)
	}
	if got.StatusMessage != span.StatusMessage {
		t.Errorf("status_message = %q", got.StatusMessage)
	}
	if got.DurationNS != span.DurationNS {
		t.Errorf("duration_ns = %d, want %d", got.DurationNS, span.DurationNS)
	}
	if got.HTTPStatus != 503 {
		t.Errorf("http_status_code = %d, want 503", got.HTTPStatus)
	}
	if got.DBStatement != span.DBStatement {
		t.Errorf("db_statement = %q", got.DBStatement)
	}
	if got.SpanAttrs["user.tier"] != "gold" {
		t.Errorf("span_attrs = %v", got.SpanAttrs)
	}
	if got.ResourceAttrs["k8s.pod.name"] != "checkout-7d9-abc" {
		t.Errorf("resource_attrs = %v", got.ResourceAttrs)
	}
	if len(got.EventNames) != 1 || got.EventNames[0] != "exception" {
		t.Errorf("event_name = %v", got.EventNames)
	}
	if got.LinkCount != 1 {
		t.Errorf("link count = %d, want 1", got.LinkCount)
	}
}

func TestSpanWriter_PopulatesTheMaterializedViews(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	now := time.Now().UTC()
	root := model.Span{
		Timestamp: now, ServiceName: service, DeploymentEnv: "production",
		Name: "POST /checkout", Kind: model.KindServer,
		DurationNS: 120_000_000, StatusCode: model.StatusOK,
	}
	root.TraceID = uniqueTraceID(t)
	root.SpanID[0] = 0x01

	child := root
	child.Name = "SELECT orders"
	child.Kind = model.KindClient
	child.DurationNS = 287_000_000
	child.StatusCode = model.StatusError
	child.SpanID = model.SpanID{0x02}
	child.ParentSpanID = model.SpanID{0x01}

	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, []model.Span{root, child}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}

	// trace_index is fed by a materialized view; it must find the root span and
	// count the error without anyone computing it at query time.
	var idx struct {
		RootOperation string `ch:"root_operation"`
		SpanCount     uint64 `ch:"span_count"`
		ErrorCount    uint64 `ch:"error_count"`
		DurationNS    uint64 `ch:"duration_ns"`
	}
	err := client.Conn.QueryRow(ctx, fmt.Sprintf(`
		SELECT max(root_operation) AS root_operation,
		       sum(span_count)     AS span_count,
		       sum(error_count)    AS error_count,
		       max(duration_ns)    AS duration_ns
		FROM %s.trace_index WHERE trace_id = unhex(?)`, client.Database),
		root.TraceID.String()).ScanStruct(&idx)
	if err != nil {
		t.Fatalf("read trace_index: %v", err)
	}

	if idx.RootOperation != "POST /checkout" {
		t.Errorf("root_operation = %q, want POST /checkout", idx.RootOperation)
	}
	if idx.SpanCount != 2 {
		t.Errorf("span_count = %d, want 2", idx.SpanCount)
	}
	if idx.ErrorCount != 1 {
		t.Errorf("error_count = %d, want 1", idx.ErrorCount)
	}
	if idx.DurationNS != root.DurationNS {
		t.Errorf("duration_ns = %d, want the root span's %d", idx.DurationNS, root.DurationNS)
	}

	// service_ops_1m is the RED rollup the console reads.
	var red struct {
		Calls  uint64  `ch:"calls"`
		Errors uint64  `ch:"errors"`
		P99Ms  float64 `ch:"p99_ms"`
	}
	err = client.Conn.QueryRow(ctx, fmt.Sprintf(`
		SELECT sum(calls)  AS calls,
		       sum(errors) AS errors,
		       quantilesTDigestMerge(0.99)(duration_quantiles)[1] / 1e6 AS p99_ms
		FROM %s.service_ops_1m
		WHERE service_name = ? AND span_name = 'SELECT orders'`, client.Database),
		service).ScanStruct(&red)
	if err != nil {
		t.Fatalf("read service_ops_1m: %v", err)
	}

	if red.Calls != 1 || red.Errors != 1 {
		t.Errorf("calls/errors = %d/%d, want 1/1", red.Calls, red.Errors)
	}
	if red.P99Ms < 286 || red.P99Ms > 288 {
		t.Errorf("p99 = %.1fms, want ~287ms", red.P99Ms)
	}
}

func TestEdgeWriter_FeedsTheServiceGraphRollup(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	edge := model.Edge{
		Timestamp:       time.Now().UTC(),
		ClientService:   service,
		ServerService:   service + "_downstream",
		ClientOperation: "POST /checkout",
		ServerOperation: "Charge",
		ConnectionType:  "grpc",
		DeploymentEnv:   "production",
		DurationNS:      287_000_000,
		IsError:         true,
	}
	edge.TraceID = uniqueTraceID(t)

	if err := chstore.NewEdgeWriter(client).WriteEdges(ctx, []model.Edge{edge}); err != nil {
		t.Fatalf("WriteEdges: %v", err)
	}

	var got struct {
		Calls  uint64 `ch:"calls"`
		Errors uint64 `ch:"errors"`
	}
	err := client.Conn.QueryRow(ctx, fmt.Sprintf(`
		SELECT sum(calls) AS calls, sum(errors) AS errors
		FROM %s.service_edges_1m WHERE client_service = ?`, client.Database),
		service).ScanStruct(&got)
	if err != nil {
		t.Fatalf("read service_edges_1m: %v", err)
	}

	if got.Calls != 1 || got.Errors != 1 {
		t.Errorf("calls/errors = %d/%d, want 1/1", got.Calls, got.Errors)
	}
}

func TestSpanWriter_EmptyBatchDoesNothing(t *testing.T) {
	client := connect(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, nil); err != nil {
		t.Errorf("WriteSpans(nil) = %v, want no error", err)
	}
}

// A span the sampler did not keep is stored nowhere and counted everywhere:
// the raw table has only the kept one, the minute rollup has both.
func TestSpanWriter_SampledOutSpansReachTheRollupsOnly(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	at := time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Minute)
	span := func(sampledOut bool) model.Span {
		var sid model.SpanID
		_, _ = rand.Read(sid[:])
		return model.Span{Timestamp: at, TraceID: uniqueTraceID(t), SpanID: sid, ServiceName: service,
			Name: "GET /x", Kind: model.KindServer, DurationNS: 1e6, StatusCode: model.StatusOK, SampledOut: sampledOut}
	}
	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, []model.Span{span(false), span(true), span(true)}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}

	var raw, rolled uint64
	if err := client.Conn.QueryRow(ctx, "SELECT count() FROM "+client.Database+".spans WHERE service_name = ?", service).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := client.Conn.QueryRow(ctx, "SELECT sum(calls) FROM "+client.Database+".service_ops_1m WHERE service_name = ?", service).Scan(&rolled); err != nil {
		t.Fatal(err)
	}
	if raw != 1 || rolled != 3 {
		t.Fatalf("raw = %d, rolled up = %d; want the one kept span stored and all three counted", raw, rolled)
	}
}

// The read budget, against a real server: a read over it fails as a budget,
// which the API answers with a 422, not as an anonymous driver error.
func TestQueries_ReadBudgetStopsAWideRead(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	at := time.Now().UTC().Add(-time.Minute)
	var spans []model.Span
	for range 50 {
		var sid model.SpanID
		_, _ = rand.Read(sid[:])
		spans = append(spans, model.Span{Timestamp: at, TraceID: uniqueTraceID(t), SpanID: sid, ServiceName: service,
			Name: "GET /x", Kind: model.KindServer, DurationNS: 1e6})
	}
	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, spans); err != nil {
		t.Fatal(err)
	}

	_, err := chstore.NewQueries(client).WithReadBudget(5).Traces(ctx, model.TraceFilter{
		Range: model.TimeRange{From: at.Add(-time.Hour), To: at.Add(time.Hour)}, Service: service, Limit: 10,
	})
	if !errors.Is(err, model.ErrQueryBudget) {
		t.Fatalf("err = %v, want ErrQueryBudget", err)
	}
	if _, err := chstore.NewQueries(client).WithReadBudget(1_000_000).Traces(ctx, model.TraceFilter{
		Range: model.TimeRange{From: at.Add(-time.Hour), To: at.Add(time.Hour)}, Service: service, Limit: 10,
	}); err != nil {
		t.Fatalf("a read inside the budget failed: %v", err)
	}
}

// A retried batch — the same spans, logs or points inserted a second time,
// as a WAL replay after a lost acknowledgement does — is stored once and
// counted once in the rollups.
func TestWriters_ARetriedBatchIsStoredOnce(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	at := time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Minute)

	var spans []model.Span
	for i := 0; i < 3; i++ {
		var sid model.SpanID
		_, _ = rand.Read(sid[:])
		spans = append(spans, model.Span{Timestamp: at, TraceID: uniqueTraceID(t), SpanID: sid, ServiceName: service,
			Name: "GET /x", Kind: model.KindServer, DurationNS: 1e6, SampledOut: i == 2})
	}
	writer := chstore.NewSpanWriter(client)
	for range 2 {
		if err := writer.WriteSpans(ctx, spans); err != nil {
			t.Fatalf("WriteSpans: %v", err)
		}
	}
	logs := []model.LogRecord{{Timestamp: at, ServiceName: service, Body: "retried"}}
	points := []model.MetricPoint{{Timestamp: at, Name: "dedup.check", Kind: model.PointGauge, ServiceName: service, Value: 7}}
	for range 2 {
		if err := chstore.NewLogWriter(client).WriteLogs(ctx, logs); err != nil {
			t.Fatalf("WriteLogs: %v", err)
		}
		if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, points); err != nil {
			t.Fatalf("WriteMetrics: %v", err)
		}
	}

	count := func(query string) uint64 {
		var n uint64
		if err := client.Conn.QueryRow(ctx, query, service).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	db := client.Database
	if got := count("SELECT count() FROM " + db + ".spans WHERE service_name = ?"); got != 2 {
		t.Errorf("spans stored %d times, want the 2 kept ones once", got)
	}
	if got := count("SELECT sum(calls) FROM " + db + ".service_ops_1m WHERE service_name = ?"); got != 3 {
		t.Errorf("rollup counted %d calls, want 3 (kept and sampled out, each once)", got)
	}
	if got := count("SELECT count() FROM " + db + ".logs WHERE service_name = ?"); got != 1 {
		t.Errorf("log stored %d times, want once", got)
	}
	if got := count("SELECT count() FROM " + db + ".metrics WHERE service_name = ?"); got != 1 {
		t.Errorf("point stored %d times, want once", got)
	}
}
