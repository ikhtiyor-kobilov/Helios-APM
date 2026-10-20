package pipeline

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func newIngress(t *testing.T, capacity int, walMax int64) *Ingress[model.Span] {
	t.Helper()
	w := openWAL(t, t.TempDir(), walMax)
	in, err := NewIngress(IngressOptions[model.Span]{Capacity: capacity, WAL: w})
	if err != nil {
		t.Fatalf("NewIngress: %v", err)
	}
	return in
}

// take reads n records off the ring the way the batcher does: a batch at a
// time, handing each batch's slots back as it goes.
func take(t *testing.T, in *Ingress[model.Span], n int, within time.Duration) []model.Span {
	t.Helper()
	var got []model.Span
	deadline := time.After(within)
	for len(got) < n {
		select {
		case batch := <-in.Batches():
			in.Release(len(batch))
			got = append(got, batch...)
		case <-deadline:
			t.Fatalf("got %d of %d records", len(got), n)
		}
	}
	return got
}

func TestIngress_PushDeliversSpansToConsumers(t *testing.T) {
	in := newIngress(t, 16, 1<<20)

	if err := in.Push(testSpans(3, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
	}

	for i, got := range take(t, in, 3, time.Second) {
		if got.ServiceName != "checkout" {
			t.Errorf("span %d from %q", i, got.ServiceName)
		}
	}
}

// One request is one channel operation, not one per record. Moving records
// through the channel one at a time was 43% of the collector's CPU at 2,000
// spans a second: a lock and a 512-byte copy per span.
func TestIngress_ABatchThatFitsTravelsAsOne(t *testing.T) {
	in := newIngress(t, 16, 1<<20)
	if err := in.Push(testSpans(5, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
	}
	select {
	case batch := <-in.Batches():
		if len(batch) != 5 {
			t.Errorf("first batch carries %d records, want all 5", len(batch))
		}
	case <-time.After(time.Second):
		t.Fatal("nothing arrived")
	}
}

// The capacity is counted in records, not batches, and a slot is only free
// again once the consumer has released it — otherwise a burst of large
// requests could hold many times the configured memory.
func TestIngress_CapacityIsRecordsAndFreesOnRelease(t *testing.T) {
	in := newIngress(t, 4, 1<<20)
	if err := in.Push(testSpans(4, "a")); err != nil {
		t.Fatal(err)
	}
	if err := in.Push(testSpans(1, "b")); err != nil {
		t.Fatal(err)
	}
	if got := in.Stats().Spilled; got != 1 {
		t.Fatalf("Spilled = %d with the ring full, want 1", got)
	}

	take(t, in, 4, time.Second)
	if err := in.Push(testSpans(4, "c")); err != nil {
		t.Fatal(err)
	}
	if got := in.Stats().Spilled; got != 1 {
		t.Errorf("Spilled = %d after the ring was released, want still 1", got)
	}
}

func TestIngress_OverflowGoesToTheWALNotTheFloor(t *testing.T) {
	in := newIngress(t, 4, 1<<20)

	// 10 spans into a 4-slot buffer: 6 must land in the WAL.
	if err := in.Push(testSpans(10, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
	}

	if in.WAL().Size() == 0 {
		t.Fatal("nothing reached the WAL; the overflow was dropped")
	}
	if got := in.Stats().Spilled; got != 6 {
		t.Errorf("Spilled = %d, want 6", got)
	}
	if got := in.Stats().Dropped; got != 0 {
		t.Errorf("Dropped = %d, want 0", got)
	}
}

func TestIngress_ReportsOverloadWhenBufferAndWALAreBothFull(t *testing.T) {
	// A 1 KiB WAL fills after a couple of batches; the buffer holds 2 spans.
	in := newIngress(t, 2, 1024)

	var err error
	for i := 0; i < 50 && err == nil; i++ {
		err = in.Push(testSpans(20, "checkout"))
	}

	if !errors.Is(err, ErrOverloaded) {
		t.Fatalf("error = %v, want ErrOverloaded", err)
	}
	if in.Stats().Dropped == 0 {
		t.Error("Dropped stayed at zero even though spans were refused")
	}
}

func TestIngress_DrainMovesWALSpansBackIntoTheBuffer(t *testing.T) {
	in := newIngress(t, 4, 1<<20)
	if err := in.Push(testSpans(10, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// Free the buffer so the drain has somewhere to put the spilled spans.
	take(t, in, 4, time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- in.Drain(ctx) }()

	// The six that overflowed come back as the one batch they were stored
	// as, on the replay queue rather than through the ring.
	select {
	case batch := <-in.Replays():
		if len(batch) != 6 {
			t.Fatalf("replayed a batch of %d, want the stored 6 whole", len(batch))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nothing was replayed")
	}
	if err := <-done; err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if in.WAL().Size() != 0 {
		t.Errorf("WAL still holds %d bytes after a full drain", in.WAL().Size())
	}
}

func TestIngress_DrainGivesUpWhenTheBufferStaysFull(t *testing.T) {
	// Nobody is consuming, so the drain cannot make progress once the replay
	// queue is full. It must return rather than block forever holding the WAL
	// lock, or the receiver would stall behind it.
	in := newIngress(t, 2, 1<<20)
	for range replayQueue + 2 {
		if err := in.Push(testSpans(10, "checkout")); err != nil {
			t.Fatalf("Push: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := in.Drain(ctx)
	elapsed := time.Since(start)

	if err == nil {
		t.Error("Drain reported success even though the buffer never freed")
	}
	if elapsed > 3*time.Second {
		t.Errorf("Drain blocked for %v; it must respect the context", elapsed)
	}
	if in.WAL().Size() == 0 {
		t.Error("WAL was emptied even though the spans were never delivered")
	}
}

func TestIngress_EmptyPushIsANoOp(t *testing.T) {
	in := newIngress(t, 4, 1<<20)
	if err := in.Push(nil); err != nil {
		t.Fatalf("Push(nil): %v", err)
	}
	if in.Stats().Accepted != 0 {
		t.Errorf("Accepted = %d after an empty push", in.Stats().Accepted)
	}
}

func TestIngress_StatsCountAcceptedSpans(t *testing.T) {
	in := newIngress(t, 16, 1<<20)
	if err := in.Push(testSpans(5, "a")); err != nil {
		t.Fatal(err)
	}
	if err := in.Push(testSpans(3, "b")); err != nil {
		t.Fatal(err)
	}

	if got := in.Stats().Accepted; got != 8 {
		t.Errorf("Accepted = %d, want 8", got)
	}
}

func TestIngress_RequiresAWAL(t *testing.T) {
	if _, err := NewIngress(IngressOptions[model.Span]{Capacity: 4}); err == nil {
		t.Error("NewIngress succeeded without a WAL; overflow would be silently dropped")
	}
}
