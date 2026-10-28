package servicegraph_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/servicegraph"
)

var base = time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)

func spanID(b byte) model.SpanID   { return model.SpanID{b} }
func traceID(b byte) model.TraceID { return model.TraceID{b} }

// clientSpan is an outbound HTTP call from checkout to whatever answers span c.
func clientSpan(trace, id byte) model.Span {
	return model.Span{
		Timestamp:     base,
		TraceID:       traceID(trace),
		SpanID:        spanID(id),
		ServiceName:   "checkout",
		DeploymentEnv: "production",
		Name:          "POST /charge",
		Kind:          model.KindClient,
		DurationNS:    50_000_000,
		HTTPMethod:    "POST",
	}
}

// serverSpan is the inbound side of clientSpan(trace, parent).
func serverSpan(trace, id, parent byte) model.Span {
	return model.Span{
		Timestamp:     base.Add(time.Millisecond),
		TraceID:       traceID(trace),
		SpanID:        spanID(id),
		ParentSpanID:  spanID(parent),
		ServiceName:   "payment",
		DeploymentEnv: "production",
		Name:          "POST /charge",
		Kind:          model.KindServer,
		DurationNS:    40_000_000,
	}
}

func newBuilder(t *testing.T) *servicegraph.Builder {
	t.Helper()
	b, err := servicegraph.New(servicegraph.Options{
		Window: 10 * time.Second, MaxPending: 128,
		Now: func() time.Time { return base },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestBuilder_MatchesClientSpanToServerSpan(t *testing.T) {
	b := newBuilder(t)

	client := clientSpan(1, 0xA)
	if got := b.Add(&client); len(got) != 0 {
		t.Fatalf("client span alone produced %d edges, want 0", len(got))
	}

	server := serverSpan(1, 0xB, 0xA)
	edges := b.Add(&server)
	if len(edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(edges))
	}

	e := edges[0]
	if e.ClientService != "checkout" || e.ServerService != "payment" {
		t.Errorf("edge = %s -> %s, want checkout -> payment", e.ClientService, e.ServerService)
	}
	if e.ConnectionType != "http" {
		t.Errorf("ConnectionType = %q, want http", e.ConnectionType)
	}
	if e.DurationNS != client.DurationNS {
		t.Errorf("DurationNS = %d, want the client duration %d", e.DurationNS, client.DurationNS)
	}
	if !e.Timestamp.Equal(client.Timestamp) {
		t.Errorf("Timestamp = %s, want the client timestamp %s", e.Timestamp, client.Timestamp)
	}
	if e.ServerOperation != server.Name || e.ClientOperation != client.Name {
		t.Errorf("operations = %q -> %q", e.ClientOperation, e.ServerOperation)
	}
	if e.DeploymentEnv != "production" || e.TraceID != client.TraceID {
		t.Errorf("edge lost trace identity: env=%q trace=%s", e.DeploymentEnv, e.TraceID)
	}
	if e.IsError {
		t.Error("IsError = true, want false")
	}
}

func TestBuilder_MatchesWhenServerSpanArrivesFirst(t *testing.T) {
	b := newBuilder(t)

	server := serverSpan(1, 0xB, 0xA)
	if got := b.Add(&server); len(got) != 0 {
		t.Fatalf("server span alone produced %d edges, want 0", len(got))
	}

	client := clientSpan(1, 0xA)
	if edges := b.Add(&client); len(edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(edges))
	}
}

// Spans reach the matcher well after they start: the SDK exports every few
// seconds and the collector batches for up to HELIOS_BATCH_MAX_DELAY more. A
// window counted from the span's own start had always closed by then, so no
// call was ever matched in production.
func TestBuilder_WindowRunsFromArrivalNotSpanStart(t *testing.T) {
	now := base.Add(25 * time.Second)
	b, err := servicegraph.New(servicegraph.Options{
		Window: 10 * time.Second, MaxPending: 128,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	client := clientSpan(1, 0xA)
	b.Add(&client)
	now = now.Add(5 * time.Second)
	b.Expire(now)

	server := serverSpan(1, 0xB, 0xA)
	if edges := b.Add(&server); len(edges) != 1 {
		t.Fatalf("got %d edges, want 1: the client span expired before its window, counted from arrival, closed", len(edges))
	}
}

func TestBuilder_MatchIsScopedToOneTrace(t *testing.T) {
	b := newBuilder(t)

	client := clientSpan(1, 0xA)
	b.Add(&client)

	// Same span ids, different trace: not the same call.
	other := serverSpan(2, 0xB, 0xA)
	if edges := b.Add(&other); len(edges) != 0 {
		t.Fatalf("matched across traces, got %d edges", len(edges))
	}
}

func TestBuilder_ErrorOnEitherSideMarksTheEdgeFailed(t *testing.T) {
	for _, tt := range []struct {
		name         string
		clientStatus model.StatusCode
		serverStatus model.StatusCode
		wantIsError  bool
	}{
		{"neither", model.StatusOK, model.StatusOK, false},
		{"client only", model.StatusError, model.StatusOK, true},
		{"server only", model.StatusOK, model.StatusError, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBuilder(t)

			client := clientSpan(1, 0xA)
			client.StatusCode = tt.clientStatus
			server := serverSpan(1, 0xB, 0xA)
			server.StatusCode = tt.serverStatus

			b.Add(&client)
			edges := b.Add(&server)
			if len(edges) != 1 {
				t.Fatalf("got %d edges, want 1", len(edges))
			}
			if edges[0].IsError != tt.wantIsError {
				t.Errorf("IsError = %v, want %v", edges[0].IsError, tt.wantIsError)
			}
		})
	}
}

func TestBuilder_IgnoresInternalAndRootSpans(t *testing.T) {
	b := newBuilder(t)

	internal := clientSpan(1, 0xA)
	internal.Kind = model.KindInternal

	root := serverSpan(1, 0xB, 0)
	root.ParentSpanID = model.SpanID{}

	if edges := b.Add(&internal); len(edges) != 0 {
		t.Errorf("internal span produced %d edges", len(edges))
	}
	if edges := b.Add(&root); len(edges) != 0 {
		t.Errorf("root span produced %d edges", len(edges))
	}
	if edges := b.Expire(base.Add(time.Minute)); len(edges) != 0 {
		t.Errorf("expiry produced %d edges from spans that are not calls", len(edges))
	}
	if b.Pending() != 0 {
		t.Errorf("Pending = %d, want 0: neither span can ever match", b.Pending())
	}
}

func TestBuilder_ExpireInfersEdgeToUninstrumentedDatabase(t *testing.T) {
	b := newBuilder(t)

	query := model.Span{
		Timestamp:     base,
		TraceID:       traceID(1),
		SpanID:        spanID(0xA),
		ServiceName:   "payment",
		DeploymentEnv: "production",
		Name:          "SELECT orders",
		Kind:          model.KindClient,
		DurationNS:    4_000_000,
		DBSystem:      "postgresql",
		DBName:        "storefront",
		DBOperation:   "SELECT",
	}
	if edges := b.Add(&query); len(edges) != 0 {
		t.Fatalf("db span matched something, got %d edges", len(edges))
	}

	// Inside the window the span still waits for a server span that may arrive.
	if edges := b.Expire(base.Add(5 * time.Second)); len(edges) != 0 {
		t.Fatalf("expired inside the window, got %d edges", len(edges))
	}

	edges := b.Expire(base.Add(11 * time.Second))
	if len(edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(edges))
	}
	e := edges[0]
	if e.ClientService != "payment" || e.ServerService != "postgresql" {
		t.Errorf("edge = %s -> %s, want payment -> postgresql", e.ClientService, e.ServerService)
	}
	if e.ConnectionType != "db" {
		t.Errorf("ConnectionType = %q, want db", e.ConnectionType)
	}
	if e.ServerOperation != "SELECT" {
		t.Errorf("ServerOperation = %q, want SELECT", e.ServerOperation)
	}
	if b.Pending() != 0 {
		t.Errorf("Pending = %d after expiry, want 0", b.Pending())
	}
}

func TestBuilder_ExpirePrefersDeclaredPeerService(t *testing.T) {
	b := newBuilder(t)

	call := clientSpan(1, 0xA)
	call.PeerService = "stripe-api"
	b.Add(&call)

	edges := b.Expire(base.Add(11 * time.Second))
	if len(edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(edges))
	}
	if edges[0].ServerService != "stripe-api" {
		t.Errorf("ServerService = %q, want stripe-api", edges[0].ServerService)
	}
}

