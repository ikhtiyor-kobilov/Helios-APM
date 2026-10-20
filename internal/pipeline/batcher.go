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
	// FlushTimeout bounds one write to the sink. A write that does not return
	// in time is treated as failed and its batch goes to the WAL: held in
	// memory behind a hung insert it would be lost to the next SIGKILL, and
	// on disk it survives. The sink deduplicates the retry if the insert did
	// land after all. Zero uses the default.
	FlushTimeout time.Duration
	// ShutdownBudget bounds the whole drain after Run's context ends. What
	// cannot be written to the sink inside it goes to the WAL instead, so a
	// hung ClickHouse costs latency on the next start rather than the records
	// a supervisor's SIGKILL would otherwise cut off.
	ShutdownBudget time.Duration
	Logger         *slog.Logger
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
	ingress        *Ingress[T]
	sink           Sink[T]
	kind           string
	maxRecords     int
	maxDelay       time.Duration
	flushTimeout   time.Duration
	shutdownBudget time.Duration
	logger         *slog.Logger

	buffered      atomic.Uint64
	flushed       atomic.Uint64
	batches       atomic.Uint64
	flushFailures atomic.Uint64
	lost          atomic.Uint64
}

const (
	defaultMaxRecords = 10000
	defaultMaxDelay   = time.Second
	// defaultFlushTimeout is long enough for a 10,000-span insert into a busy
	// ClickHouse (seconds, measured) and short enough that an outage moves
	// the in-flight batch to disk within half a minute.
	defaultFlushTimeout = 30 * time.Second
	// defaultShutdownBudget sits well inside the 45 seconds of grace the
	// Compose file and the chart give the collector after SIGTERM.
	defaultShutdownBudget = 20 * time.Second
)

func NewBatcher[T any](opts BatcherOptions[T]) *Batcher[T] {
	if opts.MaxRecords <= 0 {
		opts.MaxRecords = defaultMaxRecords
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = defaultMaxDelay
	}
	if opts.FlushTimeout <= 0 {
		opts.FlushTimeout = defaultFlushTimeout
	}
	if opts.ShutdownBudget <= 0 {
		opts.ShutdownBudget = defaultShutdownBudget
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Kind == "" {
		opts.Kind = "records"
	}

	return &Batcher[T]{
		ingress:        opts.Ingress,
		sink:           opts.Sink,
		kind:           opts.Kind,
		maxRecords:     opts.MaxRecords,
		maxDelay:       opts.MaxDelay,
		flushTimeout:   opts.FlushTimeout,
		shutdownBudget: opts.ShutdownBudget,
		logger:         opts.Logger,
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
		case records := <-b.ingress.Batches():
			b.ingress.Release(len(records))
			// A request can carry more than one flush's worth; cut it so no
			// insert is ever larger than MaxRecords.
			for len(records) > 0 {
				n := min(b.maxRecords-len(batch), len(records))
				batch = append(batch, records[:n]...)
				records = records[n:]
				if len(batch) >= b.maxRecords {
					flush()
					ticker.Reset(b.maxDelay)
				}
			}
			b.buffered.Store(uint64(len(batch)))

		case replay := <-b.ingress.Replays():
			// What is accumulating goes first, so the replay is flushed alone
			// and exactly as it was written.
			flush()
			b.flush(ctx, replay)

		case <-ticker.C:
			flush()

		case <-ctx.Done():
			// Drain whatever is already in the buffer so a clean shutdown does
			// not lose accepted records. One deadline covers every write here:
			// per write, seven batches against a hung sink would be seven
			// timeouts end to end.
			deadline := time.Now().Add(b.shutdownBudget)
			for {
				select {
				case records := <-b.ingress.Batches():
					b.ingress.Release(len(records))
					for len(records) > 0 {
						n := min(b.maxRecords-len(batch), len(records))
						batch = append(batch, records[:n]...)
						records = records[n:]
						if len(batch) >= b.maxRecords {
							b.flushDetached(batch, deadline)
							batch = batch[:0]
						}
					}
					continue
				case replay := <-b.ingress.Replays():
					b.flushDetached(replay, deadline)
					continue
				default:
				}
				break
			}
			if len(batch) > 0 {
				b.flushDetached(batch, deadline)
			}
			b.buffered.Store(0)
			return
		}
	}
}

func (b *Batcher[T]) flush(ctx context.Context, batch []T) {
	ctx, cancel := context.WithTimeout(ctx, b.flushTimeout)
	defer cancel()
	if err := b.sink.Write(ctx, batch); err != nil {
		b.handleFlushFailure(batch, err)
		return
	}
	b.flushed.Add(uint64(len(batch)))
	b.batches.Add(1)
}

// flushDetached flushes during shutdown, when the run context is already
// cancelled and would cancel the write immediately. Past the drain's deadline
// the sink is not asked at all: the batch goes straight to the WAL rather
// than relying on every driver to fail fast on an expired context.
func (b *Batcher[T]) flushDetached(batch []T, deadline time.Time) {
	if !time.Now().Before(deadline) {
		b.handleFlushFailure(batch, context.DeadlineExceeded)
		return
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(context.Background()), deadline)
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
