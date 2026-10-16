// Package sampler decides which traces are worth keeping.
//
// The decision is made at the tail — after a trace is complete — rather than
// at the head, where the SDK decides before anything is known. Head sampling
// at 10% throws away 90% of the errors and 90% of the outliers along with 90%
// of the identical successful requests nobody will ever open. Tail sampling
// keeps the first two and drops the third, which is the only version of
// sampling an operator can be asked to accept.
//
// The cost is memory and latency: spans are held for an assembly window, and a
// trace that is still arriving when the buffer fills is decided early. Both
// are bounded on purpose — under pressure this degrades to "decides sooner
// with less information", never to "loses traces".
package sampler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Policy names, as they appear on a kept span and in the counters.
const (
	PolicyError         = "error"
	PolicySlow          = "slow"
	PolicyRare          = "rare"
	PolicyProbabilistic = "probabilistic"
	// PolicyDiagnostic is a trace kept because somebody asked for every
	// trace of its transaction for a while (model.DiagnosticSession).
	PolicyDiagnostic = "diagnostic"

	// PolicyAttribute records why a trace survived. Without it a kept trace
	// looks like every other trace, and "why am I seeing this one" has no
	// answer — which is how people stop trusting a sampler.
	PolicyAttribute = "helios.sampling.policy"
)

const (
	defaultWindow    = 5 * time.Second
	defaultMaxTraces = 10_000
	// rareThreshold is how many traces of a (service, operation) are kept
	// unconditionally. The first traces of a new endpoint are the ones
	// somebody is waiting for; the ten-thousandth is not.
	rareThreshold = 5
	// minObservations is how much history the learned slow threshold needs
	// before it fires. A p95 of four requests is not a p95, and applying one
	// would keep whichever trace happened to arrive first.
	minObservations = 50
	// reservoirSize bounds the per-operation duration history. A few hundred
	// samples put the p95 within a few percent, and the memory is per
	// operation, not per trace.
	reservoirSize = 256
	// decisionMemory is how many decided traces are remembered so late spans
	// can follow the decision their trace already got.
	decisionMemory = 8192

	// budgetDecay and budgetRecover move the per-service probability
	// multiplier. Down fast and up slowly: overshooting the budget costs the
	// pipeline, and creeping back costs a few dropped traces.
	budgetDecay   = 0.5
	budgetRecover = 1.5
	minMultiplier = 0.001
)

// Consumer is where kept spans go. pipeline.Ingress implements it, which is
// what lets the sampler be inserted by wrapping the collector's existing
// consumer and changing nothing else.
type Consumer interface {
	Push(spans []model.Span) error
}

// Options configures a Sampler.
type Options struct {
	Next Consumer
	// Window is how long a trace stays open for late spans.
	Window time.Duration
	// Probability is the keep rate for traces no policy claimed.
	Probability float64
	// PerServiceRateLimit is a budget in kept spans per second per service.
	// Zero disables the feedback loop, which is what an instance that wants a
	// flat probability asks for.
	PerServiceRateLimit int
	// MaxTraces bounds the buffer.
	MaxTraces int

	Logger *slog.Logger
	Now    func() time.Time
	// Rand returns a number in [0,1). Injectable so a test is not a coin
	// toss.
	Rand func() float64
}

// Stats is what the sampler reports about itself. A sampler whose drop rate is
// invisible is a data-loss bug waiting to be blamed on the database.
type Stats struct {
	TracesSeen    uint64
	TracesKept    uint64
	TracesDropped uint64
	SpansKept     uint64
	SpansDropped  uint64
	LateSpans     uint64
	// Forced counts traces decided before their window closed because the
	// buffer was full.
	Forced   uint64
	Buffered int
	ByPolicy map[string]uint64
}

type pending struct {
	spans        []model.Span
	firstSeen    time.Time
	hasError     bool
	rootDuration uint64
	service      string
	operation    string
}

type opStats struct {
	seen uint64
	// durations is a reservoir with a cycling cursor rather than a growing
	// slice: the recent distribution is what a threshold should follow, and a
	// service that changes shape after a deploy must not be judged against
	// last week.
	durations []uint64
	cursor    int
	threshold uint64
}

