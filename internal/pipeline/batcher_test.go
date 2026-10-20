package pipeline

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// recordingSink captures batches and can be made to fail.
type recordingSink struct {
	mu      sync.Mutex
	batches [][]model.Span
	err     error
	calls   int
}

func (s *recordingSink) Write(_ context.Context, spans []model.Span) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return s.err
	}
	batch := make([]model.Span, len(spans))
	copy(batch, spans)
	s.batches = append(s.batches, batch)
	return nil
}

func (s *recordingSink) snapshot() ([][]model.Span, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]model.Span, len(s.batches))
	copy(out, s.batches)
	return out, s.calls
}

func (s *recordingSink) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *recordingSink) total() int {
	batches, _ := s.snapshot()
	n := 0
	for _, b := range batches {
		n += len(b)
	}
	return n
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}

func TestBatcher_FlushesWhenTheBatchIsFull(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 5, MaxDelay: time.Hour,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)

	if err := in.Push(testSpans(5, "checkout")); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return sink.total() == 5 }, "a full batch to flush")

	batches, _ := sink.snapshot()
	if len(batches) != 1 || len(batches[0]) != 5 {
		t.Errorf("batches = %v, want one batch of 5", batches)
	}
}

func TestBatcher_FlushesOnTheDelayEvenWhenTheBatchIsShort(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 1000, MaxDelay: 50 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)

	if err := in.Push(testSpans(2, "checkout")); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return sink.total() == 2 }, "the delay-triggered flush")
}

func TestBatcher_DoesNotCallTheSinkWithAnEmptyBatch(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 10, MaxDelay: 20 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	b.Run(ctx)

	if _, calls := sink.snapshot(); calls != 0 {
		t.Errorf("sink called %d times with nothing buffered", calls)
	}
}

func TestBatcher_ReturnsFailedBatchesToTheWAL(t *testing.T) {
	// A sink outage must not lose spans. The WAL is the retry queue for both
	// overflow and sink failure, which is why there is only one of them.
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	sink.setErr(errors.New("clickhouse is down"))

	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 3, MaxDelay: time.Hour,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)

	if err := in.Push(testSpans(3, "checkout")); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return in.WAL().Size() > 0 }, "the failed batch to reach the WAL")

	if b.Stats().FlushFailures == 0 {
		t.Error("FlushFailures stayed at zero after a sink error")
	}
	if b.Stats().Lost != 0 {
		t.Errorf("Lost = %d; a batch the WAL accepted is not lost", b.Stats().Lost)
	}
}

func TestBatcher_FlushesWhatItHasOnShutdown(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 1000, MaxDelay: time.Hour,
	})

	ctx, cancel := context.WithCancel(context.Background())
	if err := in.Push(testSpans(4, "checkout")); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()

	waitFor(t, func() bool { return b.Stats().Buffered == 4 }, "spans to be buffered")
	cancel()
	<-done

	if sink.total() != 4 {
		t.Errorf("sink received %d spans on shutdown, want 4", sink.total())
	}
}

// hangingSink is a ClickHouse that accepts the connection and never answers:
// every write waits for its context.
type hangingSink struct{}

func (hangingSink) Write(ctx context.Context, _ []model.Span) error {
	<-ctx.Done()
	return ctx.Err()
}

// A shutdown against a hung ClickHouse must not outlast the supervisor's
// grace. Each final write used to get ten seconds of its own, so seven
// batches were seventy seconds and the SIGKILL landed first, taking the
// buffer with it. With one budget for the whole drain, what cannot be written
// in time goes to the WAL, and nothing is lost.
func TestBatcher_ShutdownAgainstAHungSinkSpillsWithinItsBudget(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: hangingSink{}, MaxRecords: 3, MaxDelay: time.Hour,
		ShutdownBudget: 100 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	if err := in.Push(testSpans(20, "checkout")); err != nil {
		t.Fatal(err)
	}
	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the drain against a hung sink outlasted its budget")
	}

	var spilled int
	if err := in.WAL().Replay(func(batch []model.Span) error {
		spilled += len(batch)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if spilled != 20 || b.Stats().Lost != 0 {
		t.Fatalf("WAL holds %d of 20 spans, Lost = %d", spilled, b.Stats().Lost)
	}
}

func TestBatcher_StatsCountFlushedSpans(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 2, MaxDelay: time.Hour,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)

	if err := in.Push(testSpans(6, "checkout")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return b.Stats().Flushed == 6 }, "all spans to flush")

	if got := b.Stats().Batches; got != 3 {
		t.Errorf("Batches = %d, want 3", got)
	}
}

// A batch that failed and came back from the WAL reaches the sink exactly as
// it left — the same records, in the same order, alone — even though new
// records arrived meanwhile. That is what lets the sink recognise the retry by
// its content (ClickHouse's insert_deduplication_token): a replay merged into
// whatever else was in the ring would be a new batch, stored a second time.
func TestBatcher_AReplayedBatchIsFlushedAsItWasWritten(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	sink := &recordingSink{}
	sink.setErr(errors.New("timeout: the insert may have landed"))

	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: sink, MaxRecords: 3, MaxDelay: time.Hour,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()

	failed := testSpans(3, "checkout")
	if err := in.Push(failed); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return in.WAL().Size() > 0 }, "the failed batch to reach the WAL")

	sink.setErr(nil)
	// Something new is waiting in the ring when the replay arrives.
	if err := in.Push(testSpans(2, "cart")); err != nil {
		t.Fatal(err)
	}
	if err := in.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return in.WAL().Size() == 0 }, "the WAL to drain")
	// Shutdown flushes whatever is still accumulating.
	cancel()
	<-done
	if got := sink.total(); got != 5 {
		t.Fatalf("flushed %d spans, want 5", got)
	}

	batches, _ := sink.snapshot()
	var replay []model.Span
	for _, batch := range batches {
		if len(batch) > 0 && batch[0].ServiceName == "checkout" {
			replay = batch
		}
	}
	if len(replay) != len(failed) {
		t.Fatalf("the replay was flushed as %d spans in batches %v, want the original 3 alone", len(replay), batchSizes(batches))
	}
	for i := range failed {
		if replay[i].SpanID != failed[i].SpanID || replay[i].ServiceName != "checkout" {
			t.Fatalf("replay[%d] = %v, want the original batch in its order", i, replay[i].SpanID)
		}
	}
}

func batchSizes(batches [][]model.Span) []int {
	out := make([]int, len(batches))
	for i, b := range batches {
		out[i] = len(b)
	}
	return out
}

// A flush that hangs gives its batch back to the WAL after FlushTimeout. A
// batch held in memory by a write that never returns is lost to the next
// SIGKILL; on disk it survives it, and a retry of an insert that did land
// is dropped by the sink's deduplication.
func TestBatcher_AHungFlushSpillsAfterItsTimeout(t *testing.T) {
	in := newIngress(t, 64, 1<<20)
	b := NewBatcher(BatcherOptions[model.Span]{
		Ingress: in, Sink: hangingSink{}, MaxRecords: 3, MaxDelay: time.Hour, FlushTimeout: 50 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)

	if err := in.Push(testSpans(3, "checkout")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return in.WAL().Size() > 0 }, "the hung batch to reach the WAL")
	if b.Stats().FlushFailures != 1 {
		t.Errorf("FlushFailures = %d, want the one timed-out flush", b.Stats().FlushFailures)
	}
}
