package pipeline

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// BatcherOptions configures a Batcher.
type BatcherOptions[T any] struct {
	Ingress *Ingress[T]
	Sink    Sink[T]
	// Kind names the record type in log lines ("spans", "logs", "metrics").
	// Three batchers run side by side, so a warning that does not say which
	// stream stalled is a warning nobody can act on.
	Kind       string
	MaxRecords int
	MaxDelay   time.Duration
	Logger     *slog.Logger
}

// BatcherStats is a snapshot of counters.
type BatcherStats struct {
	Buffered      uint64 // records currently accumulating
	Flushed       uint64 // records written to the sink
	Batches       uint64 // successful flushes
	FlushFailures uint64 // sink errors
	Lost          uint64 // records a failed flush could not return to the WAL
}

// Batcher accumulates records and writes them to the sink in batches.
//
// ClickHouse rewards few large inserts and punishes many small ones with merge
// pressure, so the batch size is a storage constraint, not a throughput knob.
type Batcher[T any] struct {
	ingress    *Ingress[T]
	sink       Sink[T]
	kind       string
	maxRecords int
	maxDelay   time.Duration
	logger     *slog.Logger

	buffered      atomic.Uint64
	flushed       atomic.Uint64
	batches       atomic.Uint64
	flushFailures atomic.Uint64
	lost          atomic.Uint64
}

const (
	defaultMaxRecords = 10000
	defaultMaxDelay   = time.Second
)

func NewBatcher[T any](opts BatcherOptions[T]) *Batcher[T] {
	if opts.MaxRecords <= 0 {
		opts.MaxRecords = defaultMaxRecords
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = defaultMaxDelay
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Kind == "" {
		opts.Kind = "records"
	}

	return &Batcher[T]{
		ingress:    opts.Ingress,
		sink:       opts.Sink,
		kind:       opts.Kind,
		maxRecords: opts.MaxRecords,
		maxDelay:   opts.MaxDelay,
		logger:     opts.Logger,
	}
}

// Run consumes records until ctx is cancelled, then flushes what it holds.
func (b *Batcher[T]) Run(ctx context.Context) {
	batch := make([]T, 0, b.maxRecords)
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
		case record := <-b.ingress.Records():
			batch = append(batch, record)
			b.buffered.Store(uint64(len(batch)))
			if len(batch) >= b.maxRecords {
				flush()
				ticker.Reset(b.maxDelay)
			}

		case <-ticker.C:
			flush()

		case <-ctx.Done():
			// Drain whatever is already in the buffer so a clean shutdown does
			// not lose accepted records.
			for {
				select {
				case record := <-b.ingress.Records():
					batch = append(batch, record)
					if len(batch) >= b.maxRecords {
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

func (b *Batcher[T]) flush(ctx context.Context, batch []T) {
	if err := b.sink.Write(ctx, batch); err != nil {
		b.handleFlushFailure(batch, err)
		return
	}
	b.flushed.Add(uint64(len(batch)))
	b.batches.Add(1)
}

// flushDetached flushes during shutdown, when the run context is already
// cancelled and would cancel the write immediately.
func (b *Batcher[T]) flushDetached(batch []T) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), 10*time.Second)
	defer cancel()
	b.flush(ctx, batch)
}

// handleFlushFailure returns a rejected batch to the WAL. The drain loop will
// offer it again, so a sink outage costs latency rather than data.
func (b *Batcher[T]) handleFlushFailure(batch []T, cause error) {
	b.flushFailures.Add(1)

	spill := make([]T, len(batch))
	copy(spill, batch)

	if err := b.ingress.Spill(spill); err != nil {
		b.lost.Add(uint64(len(batch)))
		b.logger.Error("dropped records: sink and WAL both failed",
			"kind", b.kind, "records", len(batch), "sink_error", cause, "wal_error", err)
		return
	}
	b.logger.Warn("sink write failed, records returned to the WAL",
		"kind", b.kind, "records", len(batch), "error", cause)
}

func (b *Batcher[T]) Stats() BatcherStats {
	return BatcherStats{
		Buffered:      b.buffered.Load(),
		Flushed:       b.flushed.Load(),
		Batches:       b.batches.Load(),
		FlushFailures: b.flushFailures.Load(),
		Lost:          b.lost.Load(),
	}
}
