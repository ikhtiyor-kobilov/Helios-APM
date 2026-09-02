package pipeline

import (
	"context"

	"github.com/helios-io/helios/internal/model"
)

// Tee fans a batch out to several sinks, in order, stopping at the first
// failure.
//
// The order is the contract. The span store goes first and the derived sinks
// follow, so nothing derives from a batch that was never stored: a failed span
// insert is retried from the WAL, and a service-graph edge built from that
// first attempt would be counted twice when the retry succeeded.
func Tee(sinks ...Sink) Sink {
	if len(sinks) == 1 {
		return sinks[0]
	}
	return teeSink(sinks)
}

type teeSink []Sink

func (t teeSink) WriteSpans(ctx context.Context, spans []model.Span) error {
	for _, sink := range t {
		if err := sink.WriteSpans(ctx, spans); err != nil {
			return err
		}
	}
	return nil
}
