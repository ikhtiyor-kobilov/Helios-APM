package ingest_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/ingest"
)

type fakeSink struct {
	mu     sync.Mutex
	events []ingest.Event
	err    error
}

func (f *fakeSink) RecordIngest(_ context.Context, events []ingest.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, events...)
	return nil
}

func (f *fakeSink) all() []ingest.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ingest.Event(nil), f.events...)
}

func newRecorder(t *testing.T, sink ingest.Sink) *ingest.Recorder {
	t.Helper()
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour, // the tests flush explicitly
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })
	return r
}

func TestRecorderAggregatesByKeyServiceAndOutcome(t *testing.T) {
	sink := &fakeSink{}
	r := newRecorder(t, sink)

	r.IngestAccepted("abcd1234", []string{"checkout", "cart"}, 2)
	r.IngestAccepted("abcd1234", []string{"checkout"}, 1)
	r.IngestRejected("abcd1234", "malformed OTLP payload")

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	events := sink.all()
	if len(events) != 3 {
		t.Fatalf("got %d rows, want 3: checkout, cart, the rejection, and nothing else", len(events))
	}
	counts := map[string]int64{}
	for _, ev := range events {
		counts[string(ev.Outcome)+"/"+ev.Service] += ev.Count
	}
	if counts["accepted/checkout"] != 2 {
		t.Errorf("checkout accepted = %d, want the two requests folded into one row", counts["accepted/checkout"])
	}
	if counts["accepted/cart"] != 1 {
		t.Errorf("cart accepted = %d, want 1", counts["accepted/cart"])
	}
	if counts["payload_rejected/"] != 1 {
		t.Errorf("payload rejections = %d, want 1", counts["payload_rejected/"])
	}
}

func TestRecorderClearsAfterFlush(t *testing.T) {
	sink := &fakeSink{}
	r := newRecorder(t, sink)

	r.Record(ingest.Event{KeyPrefix: "k", Service: "s", Outcome: ingest.OutcomeAccepted, Count: 3})
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("second Flush: %v", err)
	}

	if got := len(sink.all()); got != 1 {
		t.Fatalf("wrote %d rows, want 1: a second flush must not re-send counters", got)
	}
}

func TestRecorderDropsPastItsKeyLimitRatherThanGrowing(t *testing.T) {
	sink := &fakeSink{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
		MaxKeys:       2,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	for _, service := range []string{"a", "b", "c", "d"} {
		r.Record(ingest.Event{KeyPrefix: "k", Service: service, Outcome: ingest.OutcomeAccepted})
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := len(sink.all()); got != 2 {
		t.Errorf("wrote %d rows, want the 2 the limit allows", got)
	}
}

func TestRecorderWithoutASinkIsUsable(t *testing.T) {
	r := newRecorder(t, nil)
	r.IngestAccepted("k", []string{"s"}, 1)
	if err := r.Flush(context.Background()); err != nil {
		t.Errorf("Flush with no sink = %v, want nil: a collector without a control plane still runs", err)
	}
}

func TestRecorderFlushesOnClose(t *testing.T) {
	sink := &fakeSink{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	r.IngestRejected("k", "boom")
	if err := r.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := len(sink.all()); got != 1 {
		t.Errorf("wrote %d rows on close, want 1", got)
	}
	if err := r.Close(context.Background()); err != nil {
		t.Errorf("second Close = %v, want nil: shutdown paths run twice", err)
	}
}