type budget struct {
	multiplier float64
	keptSpans  int
	lastTick   time.Time
}

// Sampler buffers spans by trace and decides each trace once.
type Sampler struct {
	next        Consumer
	window      time.Duration
	probability float64
	rateLimit   int
	maxTraces   int
	logger      *slog.Logger
	now         func() time.Time
	random      func() float64

	mu         sync.Mutex
	traces     map[model.TraceID]*pending
	ops        map[string]*opStats
	budgets    map[string]*budget
	decided    map[model.TraceID]bool
	decayOrder []model.TraceID
	stats      Stats
	// sessions are the diagnostic sessions in force, by service and
	// normalized transaction name, each with its window.
	sessions map[string][]model.DiagnosticSession
}

// New validates the configuration and returns a sampler.
func New(opts Options) (*Sampler, error) {
	if opts.Next == nil {
		return nil, errors.New("sampler: a downstream consumer is required")
	}
	if opts.Probability < 0 || opts.Probability > 1 {
		return nil, fmt.Errorf("sampler: probability must be between 0 and 1, got %v", opts.Probability)
	}
	if opts.Window <= 0 {
		opts.Window = defaultWindow
	}
	if opts.MaxTraces <= 0 {
		opts.MaxTraces = defaultMaxTraces
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Rand == nil {
		opts.Rand = rand.Float64
	}

	return &Sampler{
		next:        opts.Next,
		window:      opts.Window,
		probability: opts.Probability,
		rateLimit:   opts.PerServiceRateLimit,
		maxTraces:   opts.MaxTraces,
		logger:      opts.Logger,
		now:         opts.Now,
		random:      opts.Rand,
		traces:      make(map[model.TraceID]*pending),
		ops:         make(map[string]*opStats),
		budgets:     make(map[string]*budget),
		decided:     make(map[model.TraceID]bool, decisionMemory),
		stats:       Stats{ByPolicy: map[string]uint64{}},
	}, nil
}

// Push buffers spans until their traces are decided.
//
// It returns an error only for spans it forwards immediately — the late ones —
// because everything else has not been offered downstream yet. Buffering can
// therefore not fail, which is deliberate: the receiver's backpressure must
// mean "the pipeline is full", not "the sampler is thinking".
func (s *Sampler) Push(spans []model.Span) error {
	if len(spans) == 0 {
		return nil
	}

	s.mu.Lock()
	var late []model.Span
	for _, span := range spans {
		if keep, decided := s.decided[span.TraceID]; decided {
			s.stats.LateSpans++
			if keep {
				late = append(late, span)
			} else {
				s.stats.SpansDropped++
			}
			continue
		}
		s.buffer(span)
	}

	forced := s.evictOverflow()
	s.mu.Unlock()

	if len(late) > 0 {
		if err := s.next.Push(late); err != nil {
			return fmt.Errorf("sampler: forward late spans: %w", err)
		}
		s.mu.Lock()
		s.stats.SpansKept += uint64(len(late))
		s.mu.Unlock()
	}

	return s.flush(forced)
}

// buffer adds one span to its trace. Callers hold the lock.
func (s *Sampler) buffer(span model.Span) {
	p, ok := s.traces[span.TraceID]
	if !ok {
		p = &pending{firstSeen: s.now(), service: span.ServiceName, operation: span.Name}
		s.traces[span.TraceID] = p
		s.stats.TracesSeen++
	}

	p.spans = append(p.spans, span)
	if span.StatusCode == model.StatusError {
		p.hasError = true
	}
	// The root's duration is the trace's duration. Until one arrives — it may
	// never, if the entry service is not instrumented — the longest span is
	// the best available answer.
	if span.IsRoot() {
		p.rootDuration = span.DurationNS
		p.service, p.operation = span.ServiceName, span.Name
	} else if p.rootDuration == 0 && span.DurationNS > p.rootDuration {
		p.rootDuration = span.DurationNS
	}
}

// evictOverflow decides the oldest traces while the buffer is over its cap.
// Callers hold the lock.
func (s *Sampler) evictOverflow() []model.Span {
	var out []model.Span
	for len(s.traces) > s.maxTraces {
		var (
			oldestID model.TraceID
			oldest   *pending
		)
		for id, p := range s.traces {
			if oldest == nil || p.firstSeen.Before(oldest.firstSeen) {
				oldestID, oldest = id, p
			}
		}
		if oldest == nil {
			break
		}
		s.stats.Forced++
		out = append(out, s.decide(oldestID, oldest)...)
	}
	return out
}

// Tick decides every trace whose window has closed. Run calls it on a timer;
// a test calls it directly.
func (s *Sampler) Tick() error {
	s.mu.Lock()
	s.refreshThresholds()

	cutoff := s.now().Add(-s.window)
	var keep []model.Span
	for id, p := range s.traces {
		if p.firstSeen.After(cutoff) {
			continue
		}
		keep = append(keep, s.decide(id, p)...)
	}
	s.adjustBudgets()
	s.mu.Unlock()

	return s.flush(keep)
}

// Drain decides everything still held, whatever its age. Shutdown calls it:
// the process is going away and the alternative is throwing the buffer out.
func (s *Sampler) Drain() error {
	s.mu.Lock()
	s.refreshThresholds()
	var keep []model.Span
	for id, p := range s.traces {
		keep = append(keep, s.decide(id, p)...)
	}
	s.mu.Unlock()

	return s.flush(keep)
}

// Run decides traces until the context is cancelled, then drains.
func (s *Sampler) Run(ctx context.Context) {
	// A quarter of the window: often enough that a trace is not held much
	// past its deadline, rarely enough that an idle collector is not spinning.
	interval := s.window / 4
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if err := s.Drain(); err != nil {
				s.logger.Error("sampler drain failed on shutdown", "error", err)
			}
			return
		case <-ticker.C:
			if err := s.Tick(); err != nil {
				// Backpressure, not a bug: the spans stay dropped and the
				// next tick tries again with what has arrived since.
				s.logger.Warn("sampler could not forward kept spans", "error", err)
			}
		}
	}
}

