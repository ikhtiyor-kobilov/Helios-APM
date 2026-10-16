package sampler

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

type fakeConsumer struct {
	spans []model.Span
	err   error
}

func (f *fakeConsumer) Push(spans []model.Span) error {
	if f.err != nil {
		return f.err
	}
	f.spans = append(f.spans, spans...)
	return nil
}

func (f *fakeConsumer) traces() map[model.TraceID]int {
	out := map[model.TraceID]int{}
	for _, s := range f.spans {
		out[s.TraceID]++
	}
	return out
}

var base = time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)

// clock is stepped by hand: a sampler whose decisions depend on wall time is a
// sampler whose tests are flaky.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time       { return c.now }
func (c *clock) step(d time.Duration) { c.now = c.now.Add(d) }

func traceID(n int) model.TraceID {
	var id model.TraceID
	id[0] = byte(n)
	id[1] = byte(n >> 8)
	return id
}

func trace(n int, service, op string, duration time.Duration, failed bool) []model.Span {
	root := model.Span{
		Timestamp: base,
		TraceID:   traceID(n),
		// The low byte alone would be zero for n=1024, and a zero span id is
		// how OTLP spells "root" — the child would then look like a second
		// root of its own trace.
		SpanID:      model.SpanID{byte(n) | 1, byte(n >> 8)},
		ServiceName: service,
		Name:        op,
		Kind:        model.KindServer,
		DurationNS:  uint64(duration),
	}
	child := root
	child.SpanID = model.SpanID{byte(n) | 1, byte(n >> 8), 2}
	child.ParentSpanID = root.SpanID
	child.Name = op + " child"
	if failed {
		root.StatusCode = model.StatusError
		child.StatusCode = model.StatusError
	}
	return []model.Span{root, child}
}

