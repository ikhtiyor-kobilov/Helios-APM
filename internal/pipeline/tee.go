package pipeline

import "context"

// Sink accepts a batch of records for storage.
//
// This is the seam the design reserves for a future Kafka producer: everything
// upstream of it is unaware of where records end up.
type Sink[T any] interface {
	Write(ctx context.Context, batch []T) error
}

// SinkFunc adapts a method value — a store's WriteSpans, WriteLogs or
// WriteMetrics — to Sink. The stores keep names that say what they write; the
// pipeline only ever needs "write this batch", and an adapter here is cheaper
// than a second method on every store.
type SinkFunc[T any] func(ctx context.Context, batch []T) error

func (f SinkFunc[T]) Write(ctx context.Context, batch []T) error { return f(ctx, batch) }

// Tee fans a batch out to several sinks, in order, stopping at the first
// failure.
//
// The order is the contract. The primary store goes first and the derived sinks
// follow, so nothing derives from a batch that was never stored: a failed span
// insert is retried from the WAL, and a service-graph edge built from that
// first attempt would be counted twice when the retry succeeded.
func Tee[T any](sinks ...Sink[T]) Sink[T] {
	if len(sinks) == 1 {
		return sinks[0]
	}
	return teeSink[T](sinks)
}

type teeSink[T any] []Sink[T]

func (t teeSink[T]) Write(ctx context.Context, batch []T) error {
	for _, sink := range t {
		if err := sink.Write(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}
