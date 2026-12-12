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

	// payment.internal has answered as the instrumented "payment" once, so
	// it is known to be a service and not a third party.
	answered := clientSpan(2, 0xC)
	answered.NetPeerName = "payment.internal"
	b.Add(&answered)
	reply := serverSpan(2, 0xD, 0xC)
	if edges := b.Add(&reply); len(edges) != 1 {
		t.Fatalf("pair did not match, got %d edges", len(edges))
	}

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

// A caller that gives up sends its span at once; a callee that hangs sends its
// span only when it finally answers, minutes later. Dropping the caller's half
// at the window took the edge off the map exactly while that link was the
// incident: bugshop's gateway→orders vanished while every call timed out.
func TestBuilder_AServerSpanArrivingAfterTheWindowStillJoinsItsCaller(t *testing.T) {
	b := newBuilder(t)

	call := clientSpan(1, 0xA)
	call.StatusCode = model.StatusError
	b.Add(&call)
	if edges := b.Expire(base.Add(11 * time.Second)); len(edges) != 0 {
		t.Fatalf("got %d edges at the window, want 0", len(edges))
	}

	late := serverSpan(1, 0xB, 0xA)
	edges := b.Add(&late)
	if len(edges) != 1 {
		t.Fatalf("late server span produced %d edges, want 1", len(edges))
	}
	if e := edges[0]; e.ClientService != "checkout" || e.ServerService != "payment" || !e.IsError {
		t.Errorf("edge = %+v", e)
	}
	if got := b.Stats().Matched; got != 1 {
		t.Errorf("Matched = %d, want 1", got)
	}

	// Long after, the caller's half is gone and a straggler matches nothing.
	again := clientSpan(2, 0xC)
	b.Add(&again)
	b.Expire(base.Add(11 * time.Second))
	b.Expire(base.Add(time.Hour))
	straggler := serverSpan(2, 0xD, 0xC)
	if edges := b.Add(&straggler); len(edges) != 0 {
		t.Errorf("straggler produced %d edges, want 0", len(edges))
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

// producerSpan publishes a message from service in trace t as span id.
func producerSpan(service string, t, id byte, system string) model.Span {
	return model.Span{
		Timestamp:       base,
		TraceID:         traceID(t),
		SpanID:          spanID(id),
		ServiceName:     service,
		DeploymentEnv:   "production",
		Name:            "order.created publish",
		Kind:            model.KindProducer,
		DurationNS:      2_000_000,
		MessagingSystem: system,
	}
}

// linkedConsumer processes, in a trace of its own, the messages behind links.
func linkedConsumer(t, id byte, links ...model.Link) model.Span {
	return model.Span{
		Timestamp:     base.Add(time.Second),
		TraceID:       traceID(t),
		SpanID:        spanID(id),
		ServiceName:   "notifications",
		DeploymentEnv: "production",
		Name:          "order.created process",
		Kind:          model.KindConsumer,
		DurationNS:    30_000_000,
		Links:         links,
	}
}

func link(t, id byte) model.Link { return model.Link{TraceID: traceID(t), SpanID: spanID(id)} }

func TestBuilder_MatchesAConsumerToItsProducerByLink(t *testing.T) {
	for _, order := range []string{"producer first", "consumer first"} {
		t.Run(order, func(t *testing.T) {
			b := newBuilder(t)
			producer := producerSpan("orders", 1, 0x10, "kafka")
			consumer := linkedConsumer(9, 0x90, link(1, 0x10))

			first, second := &producer, &consumer
			if order == "consumer first" {
				first, second = &consumer, &producer
			}
			if edges := b.Add(first); len(edges) != 0 {
				t.Fatalf("first span closed a call on its own: %+v", edges)
			}
			edges := b.Add(second)
			if len(edges) != 1 {
				t.Fatalf("edges = %+v, want the producer joined to the consumer", edges)
			}
			e := edges[0]
			if e.ClientService != "orders" || e.ServerService != "notifications" || e.ConnectionType != "messaging" {
				t.Errorf("edge = %s -> %s (%s), want orders -> notifications (messaging)", e.ClientService, e.ServerService, e.ConnectionType)
			}
			if b.Pending() != 0 {
				t.Errorf("pending = %d after the match, want 0", b.Pending())
			}
		})
	}
}

// A batch consumer links messages from more than one publisher; each is a
// line on the map.
func TestBuilder_ABatchConsumerJoinsEveryProducerItLinks(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(producerSpan("orders", 1, 0x10, "kafka")))
	b.Add(ptr(producerSpan("billing", 2, 0x20, "kafka")))

	edges := b.Add(ptr(linkedConsumer(9, 0x90, link(1, 0x10), link(2, 0x20))))
	if len(edges) != 2 {
		t.Fatalf("edges = %+v, want one per linked producer", edges)
	}
	from := map[string]bool{edges[0].ClientService: true, edges[1].ClientService: true}
	if !from["orders"] || !from["billing"] {
		t.Errorf("edges come from %v, want orders and billing", from)
	}
}

// A link is the instrumentation saying the call was asynchronous; a producer
// that did not name its broker is still a message, not an unknown call.
func TestBuilder_ALinkedCallIsAMessageEvenWhenTheProducerSaysNothing(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(producerSpan("orders", 1, 0x10, "")))
	edges := b.Add(ptr(linkedConsumer(9, 0x90, link(1, 0x10))))
	if len(edges) != 1 || edges[0].ConnectionType != "messaging" {
		t.Fatalf("edges = %+v, want one messaging edge", edges)
	}
}

