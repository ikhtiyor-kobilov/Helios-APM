// Package servicegraph turns a stream of spans into the edges of a service
// graph.
//
// An edge is a call, and a call is two spans: the client span in the caller and
// the server span in the callee, joined by the server span's parent id. The
// join cannot be done in SQL: the two spans arrive independently, seconds
// apart, from two different processes. It is a streaming match, so it happens
// here — in the collector, in memory, over a bounded window.
package servicegraph

import (
	"container/list"
	"errors"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/model"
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
	deadline time.Time
}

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
	stats   Stats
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
	}, nil
}

// Add offers a span to the matcher and returns any edge it completed.
//
// The return is a slice rather than a single edge so the caller's loop is the
// same whether or not the span closed a call.
func (b *Builder) Add(s *model.Span) []model.Edge {
	key, isClient, ok := callKey(s)
	if !ok {
		return nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if elem, found := b.pending[key]; found {
		other := elem.Value.(*half)
		// Two spans of the same side under one key means duplicate delivery or
		// a span id collision. Keep the one already held; replacing it would
		// make the result depend on arrival order.
		if other.isClient == isClient {
			return nil
		}
		b.remove(key, elem)

		client, server := &other.span, s
		if isClient {
			client, server = s, &other.span
		}
		b.stats.Matched++
		return []model.Edge{matchedEdge(client, server)}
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
	h := &half{key: key, span: *s, isClient: isClient, deadline: b.now().Add(b.window)}
	b.pending[key] = b.order.PushBack(h)
	return nil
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
		if edge, ok := inferredEdge(&h.span, h.isClient); ok {
			b.stats.Inferred++
			edges = append(edges, edge)
		} else {
			b.stats.Dropped++
		}
		elem = next
	}

	return edges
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

// callKey derives the join key for a span, reporting whether the span can take
// part in a call at all.
//
// A root span has no caller and an internal span is not a call, so neither is
// retained: holding them would fill the window with spans that can never match.
func callKey(s *model.Span) (pairKey, bool, bool) {
	switch s.Kind {
	case model.KindClient, model.KindProducer:
		if s.SpanID.IsZero() {
			return pairKey{}, false, false
		}
		return pairKey{trace: s.TraceID, span: s.SpanID}, true, true
	case model.KindServer, model.KindConsumer:
		if s.ParentSpanID.IsZero() {
			return pairKey{}, false, false
		}
		return pairKey{trace: s.TraceID, span: s.ParentSpanID}, false, true
	default:
		return pairKey{}, false, false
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

// inferredEdge builds the edge for a client span whose peer never reported.
func inferredEdge(s *model.Span, isClient bool) (model.Edge, bool) {
	if !isClient {
		return model.Edge{}, false
	}
	peer := peerName(s)
	if peer == "" {
		return model.Edge{}, false
	}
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
	}, true
}

// peerName names the far side of an unmatched call, or returns "" when the span
// carries no trustworthy name.
//
// A hostname is deliberately not a fallback. `payment.internal` and `payment`
// would become two nodes for one service, and a graph that double-counts its
// own services is worse than one missing an edge.
func peerName(s *model.Span) string {
	if s.PeerService != "" {
		return s.PeerService
	}
	switch s.ConnectionType() {
	case "db":
		return s.DBSystem
	case "messaging":
		return s.MessagingSystem
	case "grpc":
		return s.RPCService
	default:
		return ""
	}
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
