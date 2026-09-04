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

func TestIngress_PushDeliversSpansToConsumers(t *testing.T) {
	in := newIngress(t, 16, 1<<20)

	if err := in.Push(testSpans(3, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
	}

	for i := 0; i < 3; i++ {
		select {
		case got := <-in.Records():
			if got.ServiceName != "checkout" {
				t.Errorf("span %d from %q", i, got.ServiceName)
			}
		case <-time.After(time.Second):
			t.Fatalf("span %d never arrived", i)
		}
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
	for i := 0; i < 4; i++ {
		<-in.Records()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- in.Drain(ctx) }()

	for i := 0; i < 6; i++ {
		select {
		case <-in.Records():
		case <-time.After(3 * time.Second):
			t.Fatalf("spilled span %d never came back from the WAL", i)
		}
	}
	if err := <-done; err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if in.WAL().Size() != 0 {
		t.Errorf("WAL still holds %d bytes after a full drain", in.WAL().Size())
	}
}

func TestIngress_DrainGivesUpWhenTheBufferStaysFull(t *testing.T) {
	// Nobody is consuming, so the drain cannot make progress. It must return
	// rather than block forever holding the WAL lock, or the receiver would
	// stall behind it.
	in := newIngress(t, 2, 1<<20)
	if err := in.Push(testSpans(10, "checkout")); err != nil {
		t.Fatalf("Push: %v", err)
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
