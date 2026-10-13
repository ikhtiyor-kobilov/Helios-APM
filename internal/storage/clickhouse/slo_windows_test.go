package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/slo"
)

func TestSLIWindowsQuery_OneScanWithABandPerWindow(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	windows := []time.Duration{time.Hour, 5 * time.Minute, 30 * 24 * time.Hour, 6 * time.Hour, time.Hour}
	sql, args := buildSLIWindowsQuery("helios", SLIFilter{Service: "checkout", Kind: slo.KindLatency, LadderIndex: 2}, now, windows)
	assertBindable(t, sql, args)

	if strings.Count(sql, "FROM helios.") != 1 {
		t.Errorf("expected one scan:\n%s", sql)
	}
	if !strings.Contains(sql, "multiIf(ts >= ?, 0, ts >= ?, 1, ts >= ?, 2, 3)") {
		t.Errorf("bands are not shortest first, one per distinct window:\n%s", sql)
	}
	// The band edges, shortest first, then the WHERE's range over the longest.
	if got := args[0].(time.Time); !got.Equal(now.Add(-5 * time.Minute)) {
		t.Errorf("first band edge %v", got)
	}
	if !strings.Contains(sql, "sumForEachMerge(fast)[3]") {
		t.Errorf("the latency ladder index is lost:\n%s", sql)
	}
}

func TestCumulate_AWindowIsEveryBandInsideIt(t *testing.T) {
	windows := []time.Duration{5 * time.Minute, time.Hour, 6 * time.Hour}
	got := cumulate(windows, map[int]slo.Counts{
		0: {Total: 10, Good: 9},
		// No rows in the middle band: it still counts as zero, not as missing.
		2: {Total: 100, Good: 50},
	})
	want := map[time.Duration]slo.Counts{
		5 * time.Minute: {Total: 10, Good: 9},
		time.Hour:       {Total: 10, Good: 9},
		6 * time.Hour:   {Total: 110, Good: 59},
	}
	for w, c := range want {
		if got[w] != c {
			t.Errorf("%v: got %+v, want %+v", w, got[w], c)
		}
	}
}
