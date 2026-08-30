package pipeline

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Sink accepts a batch of spans for storage.
//
// This is the seam the design reserves for a future Kafka producer: everything
// upstream of it is unaware of where spans end up.
type Sink interface {
	WriteSpans(ctx context.Context, spans []model.Span) error
}

// BatcherOptions configures a Batcher.
type BatcherOptions struct {
	Ingress  *Ingress
	Sink     Sink
	MaxSpans int
	MaxDelay time.Duration
	Logger   *slog.Logger
}

// BatcherStats is a snapshot of counters.
type BatcherStats struct {
	Buffered      uint64 // spans currently accumulating
	Flushed       uint64 // spans written to the sink
	Batches       uint64 // successful flushes
	FlushFailures uint64 // sink errors
	Lost          uint64 // spans a failed flush could not return to the WAL
}

// Batcher accumulates spans and writes them to the sink in batches.
//
// ClickHouse rewards few large inserts and punishes many small ones with merge
// pressure, so the batch size is a storage constraint, not a throughput knob.
type Batcher struct {
	ingress  *Ingress
	sink     Sink
	maxSpans int
	maxDelay time.Duration
	logger   *slog.Logger

	buffered      atomic.Uint64
	flushed       atomic.Uint64
	batches       atomic.Uint64
	flushFailures atomic.Uint64
	lost          atomic.Uint64
}

const (
	defaultMaxSpans = 10000
	defaultMaxDelay = time.Second
)

func NewBatcher(opts BatcherOptions) *Batcher {
	if opts.MaxSpans <= 0 {
		opts.MaxSpans = defaultMaxSpans
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = defaultMaxDelay
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}

	return &Batcher{
		ingress:  opts.Ingress,
		sink:     opts.Sink,
		maxSpans: opts.MaxSpans,
		maxDelay: opts.MaxDelay,
		logger:   opts.Logger,
	}
}

// Run consumes spans until ctx is cancelled, then flushes what it holds.
func (b *Batcher) Run(ctx context.Context) {
	batch := make([]model.Span, 0, b.maxSpans)
	ticker := time.NewTicker(b.maxDelay)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		b.flush(ctx, batch)
		batch = batch[:0]
		b.buffered.Store(0)
	}

	for {
		select {
		case span := <-b.ingress.Spans():
			batch = append(batch, span)
			b.buffered.Store(uint64(len(batch)))
			if len(batch) >= b.maxSpans {
				flush()
				ticker.Reset(b.maxDelay)
			}

		case <-ticker.C:
			flush()

		case <-ctx.Done():
			// Drain whatever is already in the buffer so a clean shutdown does
			// not lose accepted spans.
			for {
				select {
				case span := <-b.ingress.Spans():
					batch = append(batch, span)
					if len(batch) >= b.maxSpans {
						b.flushDetached(batch)
						batch = batch[:0]
					}
					continue
				default:
				}
				break
			}
			if len(batch) > 0 {
				b.flushDetached(batch)
			}
			b.buffered.Store(0)
			return
		}
	}
}

func (b *Batcher) flush(ctx context.Context, batch []model.Span) {
	if err := b.sink.WriteSpans(ctx, batch); err != nil {
		b.handleFlushFailure(batch, err)
		return
	}
	b.flushed.Add(uint64(len(batch)))
	b.batches.Add(1)
}

// flushDetached flushes during shutdown, when the run context is already
// cancelled and would cancel the write immediately.
func (b *Batcher) flushDetached(batch []model.Span) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 10*time.Second)
	defer cancel()
	b.flush(ctx, batch)
}

// handleFlushFailure returns a rejected batch to the WAL. The drain loop will
// offer it again, so a sink outage costs latency rather than data.
func (b *Batcher) handleFlushFailure(batch []model.Span, cause error) {
	b.flushFailures.Add(1)

	spill := make([]model.Span, len(batch))
	copy(spill, batch)

	if err := b.ingress.Spill(spill); err != nil {
		b.lost.Add(uint64(len(batch)))
		b.logger.Error("dropped spans: sink and WAL both failed",
			"spans", len(batch), "sink_error", cause, "wal_error", err)
		return
	}
	b.logger.Warn("sink write failed, spans returned to the WAL",
		"spans", len(batch), "error", cause)
}

func (b *Batcher) Stats() BatcherStats {
	return BatcherStats{
		Buffered:      b.buffered.Load(),
		Flushed:       b.flushed.Load(),
		Batches:       b.batches.Load(),
		FlushFailures: b.flushFailures.Load(),
		Lost:          b.lost.Load(),
	}
}
