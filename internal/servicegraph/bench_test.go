package servicegraph_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/servicegraph"
)

/*
 * The matcher, measured.
 *
 * It sees every span the collector receives and holds the unmatched ones, so
 * both its per-span cost and the size of what it keeps are ingest limits. The
 * numbers here are only meaningful against each other on the same machine —
 * run them with the demo stack stopped.
 */

func benchBuilder(b *testing.B, pending int) *servicegraph.Builder {
	b.Helper()
	builder, err := servicegraph.New(servicegraph.Options{
		Window:     10 * time.Second,
		MaxPending: pending,
	})
	if err != nil {
		b.Fatalf("New: %v", err)
	}
	return builder
}

func BenchmarkBuilder_MatchedPairs(b *testing.B) {
	builder := benchBuilder(b, 1<<16)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trace, id := byte(i), byte(i>>8)
		client := clientSpan(trace, id)
		server := serverSpan(trace, id+1, id)

		builder.Add(&client)
		builder.Add(&server)
	}
}

// The unhappy path: a client span whose server side never arrives. This is
// what a fleet with one uninstrumented service does to the matcher all day.
func BenchmarkBuilder_UnmatchedThenExpired(b *testing.B) {
	builder := benchBuilder(b, 1<<16)
	now := base

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		client := clientSpan(byte(i), byte(i>>8))
		builder.Add(&client)

		if i%1000 == 0 {
			now = now.Add(30 * time.Second)
			builder.Expire(now)
		}
	}
}