func (s *Sampler) flush(spans []model.Span) error {
	if len(spans) == 0 {
		return nil
	}
	if err := s.next.Push(spans); err != nil {
		return fmt.Errorf("sampler: forward kept spans: %w", err)
	}
	s.mu.Lock()
	s.stats.SpansKept += uint64(len(spans))
	s.mu.Unlock()
	return nil
}

// decide resolves one trace and removes it from the buffer. Callers hold the
// lock; the returned spans are the ones to forward.
func (s *Sampler) decide(id model.TraceID, p *pending) []model.Span {
	delete(s.traces, id)

	stats := s.opStatsFor(p)
	policy, keep := s.policyFor(p, stats)

	// The observation is recorded whatever the decision: a threshold learned
	// only from kept traces would chase itself upwards.
	stats.seen++
	if p.rootDuration > 0 {
		if len(stats.durations) < reservoirSize {
			stats.durations = append(stats.durations, p.rootDuration)
		} else {
			stats.durations[stats.cursor] = p.rootDuration
			stats.cursor = (stats.cursor + 1) % reservoirSize
		}
	}

	s.remember(id, keep)

	if !keep {
		s.stats.TracesDropped++
		s.stats.SpansDropped += uint64(len(p.spans))
		return nil
	}

	s.stats.TracesKept++
	s.stats.ByPolicy[policy]++
	if b := s.budgetFor(p.service); b != nil {
		b.keptSpans += len(p.spans)
	}

	for i := range p.spans {
		if p.spans[i].Attributes == nil {
			p.spans[i].Attributes = make(map[string]string, 1)
		}
		p.spans[i].Attributes[PolicyAttribute] = policy
	}
	return p.spans
}

// SetDiagnosticSessions replaces the diagnostic sessions in force. The
// collector calls it on a timer with what the control plane holds; a session
// that has not started or has ended is kept here and simply does not match,
// so the clock, not the refresh, decides when one stops.
func (s *Sampler) SetDiagnosticSessions(sessions []model.DiagnosticSession) {
	byKey := make(map[string][]model.DiagnosticSession, len(sessions))
	for _, session := range sessions {
		key := session.Service + "\x00" + session.Transaction
		byKey[key] = append(byKey[key], session)
	}
	s.mu.Lock()
	s.sessions = byKey
	s.mu.Unlock()
}

