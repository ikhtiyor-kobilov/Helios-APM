package parallel

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestMapKeepsTheInputOrder(t *testing.T) {
	in := []int{5, 1, 4, 2, 3}
	got := Map(context.Background(), in, 3, func(_ context.Context, n int) int {
		// The slowest item finishes last; its result must still land first.
		time.Sleep(time.Duration(n) * time.Millisecond)
		return n * 10
	})
	for i, n := range in {
		if got[i] != n*10 {
			t.Fatalf("got[%d] = %d, want %d (all: %v)", i, got[i], n*10, got)
		}
	}
}

func TestMapNeverRunsMoreThanTheLimit(t *testing.T) {
	var running, peak atomic.Int32
	Map(context.Background(), make([]int, 20), 4, func(_ context.Context, _ int) struct{} {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
		return struct{}{}
	})
	if p := peak.Load(); p > 4 || p < 2 {
		t.Errorf("peak concurrency = %d, want between 2 and 4", p)
	}
}

func TestMapOnNothingReturnsNothing(t *testing.T) {
	got := Map(context.Background(), []string(nil), 4, func(_ context.Context, s string) string { return s })
	if len(got) != 0 {
		t.Errorf("got %v from an empty input", got)
	}
}

func TestMapWithALimitBelowOneStillRuns(t *testing.T) {
	got := Map(context.Background(), []int{1, 2}, 0, func(_ context.Context, n int) int { return n })
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("got %v, want [1 2]", got)
	}
}
