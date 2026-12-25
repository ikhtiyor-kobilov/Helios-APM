// Package servicegraph turns a stream of spans into the edges of a service
// graph.
//
// An edge is a call, and a call is two spans: the client span in the caller and
// the server span in the callee, joined by the server span's parent id. The
// join cannot be done in SQL: the two spans arrive independently, seconds
// apart, from two different processes. It is a streaming match, so it happens
// here — in the collector, in memory, over a bounded window.
//
// A message is a call too, and its two spans are often not parent and child:
// a consumer that starts its own trace points back at the producer's span with
// a link instead. Such a consumer is matched on its links, so the map draws
// the line from the service that published to the one that processed it.
package servicegraph

import (
	"container/list"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// Options configures a Builder.
type Options struct {
	// Window is how long a span waits for its counterpart before the builder
	// gives up on the match. Too short loses edges across slow links; too long
	// costs memory in the collector's hot path.
	Window time.Duration
	// MaxPending bounds retained spans. Reaching it evicts the oldest, because
	// an unbounded matcher would turn one misbehaving service into an OOM.
	MaxPending int
	// Now is the clock the window runs on; nil means time.Now.
	Now func() time.Time
}

// Stats is a snapshot of counters. Every field is monotonic.
type Stats struct {
	Matched  uint64 // edges from a client span joined to its server span
	Inferred uint64 // edges to a peer that is not instrumented
	Dropped  uint64 // spans that expired without producing an edge
	Evicted  uint64 // spans discarded because MaxPending was reached
}

// joinKey is one key a span waits under, and whether it came from a link.
type joinKey struct {
	pairKey
	viaLink bool
}

// pairKey identifies one call: the trace it belongs to plus the client span's
// id, which is exactly the parent id the server span carries.
type pairKey struct {
	trace model.TraceID
	span  model.SpanID
}

// half is one side of a call, waiting for the other.
type half struct {
	key      pairKey
	span     model.Span
	isClient bool
	// viaLink marks a consumer waiting under one of its links rather than its
	// parent: the call it completes is a message, whatever the producer said.
	viaLink  bool
	deadline time.Time
}

// maxLinks bounds how many of one consumer's links are matched. A batch
// consumer can link hundreds of messages; past this many, the edge is already
// on the map and the rest would only fill the window.
const maxLinks = 16

// lateWindow is how long a caller's half outlives the window when its peer
// cannot be named. A caller that times out reports at once and the callee that
// hung reports only when it answers, minutes later; without this the edge was
// lost exactly while the link was the incident. A named peer does not wait:
// its edge is inferred at the window, so a database line is never this late.
const lateWindow = 15 * time.Minute

// Builder matches client spans to server spans and emits one edge per call.
//
// It is safe for concurrent use: the collector feeds it from the batcher while
// a ticker calls Expire.
type Builder struct {
	window     time.Duration
	maxPending int
	now        func() time.Time

	mu      sync.Mutex
	pending map[pairKey]*list.Element
	order   *list.List // *half, oldest first
	// late holds unmatched callers past the window, apart from pending so
	// that they never evict a span still inside it. Bounded by maxPending too.
	late      map[pairKey]*list.Element
	lateOrder *list.List // *half, oldest first
	// answered is every name an instrumented service has answered under: its
	// service.name, and each host a matched caller reached it by. An HTTP host
	// in here is a service whose span is late or lost; one that is not is a
	// third party, which never sends a span and has only its host for a name.
	answered map[string]struct{}
	// unanswered is when each host nobody answered for was first given up on.
	// A host is a third party only after a late hold's worth of that: right
	// after a restart nothing is learned yet, and calls refused while a
	// service warms up would otherwise draw its host as a second node.
	unanswered map[string]time.Time
	stats      Stats
}

func New(opts Options) (*Builder, error) {
	if opts.Window <= 0 {
		return nil, errors.New("servicegraph: Window must be positive")
	}
	if opts.MaxPending <= 0 {
		return nil, errors.New("servicegraph: MaxPending must be positive")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Builder{
		window:     opts.Window,
		now:        opts.Now,
		maxPending: opts.MaxPending,
		pending:    make(map[pairKey]*list.Element),
		order:      list.New(),
		late:       make(map[pairKey]*list.Element),
		lateOrder:  list.New(),
		answered:   make(map[string]struct{}),
		unanswered: make(map[string]time.Time),
	}, nil
}

// Add offers a span to the matcher and returns any edge it completed.
//
// The return is a slice rather than a single edge so the caller's loop is the
// same whether or not the span closed a call.
func (b *Builder) Add(s *model.Span) []model.Edge {
	keys, isClient := callKeys(s)
	if len(keys) == 0 {
		return nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if !isClient {
		b.learn(s.ServiceName)
	}
	var edges []model.Edge
	for _, key := range keys {
		if edge, ok := b.add(key.pairKey, s, isClient, key.viaLink); ok {
			edges = append(edges, edge)
		}
	}
	return edges
}

// add matches one key of a span, or leaves the span waiting under it. The
// caller holds the lock.
func (b *Builder) add(key pairKey, s *model.Span, isClient, viaLink bool) (model.Edge, bool) {
	if elem, found := b.pending[key]; found {
		other := elem.Value.(*half)
		// Two spans of the same side under one key means duplicate delivery or
		// a span id collision. Keep the one already held; replacing it would
		// make the result depend on arrival order.
		if other.isClient == isClient {
			return model.Edge{}, false
		}
		b.remove(key, elem)

		client, server := &other.span, s
		if isClient {
			client, server = s, &other.span
		}
		b.stats.Matched++
		b.learn(httpHost(client))
		edge := matchedEdge(client, server)
		if (viaLink || other.viaLink) && edge.ConnectionType == "unknown" {
			edge.ConnectionType = "messaging"
		}
		return edge, true
	}
	if elem, found := b.late[key]; found && !isClient {
		client := elem.Value.(*half)
		b.lateOrder.Remove(elem)
		delete(b.late, key)
		b.stats.Matched++
		b.learn(httpHost(&client.span))
		return matchedEdge(&client.span, s), true
	}

	if b.order.Len() >= b.maxPending {
		if front := b.order.Front(); front != nil {
			b.remove(front.Value.(*half).key, front)
			b.stats.Evicted++
		}
	}

	// The window runs from arrival, not from the span's start: a span reaches
	// the matcher after its own duration, the SDK's export delay and the
	// collector's batch delay, which together exceed any sensible window.
	h := &half{key: key, span: *s, isClient: isClient, viaLink: viaLink, deadline: b.now().Add(b.window)}
	b.pending[key] = b.order.PushBack(h)
	return model.Edge{}, false
}

// Expire releases spans whose window has closed.
//
// An unmatched client span is not always a lost edge: a database, a broker or a
// third-party API has no span of its own, and that call is real. Where the peer
// can be named, the edge is inferred; where it cannot, the span is dropped
// rather than inventing a node.
func (b *Builder) Expire(now time.Time) []model.Edge {
	b.mu.Lock()
	defer b.mu.Unlock()

	var edges []model.Edge

	// The list is in arrival order and so is every deadline, but a wall clock
	// can step backwards; scanning it all keeps a step from stranding spans.
	// MaxPending bounds the length, which bounds this walk.
	for elem := b.order.Front(); elem != nil; {
		next := elem.Next()
		h := elem.Value.(*half)
		if now.Before(h.deadline) {
			elem = next
			continue
		}

		b.remove(h.key, elem)
		if edge, ok := b.inferredEdge(&h.span, h.isClient, now); ok {
			b.stats.Inferred++
			edges = append(edges, edge)
		} else if h.isClient && !h.viaLink {
			b.holdLate(h, now)
		} else {
			b.stats.Dropped++
		}
		elem = next
	}

	// Same deadline for every late half, so the list is in deadline order.
	// A late half whose host no service answered for in all that time was a
	// call to a third party; it is drawn now, at its own timestamp.
	for elem := b.lateOrder.Front(); elem != nil && !now.Before(elem.Value.(*half).deadline); elem = b.lateOrder.Front() {
		h := elem.Value.(*half)
		b.lateOrder.Remove(elem)
		delete(b.late, h.key)
		if edge, ok := b.thirdPartyEdge(&h.span); ok {
			b.stats.Inferred++
			edges = append(edges, edge)
		} else {
			b.stats.Dropped++
		}
	}

	return edges
}

// holdLate keeps an unmatched caller for lateWindow more. The caller holds the lock.
func (b *Builder) holdLate(h *half, now time.Time) {
	if b.lateOrder.Len() >= b.maxPending {
		front := b.lateOrder.Front()
		b.lateOrder.Remove(front)
		delete(b.late, front.Value.(*half).key)
		b.stats.Dropped++
	}
	h.deadline = now.Add(lateWindow)
	b.late[h.key] = b.lateOrder.PushBack(h)
}

// Pending reports how many spans are waiting for a counterpart.
func (b *Builder) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.order.Len()
}

func (b *Builder) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

func (b *Builder) remove(key pairKey, elem *list.Element) {
	b.order.Remove(elem)
	delete(b.pending, key)
}

// callKeys derives the join keys for a span: none when it cannot take part in
// a call, one for an ordinary call, and one per link for a consumer that was
// handed its messages by link rather than as their child.
//
// A root span has no caller and an internal span is not a call, so neither is
// retained: holding them would fill the window with spans that can never match.
// A consumer's links are the exception. It waits under each of them as well as
// under its parent, because a parent is not always the call: confluent-kafka
// starts the processing span under the consumer's own poll span and reaches
// the producer only by link. A link to the parent itself is the same call and
// is not held twice.
func callKeys(s *model.Span) (keys []joinKey, isClient bool) {
	switch s.Kind {
	case model.KindClient, model.KindProducer:
		if s.SpanID.IsZero() {
			return nil, false
		}
		return []joinKey{{pairKey: pairKey{trace: s.TraceID, span: s.SpanID}}}, true
	case model.KindServer, model.KindConsumer:
		parent := pairKey{trace: s.TraceID, span: s.ParentSpanID}
		if !s.ParentSpanID.IsZero() {
			keys = append(keys, joinKey{pairKey: parent})
		}
		if s.Kind != model.KindConsumer {
			return keys, false
		}
		links := 0
		for _, link := range s.Links {
			key := pairKey{trace: link.TraceID, span: link.SpanID}
			if link.SpanID.IsZero() || key == parent || links == maxLinks {
				continue
			}
			keys = append(keys, joinKey{pairKey: key, viaLink: true})
			links++
		}
		return keys, false
	default:
		return nil, false
	}
}

// matchedEdge builds the edge for a completed call.
//
// Timing comes from the client side on purpose: the caller's duration includes
// the network and queueing the callee cannot see, and that latency belongs to
// the edge.
func matchedEdge(client, server *model.Span) model.Edge {
	env := client.DeploymentEnv
	if env == "" {
		env = server.DeploymentEnv
	}
	return model.Edge{
		Timestamp:       client.Timestamp,
		ClientService:   client.ServiceName,
		ServerService:   server.ServiceName,
		ClientOperation: client.Name,
		ServerOperation: server.Name,
		ConnectionType:  client.ConnectionType(),
		DeploymentEnv:   env,
		DurationNS:      client.DurationNS,
		IsError:         client.IsError() || server.IsError(),
		// The client's view, not the server's. A server that answered in two
		// seconds did not time out; the caller that gave up at one second did,
		// and the edge is the caller's experience of the call.
		IsTimeout: client.IsTimeout(),
		TraceID:   client.TraceID,
	}
}

// learn records a name an instrumented service answered under. The caller
// holds the lock. Bounded like everything else here: past maxPending names the
// set stops growing, which only means a new host waits out the late hold.
func (b *Builder) learn(name string) {
	if name != "" && len(b.answered) < b.maxPending {
		b.answered[name] = struct{}{}
	}
}

// inferredEdge builds the edge for a client span whose peer never reported, at
// the window. An HTTP host is named only once it is a known third party:
// given up on for a late hold's worth of time with no service answering for
// it. Until then the span is held late, and thirdPartyEdge decides. The
// caller holds the lock.
func (b *Builder) inferredEdge(s *model.Span, isClient bool, now time.Time) (model.Edge, bool) {
	if !isClient {
		return model.Edge{}, false
	}
	peer := peerName(s)
	if host := httpHost(s); peer == "" && host != "" {
		if _, service := b.answered[host]; !service {
			first, seen := b.unanswered[host]
			if !seen && len(b.unanswered) < b.maxPending {
				b.unanswered[host] = now
			}
			if seen && now.Sub(first) >= lateWindow {
				peer = host
			}
		}
	}
	if peer == "" {
		return model.Edge{}, false
	}
	return edgeTo(s, peer), true
}

// thirdPartyEdge is the edge for a late half whose HTTP host no service
// answered for during its hold. The caller holds the lock.
func (b *Builder) thirdPartyEdge(s *model.Span) (model.Edge, bool) {
	host := httpHost(s)
	if host == "" {
		return model.Edge{}, false
	}
	if _, service := b.answered[host]; service {
		return model.Edge{}, false
	}
	return edgeTo(s, host), true
}

func edgeTo(s *model.Span, peer string) model.Edge {
	return model.Edge{
		Timestamp:       s.Timestamp,
		ClientService:   s.ServiceName,
		ServerService:   peer,
		ClientOperation: s.Name,
		ServerOperation: peerOperation(s),
		ConnectionType:  s.ConnectionType(),
		DeploymentEnv:   s.DeploymentEnv,
		DurationNS:      s.DurationNS,
		IsError:         s.IsError(),
		IsTimeout:       s.IsTimeout(),
		TraceID:         s.TraceID,
	}
}

// peerName names the far side of an unmatched call, or returns "" when the span
// carries no trustworthy name.
//
// A database or a broker is named by its address before its engine: two
// PostgreSQL servers are two nodes, and naming both "postgresql" merged their
// callers into one. The engine is the name only when no address was recorded.
//
// An HTTP host is not named here. `payment.internal` and `payment` would be two
// nodes for one service, so a host is a name only once no instrumented service
// has ever answered for it (Builder.inferredEdge). peerNameExpr in the
// ClickHouse store and migration 023 resolve names the same way.
func peerName(s *model.Span) string {
	if s.PeerService != "" {
		return s.PeerService
	}
	switch s.ConnectionType() {
	case "db":
		return orElse(s.NetPeerName, s.DBSystem)
	case "messaging":
		return orElse(s.NetPeerName, s.MessagingSystem)
	case "grpc":
		return s.RPCService
	default:
		return ""
	}
}

// httpHost is the host an HTTP call went to: server.address, or the URL's host
// where only the older http.url was recorded. Empty for anything not HTTP.
func httpHost(s *model.Span) string {
	if s.ConnectionType() != "http" {
		return ""
	}
	if s.NetPeerName != "" {
		return s.NetPeerName
	}
	if u, err := url.Parse(s.HTTPURL); err == nil {
		return u.Hostname()
	}
	return ""
}

func orElse(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// peerOperation names what was invoked on the peer, falling back to the span
// name when the instrumentation recorded nothing more specific.
func peerOperation(s *model.Span) string {
	for _, candidate := range []string{s.DBOperation, s.MessagingOperation, s.RPCMethod, s.HTTPRoute} {
		if candidate != "" {
			return candidate
		}
	}
	return s.Name
}
