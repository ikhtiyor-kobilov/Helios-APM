package servicegraph

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// EdgeSink stores completed edges.
type EdgeSink interface {
	WriteEdges(ctx context.Context, edges []model.Edge) error
}

// RecorderOptions configures a Recorder.
type RecorderOptions struct {
	Builder *Builder
	Edges   EdgeSink
	Logger  *slog.Logger
}

// RecorderStats is a snapshot of counters. Every field is monotonic.
type RecorderStats struct {
	EdgesWritten  uint64
	EdgesLost     uint64 // edges a failed write could not store
	WriteFailures uint64
}

// Recorder feeds spans through a Builder and stores the edges that come out.
//
// Its WriteSpans signature matches pipeline.Sink so it can sit in the
// collector's sink chain, but the coupling stops there: this package knows
// nothing about the pipeline or about ClickHouse.
type Recorder struct {
	builder *Builder
	edges   EdgeSink
	logger  *slog.Logger

	written  atomic.Uint64
	lost     atomic.Uint64
	failures atomic.Uint64
}

func NewRecorder(opts RecorderOptions) (*Recorder, error) {
	if opts.Builder == nil {
		return nil, errors.New("servicegraph: Recorder requires a Builder")
	}
	if opts.Edges == nil {
		return nil, errors.New("servicegraph: Recorder requires an EdgeSink")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Recorder{builder: opts.Builder, edges: opts.Edges, logger: opts.Logger}, nil
}

// WriteSpans matches a batch and stores whatever edges it completed.
//
// It always returns nil. The graph is derived data: a batch that already
// reached the span store must not be replayed because an edge insert failed,
// since the replay would double-count the spans. Failures are counted and
// logged instead.
func (r *Recorder) WriteSpans(ctx context.Context, spans []model.Span) error {
	var edges []model.Edge
	for i := range spans {
		edges = append(edges, r.builder.Add(&spans[i])...)
	}
	r.store(ctx, edges)
	return nil
}

// Expire closes the matching window and stores any inferred edges.
func (r *Recorder) Expire(ctx context.Context, now time.Time) {
	r.store(ctx, r.builder.Expire(now))
}

func (r *Recorder) store(ctx context.Context, edges []model.Edge) {
	if len(edges) == 0 {
		return
	}
	if err := r.edges.WriteEdges(ctx, edges); err != nil {
		r.failures.Add(1)
		r.lost.Add(uint64(len(edges)))
		r.logger.Warn("service graph edges dropped", "error", err, "edges", len(edges))
		return
	}
	r.written.Add(uint64(len(edges)))
}

// Builder exposes the matcher so a supervisor can report its counters.
func (r *Recorder) Builder() *Builder { return r.builder }

func (r *Recorder) Stats() RecorderStats {
	return RecorderStats{
		EdgesWritten:  r.written.Load(),
		EdgesLost:     r.lost.Load(),
		WriteFailures: r.failures.Load(),
	}
}
