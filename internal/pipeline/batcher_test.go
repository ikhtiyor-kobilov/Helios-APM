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
