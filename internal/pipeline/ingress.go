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
type Ingress[T any] struct {
	records          chan T
	wal              *WAL[T]
	drainSendTimeout time.Duration

	accepted atomic.Uint64
	spilled  atomic.Uint64
	dropped  atomic.Uint64
	drained  atomic.Uint64
}

const defaultDrainSendTimeout = 2 * time.Second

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
		records:          make(chan T, opts.Capacity),
		wal:              opts.WAL,
		drainSendTimeout: opts.DrainSendTimeout,
	}, nil
}

// Records is the consumer side of the ring buffer.
func (i *Ingress[T]) Records() <-chan T { return i.records }

// WAL exposes the overflow log so a supervisor can report its size.
func (i *Ingress[T]) WAL() *WAL[T] { return i.wal }

// Push accepts a decoded batch without blocking.
//
// Records go into the ring buffer until it is full; the remainder is appended
// to the WAL as one record. If the WAL is full too, the whole remainder is
// refused with ErrOverloaded — partial acceptance would leave the agent unable
// to know what to retry.
func (i *Ingress[T]) Push(batch []T) error {
	if len(batch) == 0 {
		return nil
	}

	for idx, record := range batch {
		select {
		case i.records <- record:
			i.accepted.Add(1)
		default:
			overflow := batch[idx:]
			if err := i.wal.Append(overflow); err != nil {
				i.dropped.Add(uint64(len(overflow)))
				return fmt.Errorf("%w: %v", ErrOverloaded, err)
			}
			i.accepted.Add(uint64(len(overflow)))
			i.spilled.Add(uint64(len(overflow)))
			return nil
		}
	}

	return nil
}

// Drain moves WAL records back into the ring buffer.
//
// It stops as soon as the buffer stays full past DrainSendTimeout and reports
// an error; the WAL keeps everything it has not delivered, and the caller
// retries later. Blocking indefinitely here would hold the WAL lock and stall
// Push, turning a slow sink into a receiver outage.
func (i *Ingress[T]) Drain(ctx context.Context) error {
	return i.wal.Replay(func(batch []T) error {
		for idx, record := range batch {
			if err := i.send(ctx, record); err != nil {
				return fmt.Errorf("delivered %d of %d records: %w", idx, len(batch), err)
			}
			i.drained.Add(1)
		}
		return nil
	})
}

func (i *Ingress[T]) send(ctx context.Context, record T) error {
	timer := time.NewTimer(i.drainSendTimeout)
	defer timer.Stop()

	select {
	case i.records <- record:
		return nil
	case <-timer.C:
		return errors.New("ring buffer stayed full")
	case <-ctx.Done():
		return ctx.Err()
	}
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