func TestBuilder_ExpireDropsUnmatchedCallWithNoNameableePeer(t *testing.T) {
	b := newBuilder(t)

	// An HTTP call whose peer is instrumented but whose server span was lost.
	// Naming the node after a hostname would split one real service into two.
	call := clientSpan(1, 0xA)
	call.NetPeerName = "payment.internal"
	b.Add(&call)

	if edges := b.Expire(base.Add(11 * time.Second)); len(edges) != 0 {
		t.Fatalf("got %d edges, want 0", len(edges))
	}
	if b.Pending() != 0 {
		t.Errorf("Pending = %d, want 0: the span was dropped, not retained", b.Pending())
	}
}

func TestBuilder_MatchedPairIsEmittedExactlyOnce(t *testing.T) {
	b := newBuilder(t)

	client := clientSpan(1, 0xA)
	server := serverSpan(1, 0xB, 0xA)
	b.Add(&client)
	b.Add(&server)

	if edges := b.Expire(base.Add(time.Hour)); len(edges) != 0 {
		t.Errorf("expiry re-emitted %d edges for an already matched pair", len(edges))
	}
}

func TestBuilder_EvictsOldestWhenPendingReachesMax(t *testing.T) {
	b, err := servicegraph.New(servicegraph.Options{
		Window: 10 * time.Second, MaxPending: 2,
		Now: func() time.Time { return base },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for i := byte(1); i <= 4; i++ {
		s := clientSpan(i, 0xA)
		b.Add(&s)
	}

	if b.Pending() > 2 {
		t.Fatalf("Pending = %d, want at most MaxPending 2", b.Pending())
	}
	if got := b.Stats().Evicted; got != 2 {
		t.Errorf("Evicted = %d, want 2", got)
	}
}

func TestBuilder_StatsCountMatchedAndInferredEdges(t *testing.T) {
	b := newBuilder(t)

	client := clientSpan(1, 0xA)
	server := serverSpan(1, 0xB, 0xA)
	b.Add(&client)
	b.Add(&server)

	db := clientSpan(2, 0xC)
	db.DBSystem = "redis"
	db.HTTPMethod = ""
	b.Add(&db)
	b.Expire(base.Add(time.Minute))

	stats := b.Stats()
	if stats.Matched != 1 {
		t.Errorf("Matched = %d, want 1", stats.Matched)
	}
	if stats.Inferred != 1 {
		t.Errorf("Inferred = %d, want 1", stats.Inferred)
	}
}

func TestNew_RejectsInvalidOptions(t *testing.T) {
	if _, err := servicegraph.New(servicegraph.Options{Window: 0, MaxPending: 10}); err == nil {
		t.Error("New with a zero Window returned no error")
	}
	if _, err := servicegraph.New(servicegraph.Options{Window: time.Second, MaxPending: 0}); err == nil {
		t.Error("New with a zero MaxPending returned no error")
	}
}
