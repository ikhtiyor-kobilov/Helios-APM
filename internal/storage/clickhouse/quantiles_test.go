package clickhouse

import (
	"math"
	"testing"
)

// An empty window's quantiles come back NaN; converted as they are, NaN is
// 2^63 ns on amd64 and the console printed "p95 106752d".
func TestQuantilesFromReadsUndefinedAsZero(t *testing.T) {
	got := quantilesFrom([]float64{math.NaN(), math.Inf(1), -1})
	if got.P50 != 0 || got.P95 != 0 || got.P99 != 0 {
		t.Fatalf("undefined quantiles = %+v, want all zero", got)
	}
	if got := quantilesFrom([]float64{1e6, 2e6, 3e6}); got.P95 != 2e6 {
		t.Fatalf("p95 = %d, want 2000000", got.P95)
	}
}