// A root consumer with nothing to point at, and a root server, can never
// match: holding them would only fill the window.
func TestBuilder_DoesNotHoldARootThatCanNeverMatch(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(linkedConsumer(9, 0x90)))
	root := serverSpan(3, 0x30, 0)
	root.ParentSpanID = model.SpanID{}
	b.Add(&root)
	if b.Pending() != 0 {
		t.Errorf("pending = %d, want nothing held", b.Pending())
	}
}

// A consumer with a parent is matched to its parent, as before, when it also
// carries links.
func TestBuilder_AParentWinsOverLinks(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(producerSpan("orders", 1, 0x10, "kafka")))
	consumer := linkedConsumer(1, 0x90, link(7, 0x70))
	consumer.ParentSpanID = spanID(0x10)
	edges := b.Add(&consumer)
	if len(edges) != 1 || edges[0].ClientService != "orders" {
		t.Fatalf("edges = %+v, want the parent's producer", edges)
	}
}

// confluent-kafka's Python instrumentation wraps each poll in a "recv" span
// and starts the message's processing span under it, linked to the producer.
// That consumer has a parent, but its parent is its own poll, not the call: the
// link is the only way back to the publisher. Seen on a real broker; matching
// the parent alone drew orders -> kafka and never reached the consumer.
func TestBuilder_AConsumerUnderItsOwnPollJoinsItsProducerByLink(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(producerSpan("orders", 1, 0x10, "kafka")))
	poll := linkedConsumer(9, 0x80)
	poll.Name = "recv"
	b.Add(&poll)
	consumer := linkedConsumer(9, 0x90, link(1, 0x10))
	consumer.ParentSpanID = spanID(0x80)

	edges := b.Add(&consumer)
	if len(edges) != 1 {
		t.Fatalf("edges = %+v, want the producer joined to the consumer by its link", edges)
	}
	if e := edges[0]; e.ClientService != "orders" || e.ServerService != "notifications" || e.ConnectionType != "messaging" {
		t.Errorf("edge = %s -> %s (%s), want orders -> notifications (messaging)", e.ClientService, e.ServerService, e.ConnectionType)
	}
}

// A consumer that is the producer's child and links to it as well describes
// one message twice. It is one call, and one edge.
func TestBuilder_ALinkToTheParentIsTheSameCall(t *testing.T) {
	b := newBuilder(t)
	b.Add(ptr(producerSpan("orders", 1, 0x10, "kafka")))
	consumer := linkedConsumer(1, 0x90, link(1, 0x10))
	consumer.ParentSpanID = spanID(0x10)

	if edges := b.Add(&consumer); len(edges) != 1 {
		t.Fatalf("edges = %+v, want exactly one", edges)
	}
	if b.Pending() != 0 {
		t.Errorf("pending = %d, want nothing left waiting on the duplicate link", b.Pending())
	}
}