func newSampler(t *testing.T, next Consumer, c *clock, opts Options) *Sampler {
	t.Helper()
	opts.Next = next
	opts.Now = c.Now
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Window == 0 {
		opts.Window = time.Second
	}
	s, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// warm pushes enough boring traces that the learned threshold and the rare
// counter are both past their minimums, and drains what they produced.
//
// It ticks twice: a threshold is refreshed from the observations of earlier
// ticks, so the tick that records the last observation is not the one that can
// act on it.
func warm(t *testing.T, s *Sampler, c *clock, next *fakeConsumer, service, op string, n int) {
	t.Helper()
	for i := range n {
		if err := s.Push(trace(1000+i, service, op, 10*time.Millisecond, false)); err != nil {
			t.Fatalf("Push: %v", err)
		}
	}
	c.step(2 * time.Second)
	if err := s.Tick(); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	c.step(2 * time.Second)
	if err := s.Tick(); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	next.spans = nil
}

func TestErrorTracesSurviveAProbabilityOfZero(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	if err := s.Push(trace(1, "checkout", "GET /cart", 10*time.Millisecond, true)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()

	if got := next.traces()[traceID(1)]; got != 2 {
		t.Fatalf("kept %d spans of the failed trace, want both", got)
	}
	if policy := next.spans[0].Attributes[PolicyAttribute]; policy != PolicyError {
		t.Errorf("policy = %q, want %q", policy, PolicyError)
	}
	if s.Stats().ByPolicy[PolicyError] != 1 {
		t.Errorf("stats = %+v, want one error-kept trace", s.Stats())
	}
}

func TestOrdinaryTracesAreDroppedAtAProbabilityOfZero(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	if err := s.Push(trace(1, "checkout", "GET /cart", 10*time.Millisecond, false)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()

	if len(next.spans) != 0 {
		t.Fatalf("kept %d spans of a boring trace", len(next.spans))
	}
	if s.Stats().SpansDropped == 0 {
		t.Error("a dropped trace was not counted, which is how data loss becomes invisible")
	}
}

// The slow threshold is learned rather than configured: a millisecond number
// set once is wrong the day after, and nobody revisits it.
func TestSlowTracesAreKeptAgainstALearnedThreshold(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	if err := s.Push(trace(1, "checkout", "GET /cart", 5*time.Second, false)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()

	if len(next.spans) == 0 {
		t.Fatal("the slowest trace by two orders of magnitude was dropped")
	}
	if policy := next.spans[0].Attributes[PolicyAttribute]; policy != PolicySlow {
		t.Errorf("policy = %q, want %q", policy, PolicySlow)
	}
}

// A threshold learned from four requests is not a threshold. Until the
// distribution is real, the policy must not fire.
func TestSlowPolicyWaitsForEnoughObservations(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	// Well past the rare threshold, well short of the observation minimum.
	for i := range rareThreshold + 2 {
		if err := s.Push(trace(100+i, "checkout", "GET /cart", 10*time.Millisecond, false)); err != nil {
			t.Fatalf("Push: %v", err)
		}
	}
	c.step(2 * time.Second)
	s.Tick()
	next.spans = nil

	if err := s.Push(trace(1, "checkout", "GET /cart", 5*time.Second, false)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()

	if len(next.spans) != 0 {
		t.Fatalf("a threshold was applied from %d observations", rareThreshold+2)
	}
}

// The first traces of an endpoint nobody has seen are worth more than the ten
// thousandth of one everybody has.
func TestRareOperationsAreKept(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	if err := s.Push(trace(1, "checkout", "POST /refund", 10*time.Millisecond, false)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()

	if len(next.spans) == 0 {
		t.Fatal("the first trace of a new operation was dropped")
	}
	if policy := next.spans[0].Attributes[PolicyAttribute]; policy != PolicyRare {
		t.Errorf("policy = %q, want %q", policy, PolicyRare)
	}
}

func TestProbabilityOneKeepsEverything(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 1, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	for i := range 20 {
		if err := s.Push(trace(i, "checkout", "GET /cart", 10*time.Millisecond, false)); err != nil {
			t.Fatalf("Push: %v", err)
		}
	}
	c.step(2 * time.Second)
	s.Tick()

	if got := len(next.traces()); got != 20 {
		t.Fatalf("kept %d traces of 20", got)
	}
}

// A trace does not arrive in one batch, and the span that proves it failed is
// often the last one. Nothing may be decided before the window closes.
func TestSpansOfOneTraceAreDecidedTogether(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Window: time.Second, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	spans := trace(1, "checkout", "GET /cart", 10*time.Millisecond, false)
	if err := s.Push(spans[:1]); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// Half a window later: still open, nothing decided.
	c.step(500 * time.Millisecond)
	s.Tick()
	if len(next.spans) != 0 {
		t.Fatal("a trace was decided before its window closed")
	}

	failing := spans[1]
	failing.StatusCode = model.StatusError
	if err := s.Push([]model.Span{failing}); err != nil {
		t.Fatalf("Push: %v", err)
	}

	c.step(2 * time.Second)
	s.Tick()

	if got := next.traces()[traceID(1)]; got != 2 {
		t.Fatalf("kept %d spans, want the whole trace the late error saved", got)
	}
}

// A span arriving after its trace was decided must follow that decision, or a
// kept trace loses its tail and a dropped one leaks a fragment.
func TestLateSpansFollowTheDecisionAlreadyMade(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})

	warm(t, s, c, next, "checkout", "GET /cart", minObservations)

	kept := trace(1, "checkout", "GET /cart", 10*time.Millisecond, true)
	dropped := trace(2, "checkout", "GET /cart", 10*time.Millisecond, false)
	if err := s.Push(append(kept, dropped...)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	c.step(2 * time.Second)
	s.Tick()
	next.spans = nil

	late := kept[0]
	late.SpanID = model.SpanID{9}
	lateDropped := dropped[0]
	lateDropped.SpanID = model.SpanID{8}
	if err := s.Push([]model.Span{late, lateDropped}); err != nil {
		t.Fatalf("Push: %v", err)
	}

	if len(next.spans) != 1 || next.spans[0].TraceID != traceID(1) {
		t.Fatalf("late spans = %+v, want only the one belonging to the kept trace", next.spans)
	}
	if s.Stats().LateSpans != 2 {
		t.Errorf("late spans counted = %d, want 2", s.Stats().LateSpans)
	}
}

// Under pressure the sampler must decide sooner with less information rather
// than lose traces: the alternative is silent data loss at exactly the moment
// the data matters.
func TestABufferAtCapacityDecidesTheOldestTraceEarly(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 1, MaxTraces: 4, Window: time.Hour, Rand: func() float64 { return 0 }})

	for i := range 6 {
		if err := s.Push(trace(i, "checkout", "GET /cart", 10*time.Millisecond, false)); err != nil {
			t.Fatalf("Push: %v", err)
		}
		c.step(time.Millisecond)
	}

	if s.Stats().Forced == 0 {
		t.Fatal("nothing was forced; the buffer grew past its cap instead")
	}
	if got := len(next.traces()); got == 0 {
		t.Fatal("a forced decision produced no output")
	}
	if buffered := s.Stats().Buffered; buffered > 4 {
		t.Errorf("buffered = %d, want no more than the cap of 4", buffered)
	}
}

// One service must not be able to consume the whole pipeline: the
// probabilistic policy is scaled down until its budget is met.
func TestTheBudgetThrottlesANoisyService(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{
		Probability:         1,
		PerServiceRateLimit: 10,
		// A fixed draw turns the probability into a threshold: rounds keep
		// everything until the multiplier falls below it, then nothing.
		Rand: func() float64 { return 0.1 },
	})

	warm(t, s, c, next, "loud", "GET /", minObservations)

	push := func(offset int) int {
		next.spans = nil
		for i := range 100 {
			if err := s.Push(trace(offset+i, "loud", "GET /", 10*time.Millisecond, false)); err != nil {
				t.Fatalf("Push: %v", err)
			}
		}
		c.step(time.Second)
		s.Tick()
		return len(next.spans)
	}

	first := push(10_000)
	var last int
	for round := range 8 {
		last = push(20_000 + round*1000)
	}

	if first == 0 {
		t.Fatal("the first round kept nothing, so there is no throttling to observe")
	}
	if last >= first {
		t.Fatalf("kept %d spans after eight rounds over budget, having kept %d at the start", last, first)
	}
}

// A sampler that swallows a downstream failure turns backpressure into data
// loss nobody is told about.
func TestAFullPipelineIsReportedNotSwallowed(t *testing.T) {
	next := &fakeConsumer{err: errors.New("ring buffer full")}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 1, Rand: func() float64 { return 0 }})

	if err := s.Push(trace(1, "checkout", "GET /cart", 10*time.Millisecond, true)); err != nil {
		t.Fatalf("Push into the buffer must not fail: %v", err)
	}
	c.step(2 * time.Second)

	if err := s.Tick(); err == nil {
		t.Fatal("a rejected flush was reported as success")
	}
}