// inSession reports whether a diagnostic session is running for the trace's
// entry point. Callers hold the lock.
func (s *Sampler) inSession(p *pending) bool {
	if len(s.sessions) == 0 {
		return false
	}
	now := s.now()
	for _, session := range s.sessions[p.service+"\x00"+model.TransactionName(p.operation)] {
		if session.ActiveAt(now) {
			return true
		}
	}
	return false
}

// policyFor is the whole decision, in order. First match wins, and the order
// is the priority: an error is worth keeping even if the budget is spent, and
// so is a trace somebody asked for by name — a diagnostic session overrides
// the budget, which is why it always has an end.
func (s *Sampler) policyFor(p *pending, stats *opStats) (string, bool) {
	if p.hasError {
		return PolicyError, true
	}
	if s.inSession(p) {
		return PolicyDiagnostic, true
	}
	if stats.threshold > 0 && p.rootDuration > stats.threshold {
		return PolicySlow, true
	}
	if stats.seen < rareThreshold {
		return PolicyRare, true
	}

	probability := s.probability
	if b := s.budgetFor(p.service); b != nil {
		probability *= b.multiplier
	}
	return PolicyProbabilistic, s.random() < probability
}

func (s *Sampler) opStatsFor(p *pending) *opStats {
	key := p.service + "\x00" + p.operation
	stats, ok := s.ops[key]
	if !ok {
		stats = &opStats{durations: make([]uint64, 0, reservoirSize)}
		s.ops[key] = stats
	}
	return stats
}

func (s *Sampler) budgetFor(service string) *budget {
	if s.rateLimit <= 0 {
		return nil
	}
	b, ok := s.budgets[service]
	if !ok {
		b = &budget{multiplier: 1, lastTick: s.now()}
		s.budgets[service] = b
	}
	return b
}

// refreshThresholds recomputes the learned p95 per operation, once per tick
// rather than once per trace: sorting a reservoir for every decision is the
// only part of this that would show up in a profile.
func (s *Sampler) refreshThresholds() {
	for _, stats := range s.ops {
		if len(stats.durations) < minObservations {
			continue
		}
		sorted := slices.Clone(stats.durations)
		slices.Sort(sorted)
		stats.threshold = sorted[int(0.95*float64(len(sorted)-1))]
	}
}

// adjustBudgets moves each service's multiplier against its kept-span rate.
func (s *Sampler) adjustBudgets() {
	if s.rateLimit <= 0 {
		return
	}
	now := s.now()
	for _, b := range s.budgets {
		elapsed := now.Sub(b.lastTick).Seconds()
		if elapsed <= 0 {
			continue
		}
		rate := float64(b.keptSpans) / elapsed
		switch {
		case rate > float64(s.rateLimit):
			b.multiplier = max(b.multiplier*budgetDecay, minMultiplier)
		case b.multiplier < 1:
			b.multiplier = min(b.multiplier*budgetRecover, 1)
		}
		b.keptSpans = 0
		b.lastTick = now
	}
}

// remember records a decision so late spans can follow it, forgetting the
// oldest once the memory is full. A forgotten trace's late spans are treated
// as a new trace, which is the safe direction: at worst a fragment is kept.
func (s *Sampler) remember(id model.TraceID, keep bool) {
	if _, exists := s.decided[id]; !exists {
		s.decayOrder = append(s.decayOrder, id)
	}
	s.decided[id] = keep

	for len(s.decayOrder) > decisionMemory {
		oldest := s.decayOrder[0]
		s.decayOrder = s.decayOrder[1:]
		delete(s.decided, oldest)
	}
}

// Stats returns a snapshot.
func (s *Sampler) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := s.stats
	out.Buffered = len(s.traces)
	out.ByPolicy = make(map[string]uint64, len(s.stats.ByPolicy))
	for k, v := range s.stats.ByPolicy {
		out.ByPolicy[k] = v
	}
	return out
}
