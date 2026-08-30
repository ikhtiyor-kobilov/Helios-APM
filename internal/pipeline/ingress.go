package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// ErrOverloaded means neither the ring buffer nor the WAL could take the spans.
// The receiver turns it into an OTLP backpressure response so the agent retries
// rather than assuming success.
var ErrOverloaded = errors.New("pipeline is overloaded")

// IngressOptions configures an Ingress.
type IngressOptions struct {
	// Capacity is the ring buffer size in spans.
	Capacity int
	// WAL absorbs everything the ring buffer cannot hold. Required: without it
	// an overflow would be a silent drop, which is the one failure mode an
	// observability system must never have.
	WAL *WAL
	// DrainSendTimeout bounds how long a single span may block on its way from
	// the WAL back into the ring buffer.
	DrainSendTimeout time.Duration
}

// IngressStats is a snapshot of counters. Every field is monotonic.
type IngressStats struct {
	Accepted uint64 // spans that entered the pipeline
	Spilled  uint64 // spans written to the WAL because the buffer was full
	Dropped  uint64 // spans refused because the WAL was full too
	Drained  uint64 // spans read back out of the WAL
}

// Ingress is the front of the pipeline: a bounded ring buffer with the WAL
// behind it.
//
// Push never blocks. That is the point: an OTLP receiver that blocks turns one
// slow ClickHouse insert into timeouts across every instrumented service. The
// buffer absorbs bursts, the WAL absorbs sustained overload, and only when both
// are full does the receiver tell the agent to retry.
type Ingress struct {
	spans            chan model.Span
	wal              *WAL
	drainSendTimeout time.Duration

	accepted atomic.Uint64
	spilled  atomic.Uint64
	dropped  atomic.Uint64
	drained  atomic.Uint64
}

const defaultDrainSendTimeout = 2 * time.Second

func NewIngress(opts IngressOptions) (*Ingress, error) {
	if opts.WAL == nil {
		return nil, errors.New("pipeline: Ingress requires a WAL")
	}
	if opts.Capacity <= 0 {
		return nil, errors.New("pipeline: Ingress requires a positive Capacity")
	}
	if opts.DrainSendTimeout <= 0 {
		opts.DrainSendTimeout = defaultDrainSendTimeout
	}

	return &Ingress{
		spans:            make(chan model.Span, opts.Capacity),
		wal:              opts.WAL,
		drainSendTimeout: opts.DrainSendTimeout,
	}, nil
}

// Spans is the consumer side of the ring buffer.
func (i *Ingress) Spans() <-chan model.Span { return i.spans }

// WAL exposes the overflow log so a supervisor can report its size.
func (i *Ingress) WAL() *WAL { return i.wal }

// Push accepts a decoded batch without blocking.
//
// Spans go into the ring buffer until it is full; the remainder is appended to
// the WAL as one record. If the WAL is full too, the whole remainder is refused
// with ErrOverloaded — partial acceptance would leave the agent unable to know
// what to retry.
func (i *Ingress) Push(spans []model.Span) error {
	if len(spans) == 0 {
		return nil
	}

	for idx, span := range spans {
		select {
		case i.spans <- span:
			i.accepted.Add(1)
		default:
			overflow := spans[idx:]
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
func (i *Ingress) Drain(ctx context.Context) error {
	return i.wal.Replay(func(batch []model.Span) error {
		for idx, span := range batch {
			if err := i.send(ctx, span); err != nil {
				return fmt.Errorf("delivered %d of %d spans: %w", idx, len(batch), err)
			}
			i.drained.Add(1)
		}
		return nil
	})
}

func (i *Ingress) send(ctx context.Context, span model.Span) error {
	timer := time.NewTimer(i.drainSendTimeout)
	defer timer.Stop()

	select {
	case i.spans <- span:
		return nil
	case <-timer.C:
		return errors.New("ring buffer stayed full")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Spill writes spans back to the WAL. The batcher uses it when a sink flush
// fails, so one log serves both overflow and sink outages.
func (i *Ingress) Spill(spans []model.Span) error {
	if err := i.wal.Append(spans); err != nil {
		i.dropped.Add(uint64(len(spans)))
		return err
	}
	i.spilled.Add(uint64(len(spans)))
	return nil
}

func (i *Ingress) Stats() IngressStats {
	return IngressStats{
		Accepted: i.accepted.Load(),
		Spilled:  i.spilled.Load(),
		Dropped:  i.dropped.Load(),
		Drained:  i.drained.Load(),
	}
}