func TestNewRejectsAnImpossibleConfiguration(t *testing.T) {
	if _, err := New(Options{Probability: 0.5}); err == nil {
		t.Error("a sampler with nowhere to send kept spans was accepted")
	}
	if _, err := New(Options{Next: &fakeConsumer{}, Probability: 2}); err == nil {
		t.Error("a probability above one was accepted")
	}
	if _, err := New(Options{Next: &fakeConsumer{}, Probability: -1}); err == nil {
		t.Error("a negative probability was accepted")
	}
}

// Drain is what shutdown calls: whatever is still buffered gets a decision
// rather than being thrown away with the process.
func TestDrainDecidesEverythingStillHeld(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 1, Window: time.Hour, Rand: func() float64 { return 0 }})

	if err := s.Push(trace(1, "checkout", "GET /cart", 10*time.Millisecond, false)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if len(next.spans) != 0 {
		t.Fatal("the trace was flushed before its window closed")
	}

	if err := s.Drain(); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if len(next.spans) != 2 {
		t.Fatalf("drained %d spans, want the whole buffered trace", len(next.spans))
	}
	if s.Stats().Buffered != 0 {
		t.Errorf("buffered = %d after a drain", s.Stats().Buffered)
	}
}

// A diagnostic session keeps every trace of its transaction, at a probability
// of zero and against a spent budget, until it ends — and names the trace's
// entry point the way the transaction list does.
func TestADiagnosticSessionKeepsEveryTraceOfItsTransactionUntilItEnds(t *testing.T) {
	next := &fakeConsumer{}
	c := &clock{now: base}
	s := newSampler(t, next, c, Options{Probability: 0, Rand: func() float64 { return 0.99 }})
	warm(t, s, c, next, "checkout", "GET /orders/1", minObservations)
	// A second operation past the rare counter, so it is the coin that drops
	// it and not the session that fails to.
	for i := range rareThreshold {
		_ = s.Push(trace(3000+i, "checkout", "GET /cart", 10*time.Millisecond, false))
	}
	c.step(2 * time.Second)
	_ = s.Tick()
	next.spans = nil

	s.SetDiagnosticSessions([]model.DiagnosticSession{
		{Service: "checkout", Transaction: "GET /orders/{id}", StartsAt: c.now, EndsAt: c.now.Add(time.Minute)},
		// Another service's transaction of the same name is not this one.
		{Service: "billing", Transaction: "GET /cart", StartsAt: c.now, EndsAt: c.now.Add(time.Minute)},
	})

	_ = s.Push(trace(1, "checkout", "GET /orders/8412", 10*time.Millisecond, false))
	_ = s.Push(trace(2, "checkout", "GET /cart", 10*time.Millisecond, false))
	c.step(2 * time.Second)
	_ = s.Tick()

	kept := next.traces()
	if kept[traceID(1)] != 2 || kept[traceID(2)] != 0 {
		t.Fatalf("kept %v, want only the session's trace, whole", kept)
	}
	if policy := next.spans[0].Attributes[PolicyAttribute]; policy != PolicyDiagnostic {
		t.Errorf("policy = %q, want %q", policy, PolicyDiagnostic)
	}

	// Past its end the coin decides again.
	next.spans = nil
	c.step(time.Minute)
	_ = s.Push(trace(3, "checkout", "GET /orders/1", 10*time.Millisecond, false))
	c.step(2 * time.Second)
	_ = s.Tick()
	if len(next.spans) != 0 {
		t.Fatalf("an ended session still kept %d spans", len(next.spans))
	}
}
