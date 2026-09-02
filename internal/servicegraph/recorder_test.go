package servicegraph_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/servicegraph"
)

// fakeEdgeSink records what the recorder tried to store.
type fakeEdgeSink struct {
	mu    sync.Mutex
	edges []model.Edge
	calls int
	err   error
}

func (f *fakeEdgeSink) WriteEdges(_ context.Context, edges []model.Edge) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return f.err
	}
	f.edges = append(f.edges, edges...)
	return nil
}

func (f *fakeEdgeSink) snapshot() ([]model.Edge, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.Edge(nil), f.edges...), f.calls
}

func newRecorder(t *testing.T, sink servicegraph.EdgeSink) *servicegraph.Recorder {
	t.Helper()
	r, err := servicegraph.NewRecorder(servicegraph.RecorderOptions{
		Builder: newBuilder(t),
		Edges:   sink,
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	return r
}

func TestRecorder_StoresEdgesCompletedByABatch(t *testing.T) {
	sink := &fakeEdgeSink{}
	r := newRecorder(t, sink)

	client := clientSpan(1, 0xA)
	server := serverSpan(1, 0xB, 0xA)
	if err := r.WriteSpans(context.Background(), []model.Span{client, server}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}

	edges, _ := sink.snapshot()
	if len(edges) != 1 {
		t.Fatalf("stored %d edges, want 1", len(edges))
	}
	if edges[0].ServerService != "payment" {
		t.Errorf("ServerService = %q, want payment", edges[0].ServerService)
	}
}

func TestRecorder_ExpireStoresInferredEdges(t *testing.T) {
	sink := &fakeEdgeSink{}
	r := newRecorder(t, sink)

	db := clientSpan(1, 0xA)
	db.HTTPMethod = ""
	db.DBSystem = "postgresql"
	if err := r.WriteSpans(context.Background(), []model.Span{db}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}
	if edges, _ := sink.snapshot(); len(edges) != 0 {
		t.Fatalf("stored %d edges before expiry, want 0", len(edges))
	}

	r.Expire(context.Background(), base.Add(time.Minute))

	edges, _ := sink.snapshot()
	if len(edges) != 1 || edges[0].ServerService != "postgresql" {
		t.Fatalf("after expiry: %+v", edges)
	}
}

func TestRecorder_SkipsTheSinkWhenNoEdgeCompleted(t *testing.T) {
	sink := &fakeEdgeSink{}
	r := newRecorder(t, sink)

	lonely := clientSpan(1, 0xA)
	if err := r.WriteSpans(context.Background(), []model.Span{lonely}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}
	r.Expire(context.Background(), base)

	if _, calls := sink.snapshot(); calls != 0 {
		t.Errorf("sink called %d times with nothing to write", calls)
	}
}

// The graph is derived data. Failing the batch would send spans that ClickHouse
// already accepted back through the WAL and store them twice, so a lost edge
// must never cost a span.
func TestRecorder_SinkFailureDoesNotFailTheBatch(t *testing.T) {
	sink := &fakeEdgeSink{err: errors.New("clickhouse is down")}
	r := newRecorder(t, sink)

	client := clientSpan(1, 0xA)
	server := serverSpan(1, 0xB, 0xA)
	if err := r.WriteSpans(context.Background(), []model.Span{client, server}); err != nil {
		t.Fatalf("WriteSpans returned %v, want nil", err)
	}
	if got := r.Stats().WriteFailures; got != 1 {
		t.Errorf("WriteFailures = %d, want 1", got)
	}
	if got := r.Stats().EdgesLost; got != 1 {
		t.Errorf("EdgesLost = %d, want 1", got)
	}
}

func TestRecorder_StatsCountStoredEdges(t *testing.T) {
	sink := &fakeEdgeSink{}
	r := newRecorder(t, sink)

	client := clientSpan(1, 0xA)
	server := serverSpan(1, 0xB, 0xA)
	if err := r.WriteSpans(context.Background(), []model.Span{client, server}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}
	if got := r.Stats().EdgesWritten; got != 1 {
		t.Errorf("EdgesWritten = %d, want 1", got)
	}
}

func TestNewRecorder_RejectsMissingCollaborators(t *testing.T) {
	if _, err := servicegraph.NewRecorder(servicegraph.RecorderOptions{Edges: &fakeEdgeSink{}}); err == nil {
		t.Error("NewRecorder without a Builder returned no error")
	}
	if _, err := servicegraph.NewRecorder(servicegraph.RecorderOptions{Builder: newBuilder(t)}); err == nil {
		t.Error("NewRecorder without an EdgeSink returned no error")
	}
}