func ptr(s model.Span) *model.Span { return &s }

// Two databases of one engine are two nodes. Naming both after db.system drew
// bugshop's `postgres` and bugshop-java's `shop-db` as one "postgresql" whose
// callers were the union of both estates.
func TestBuilder_ADatabaseIsNamedByItsAddressBeforeItsEngine(t *testing.T) {
	b := newBuilder(t)

	query := clientSpan(1, 0xA)
	query.HTTPMethod = ""
	query.DBSystem = "postgresql"
	query.NetPeerName = "shop-db"
	b.Add(&query)

	edges := b.Expire(base.Add(11 * time.Second))
	if len(edges) != 1 || edges[0].ServerService != "shop-db" || edges[0].ConnectionType != "db" {
		t.Fatalf("edges = %+v, want one db edge to shop-db", edges)
	}
}

// A third party never answers with a span of its own, so its host is the only
// name it has. A host is not taken for one on first sight: right after a
// restart nothing is learned yet, and bugshop-java's storefront calls to
// `orders` that failed while the Java side warmed up were drawn as a second
// node. So the first calls to an unknown host wait out the late hold, and are
// drawn at their own time if no service answered for it meanwhile; from then
// on its calls are drawn at the window.
func TestBuilder_AnHTTPHostNoServiceEverAnsweredForIsAThirdParty(t *testing.T) {
	cases := map[string]func(*model.Span){
		"server.address": func(s *model.Span) { s.NetPeerName = "partner" },
		"url host":       func(s *model.Span) { s.HTTPURL = "https://partner:8443/v1/quote?id=1" },
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			b := newBuilder(t)
			first := clientSpan(1, 0xA)
			set(&first)
			b.Add(&first)

			if edges := b.Expire(base.Add(11 * time.Second)); len(edges) != 0 {
				t.Fatalf("an unknown host was drawn on first sight: %+v", edges)
			}
			edges := b.Expire(base.Add(11*time.Second + 15*time.Minute + time.Second))
			if len(edges) != 1 || edges[0].ServerService != "partner" || edges[0].ConnectionType != "http" ||
				!edges[0].Timestamp.Equal(base) {
				t.Fatalf("edges = %+v, want one http edge to partner at the call's own time", edges)
			}

			later := clientSpan(2, 0xB)
			set(&later)
			later.Timestamp = base.Add(20 * time.Minute)
			b.Add(&later)
			edges = b.Expire(base.Add(16*time.Minute + 30*time.Second))
			if len(edges) != 1 || edges[0].ServerService != "partner" {
				t.Fatalf("edges = %+v, want a known third party drawn at the window", edges)
			}
		})
	}
}

// A host that turns out to be a service while its first calls are held is a
// service: those calls failed to reach it, and they are not a second node.
func TestBuilder_AHostAnsweredForDuringTheHoldIsNotAThirdParty(t *testing.T) {
	b := newBuilder(t)

	refused := clientSpan(1, 0xA)
	refused.NetPeerName = "orders"
	b.Add(&refused)
	b.Expire(base.Add(11 * time.Second))

	answered := clientSpan(2, 0xC)
	answered.NetPeerName = "orders"
	b.Add(&answered)
	reply := serverSpan(2, 0xD, 0xC)
	b.Add(&reply)

	if edges := b.Expire(base.Add(16 * time.Minute)); len(edges) != 0 {
		t.Fatalf("got %+v, want none", edges)
	}
}

// A host spelled like a service that reports is that service, whose server
// span is late or lost; it is held, never drawn as a second node.
func TestBuilder_AnHTTPHostNamedLikeAReportingServiceIsNotAThirdParty(t *testing.T) {
	b := newBuilder(t)

	other := serverSpan(3, 0xE, 0xF) // payment reports, under another call
	b.Add(&other)

	call := clientSpan(1, 0xA)
	call.NetPeerName = "payment"
	b.Add(&call)

	if edges := b.Expire(base.Add(11 * time.Second)); len(edges) != 0 {
		t.Fatalf("got %+v, want none", edges)
	}
}
