package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// ErrOverloaded means neither the ring buffer nor the WAL could take the batch.
// The receiver turns it into an OTLP backpressure response so the agent retries
// rather than assuming success.
var ErrOverloaded = errors.New("pipeline is overloaded")

// IngressOptions configures an Ingress.
type IngressOptions[T any] struct {
	// Capacity is the ring buffer size in records.
	Capacity int
	// WAL absorbs everything the ring buffer cannot hold. Required: without it
	// an overflow would be a silent drop, which is the one failure mode an
	// observability system must never have.
	WAL *WAL[T]
	// DrainSendTimeout bounds how long a single record may block on its way from
	// the WAL back into the ring buffer.
	DrainSendTimeout time.Duration
}

// IngressStats is a snapshot of counters. Every field is monotonic.
type IngressStats struct {
	Accepted uint64 // records that entered the pipeline
	Spilled  uint64 // records written to the WAL because the buffer was full
	Dropped  uint64 // records refused because the WAL was full too
	Drained  uint64 // records read back out of the WAL
}

// Ingress is the front of the pipeline: a bounded ring buffer with the WAL
// behind it.
//
// Push never blocks. That is the point: an OTLP receiver that blocks turns one
// slow ClickHouse insert into timeouts across every instrumented service. The
// buffer absorbs bursts, the WAL absorbs sustained overload, and only when both
// are full does the receiver tell the agent to retry.
//
// One Ingress carries one record type. Spans, logs and metric points get their
// own buffer and their own WAL directory so a flood of debug logs cannot push
// out the traces an incident is being diagnosed from.
//
// The ring moves whole batches, not records. Capacity is still counted in
// records — queued is the reservation — but a request that fits costs one
// channel operation instead of one per record. Per-record sends were measured
// at 43% of the collector's CPU at 2,000 spans a second: a channel lock, a
// futex wake and a 512-byte copy for every span.
type Ingress[T any] struct {
	batches chan []T
	// replays carries batches read back from the WAL, whole. They bypass the
	// ring's merging so the batcher can flush each exactly as it was written:
	// a spilled batch is one whose insert may have landed, and only the same
	// batch, unchanged, is recognised by the sink as a retry.
	replays          chan []T
	capacity         int64
	queued           atomic.Int64
	freed            chan struct{}
	wal              *WAL[T]
	drainSendTimeout time.Duration

	accepted atomic.Uint64
	spilled  atomic.Uint64
	dropped  atomic.Uint64
	drained  atomic.Uint64
}

const defaultDrainSendTimeout = 2 * time.Second

// replayQueue is how many WAL batches may wait for the batcher at once. Each
// is at most a flush's worth of records, so this bounds the memory a drain
// can hold outside the ring.
const replayQueue = 4

func NewIngress[T any](opts IngressOptions[T]) (*Ingress[T], error) {
	if opts.WAL == nil {
		return nil, errors.New("pipeline: Ingress requires a WAL")
	}
	if opts.Capacity <= 0 {
		return nil, errors.New("pipeline: Ingress requires a positive Capacity")
	}
	if opts.DrainSendTimeout <= 0 {
		opts.DrainSendTimeout = defaultDrainSendTimeout
	}

	return &Ingress[T]{
		// One slot per record is the worst case — every batch a single
		// record — so a send that holds a reservation can never block.
		batches:          make(chan []T, opts.Capacity),
		replays:          make(chan []T, replayQueue),
		capacity:         int64(opts.Capacity),
		freed:            make(chan struct{}, 1),
		wal:              opts.WAL,
		drainSendTimeout: opts.DrainSendTimeout,
	}, nil
}

// Batches is the consumer side of the ring buffer. Every batch received must
// be handed back with Release once it has left the buffer, or its slots stay
// taken.
func (i *Ingress[T]) Batches() <-chan []T { return i.batches }

// Replays is the consumer side of the WAL drain: whole batches, each to be
// flushed on its own. They hold no ring slots, so there is nothing to Release.
func (i *Ingress[T]) Replays() <-chan []T { return i.replays }

// Release returns n records' worth of slots to the ring.
func (i *Ingress[T]) Release(n int) {
	i.queued.Add(-int64(n))
	select {
	case i.freed <- struct{}{}:
	default:
	}
}

// reserve claims up to want slots and reports how many it got.
func (i *Ingress[T]) reserve(want int) int {
	for {
		queued := i.queued.Load()
		room := i.capacity - queued
		if room <= 0 {
			return 0
		}
		n := int64(want)
		if n > room {
			n = room
		}
		if i.queued.CompareAndSwap(queued, queued+n) {
			return int(n)
		}
	}
}

// WAL exposes the overflow log so a supervisor can report its size.
func (i *Ingress[T]) WAL() *WAL[T] { return i.wal }

// Push accepts a decoded batch without blocking, and takes ownership of it:
// the caller must not touch the slice afterwards.
//
// Records go into the ring buffer until it is full; the remainder is appended
// to the WAL as one record. If the WAL is full too, the whole remainder is
// refused with ErrOverloaded — partial acceptance would leave the agent unable
// to know what to retry.
func (i *Ingress[T]) Push(batch []T) error {
	if len(batch) == 0 {
		return nil
	}

	n := i.reserve(len(batch))
	if n > 0 {
		i.batches <- batch[:n:n]
		i.accepted.Add(uint64(n))
	}
	if n == len(batch) {
		return nil
	}

	overflow := batch[n:]
	if err := i.wal.Append(overflow); err != nil {
		i.dropped.Add(uint64(len(overflow)))
		return fmt.Errorf("%w: %v", ErrOverloaded, err)
	}
	i.accepted.Add(uint64(len(overflow)))
	i.spilled.Add(uint64(len(overflow)))
	return nil
}

// Drain hands WAL records back to the batcher, one stored batch at a time.
//
// Each batch goes whole to the replay queue rather than into the ring: the
// ring merges and splits what passes through it, and a batch that failed is
// only recognisable as the same insert if it is flushed unchanged. It stops as
// soon as the queue stays full past DrainSendTimeout and reports an error; the
// WAL keeps everything it has not delivered, and the caller retries later.
// Blocking indefinitely here would hold the WAL lock and stall Push, turning a
// slow sink into a receiver outage.
func (i *Ingress[T]) Drain(ctx context.Context) error {
	return i.wal.Replay(func(batch []T) error {
		timer := time.NewTimer(i.drainSendTimeout)
		defer timer.Stop()
		select {
		case i.replays <- batch:
			i.drained.Add(uint64(len(batch)))
			return nil
		case <-timer.C:
			return errors.New("the batcher did not take the replayed batch in time")
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// Spill writes records back to the WAL. The batcher uses it when a sink flush
// fails, so one log serves both overflow and sink outages.
func (i *Ingress[T]) Spill(batch []T) error {
	if err := i.wal.Append(batch); err != nil {
		i.dropped.Add(uint64(len(batch)))
		return err
	}
	i.spilled.Add(uint64(len(batch)))
	return nil
}

func (i *Ingress[T]) Stats() IngressStats {
	return IngressStats{
		Accepted: i.accepted.Load(),
		Spilled:  i.spilled.Load(),
		Dropped:  i.dropped.Load(),
		Drained:  i.drained.Load(),
	}
}
