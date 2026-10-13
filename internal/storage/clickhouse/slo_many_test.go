package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/slo"
)

func TestSLIManyQuery_OneScanForEveryObjective(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 34, 0, 0, time.UTC)
	at(t, now)
	windows := sortedWindows([]time.Duration{time.Hour, 30 * 24 * time.Hour, 7 * 24 * time.Hour})
	sql, args := buildSLIManyQuery("helios", sourceFor(SLIFilter{}), []string{"a", "b"}, nil, now, windows)
	assertBindable(t, sql, args)
	if strings.Count(sql, "GROUP BY service, operation, environment, band") != 1 || !strings.Contains(sql, "slo_events_1h") {
		t.Errorf("not one tiered, grouped scan:\n%s", sql)
	}
}

func TestBandsFor_AnObjectiveSumsOnlyWhatItCovers(t *testing.T) {
	groups := []sliGroup{
		{service: "checkout", operation: "POST /pay", environment: "prod", band: 0, total: 100, errors: 10, fast: []uint64{50, 80, 90}},
		{service: "checkout", operation: "GET /cart", environment: "prod", band: 1, total: 40, errors: 0, fast: []uint64{40, 40, 40}},
		{service: "checkout", operation: "POST /pay", environment: "staging", band: 0, total: 999, errors: 999},
		{service: "payment", operation: "POST /pay", environment: "prod", band: 0, total: 7, errors: 7},
	}
	availability := slo.Objective{Service: "checkout", Environment: "prod", Kind: slo.KindAvailability}
	got := bandsFor(availability, groups)
	if got[0] != (slo.Counts{Total: 100, Good: 90}) || got[1] != (slo.Counts{Total: 40, Good: 40}) {
		t.Errorf("availability bands = %+v", got)
	}

	rung := slo.LatencyLadder[1]
	latency := slo.Objective{Service: "checkout", Operation: "POST /pay", Environment: "prod", Kind: slo.KindLatency, LatencyThresholdMs: rung}
	if got := bandsFor(latency, groups); got[0] != (slo.Counts{Total: 100, Good: 80}) || len(got) != 1 {
		t.Errorf("latency bands = %+v", got)
	}
}
