// Package parallel runs independent reads side by side.
//
// Every per-service loop in the read path used to be sequential: an SLO list
// with ten objectives was twenty ClickHouse round trips one after another, and
// an anomaly scan over twelve services was twelve. Each query is small; it is
// the queue of them that the person waiting at the console feels.
package parallel

import (
	"context"
	"sync"
)

// Reads is the concurrency every read-path fan-out uses. It is a fraction of
// HELIOS_CLICKHOUSE_MAX_CONNS on purpose: two console requests fanning out at
// once must still leave the pool a connection for everything else.
const Reads = 4

// Map calls fn for every item with at most limit calls in flight, and returns
// the results in the order of items. fn must be safe to call concurrently;
// errors are the caller's to carry in R, so one failed item never cancels the
// rest — a partial answer during an incident beats none.
func Map[T, R any](ctx context.Context, items []T, limit int, fn func(context.Context, T) R) []R {
	out := make([]R, len(items))
	if len(items) == 0 {
		return out
	}
	if limit < 1 {
		limit = 1
	}
	if limit > len(items) {
		limit = len(items)
	}

	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, item := range items {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			out[i] = fn(ctx, item)
		}()
	}
	wg.Wait()
	return out
}
