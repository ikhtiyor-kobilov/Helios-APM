package pipeline

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

/*
 * The ingest path, measured.
 *
 * Push is on the hot path: every accepted span goes through it, and when the
 * ring is full the same call writes to the WAL instead. Both costs matter, and
 * they are very different, so they are measured apart.
 *
 * These compare a change against its parent on one machine. They are not a
 * throughput claim: run them on an otherwise idle host, or the numbers are
 * mostly the scheduler.
 */

func benchWAL(b *testing.B, maxBytes int64) *WAL[model.Span] {
	b.Helper()
	w, err := OpenWAL[model.Span](WALOptions{Dir: b.TempDir(), MaxBytes: maxBytes, SegmentBytes: 1 << 20})
	if err != nil {
		b.Fatalf("OpenWAL: %v", err)
	}
	b.Cleanup(func() { _ = w.Close() })
	return w
}

// The happy path: a consumer is keeping up, so every span goes to the channel.
func BenchmarkIngress_PushToRing(b *testing.B) {
	in, err := NewIngress(IngressOptions[model.Span]{Capacity: 4096, WAL: benchWAL(b, 1<<30)})
	if err != nil {
		b.Fatalf("NewIngress: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for batch := range in.Batches() {
			in.Release(len(batch))
		}
	}()

	batch := testSpans(100, "checkout")
	b.ReportAllocs()
	b.SetBytes(int64(len(batch)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := in.Push(batch); err != nil {
			b.Fatalf("Push: %v", err)
		}
	}
	b.StopTimer()
}

// The overflow path: nothing is reading, so the ring fills once and every
// later batch is written to the log instead of dropped.
func BenchmarkIngress_PushToWAL(b *testing.B) {
	in, err := NewIngress(IngressOptions[model.Span]{Capacity: 8, WAL: benchWAL(b, 1<<30)})
	if err != nil {
		b.Fatalf("NewIngress: %v", err)
	}

	batch := testSpans(100, "checkout")
	b.ReportAllocs()
	b.SetBytes(int64(len(batch)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := in.Push(batch); err != nil {
			b.Fatalf("Push: %v", err)
		}
	}
}

func BenchmarkWAL_Append(b *testing.B) {
	w := benchWAL(b, 1<<30)
	batch := testSpans(100, "checkout")

	b.ReportAllocs()
	b.SetBytes(int64(len(batch)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := w.Append(batch); err != nil {
			b.Fatalf("Append: %v", err)
		}
	}
}
