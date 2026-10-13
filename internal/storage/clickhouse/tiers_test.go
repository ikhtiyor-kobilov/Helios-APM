package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// at pins the clock the tier planner reads, so "the current hour" is a fixed
// hour in every case below.
func at(t *testing.T, now time.Time) {
	t.Helper()
	previous := tierClock
	tierClock = func() time.Time { return now }
	t.Cleanup(func() { tierClock = previous })
}

func TestTieredSource_ShortWindowReadsTheMinuteTable(t *testing.T) {
	at(t, window.To.Add(time.Hour))
	src, args := tieredSource("helios", "service_ops", window, 0)
	if src != "helios.service_ops_1m" || len(args) != 0 {
		t.Fatalf("a one-hour window must read the minute tier directly, got %q %v", src, args)
	}
}

func TestTieredSource_LongWindowReadsWholeHoursFromTheHourTier(t *testing.T) {
	from := time.Date(2026, 9, 1, 10, 30, 0, 0, time.UTC)
	to := time.Date(2026, 9, 2, 10, 20, 0, 0, time.UTC)
	at(t, to.Add(5*time.Minute))

	src, args := tieredSource("helios", "service_ops", model.TimeRange{From: from, To: to}, 0)
	if !strings.Contains(src, "helios.service_ops_1h") || !strings.Contains(src, "helios.service_ops_1m") {
		t.Fatalf("expected both tiers:\n%s", src)
	}
	assertBindable(t, src, args)

	hourFrom := time.Date(2026, 9, 1, 11, 0, 0, 0, time.UTC)
	hourTo := time.Date(2026, 9, 2, 10, 0, 0, 0, time.UTC)
	want := []any{hourFrom, hourTo, from, hourFrom, hourTo, to}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("arg %d = %v, want %v (the minute tier fills only the ragged ends)", i, args[i], want[i])
		}
	}
}

func TestTieredSource_AlignedWindowNeedsNoMinuteRows(t *testing.T) {
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	at(t, to.Add(2*time.Hour))

	src, args := tieredSource("helios", "service_edges", model.TimeRange{From: from, To: to}, time.Hour)
	if strings.Contains(src, "service_edges_1m") {
		t.Errorf("a window on hour boundaries has no ragged ends to read by the minute:\n%s", src)
	}
	assertBindable(t, src, args)
}

func TestTieredSource_NeverReadsTheCurrentHourFromTheHourTier(t *testing.T) {
	// The hour tier's current hour is still filling, and was partly missed
	// by the backfill when the tier was created, so it is read by the minute.
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 9, 1, 23, 40, 0, 0, time.UTC)
	to := now.Add(time.Hour) // a window that reaches past now
	at(t, now)

	_, args := tieredSource("helios", "service_ops", model.TimeRange{From: from, To: to}, 0)
	if got := args[1].(time.Time); !got.Equal(time.Date(2026, 9, 1, 23, 0, 0, 0, time.UTC)) {
		t.Errorf("hour tier ends at %v, want the start of the current hour", got)
	}
}

func TestTieredSource_SubHourStepStaysOnTheMinuteTier(t *testing.T) {
	// An hour row cannot be split across five-minute buckets.
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	at(t, to.Add(time.Hour))

	src, _ := tieredSource("helios", "service_ops", model.TimeRange{From: from, To: to}, 5*time.Minute)
	if src != "helios.service_ops_1m" {
		t.Errorf("a five-minute step must read minutes, got %q", src)
	}
}

func TestBuilders_TieredWindowsBindEveryPlaceholder(t *testing.T) {
	week := model.TimeRange{
		From: time.Date(2026, 9, 1, 8, 13, 0, 0, time.UTC),
		To:   time.Date(2026, 9, 8, 8, 13, 0, 0, time.UTC),
	}
	at(t, week.To.Add(time.Minute))

	service := model.ServiceFilter{Range: week, Environment: "production", AllowedServices: []string{"a", "b"}}
	topo := model.TopologyFilter{Range: week, Environment: "production", AllowedServices: []string{"a"}}

	check := func(name, sql string, args []any) {
		t.Helper()
		if !strings.Contains(sql, "_1h") {
			t.Errorf("%s: a week must read the hour tier:\n%s", name, sql)
		}
		assertBindable(t, sql, args)
	}
	sql, args := buildServicesQuery("helios", service)
	check("services", sql, args)
	sql, args = buildOperationsQuery("helios", "checkout", service)
	check("operations", sql, args)
	sql, args = buildDependenciesQuery("helios", "checkout", service, upstream)
	check("dependencies", sql, args)
	sql, args = buildTopologyEdgesQuery("helios", topo)
	check("edges", sql, args)
	sql, args = buildServiceNamesQuery("helios", topo)
	check("names", sql, args)
	sql, args = buildREDQuery("helios", model.REDFilter{Range: week, Service: "checkout", Step: time.Hour})
	check("red", sql, args)
	sql, args = buildEdgeREDQuery("helios", model.EdgeREDFilter{Range: week, Client: "a", Server: "b", Step: 2 * time.Hour})
	check("edge red", sql, args)
	sql, args = buildEdgeREDQuery("helios", model.EdgeREDFilter{Range: week, Server: "pg", AllowedClients: []string{"a"}, Step: time.Hour})
	check("every caller", sql, args)
	if strings.Contains(sql, "client_service = ?") {
		t.Errorf("an every-caller series must not pin one client:\n%s", sql)
	}
}

func TestTieredSourceFrom_KeepsTheBandEdgesAmongMinutes(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 34, 0, 0, time.UTC)
	at(t, now)
	month := model.TimeRange{From: now.Add(-30 * 24 * time.Hour), To: now}

	_, args := tieredSourceFrom("helios", "slo_events", month, 0, now.Add(-6*time.Hour))
	// Hours stop at the hour below now-6h (06:00); everything after is minutes.
	if got := args[1].(time.Time); !got.Equal(time.Date(2026, 10, 14, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("hour tier ends at %v, want 06:00", got)
	}
}

func TestSLIQueries_ReadTheHourTierForAMonth(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 34, 0, 0, time.UTC)
	at(t, now)
	month := model.TimeRange{From: now.Add(-30 * 24 * time.Hour), To: now}

	for name, build := range map[string]func() (string, []any){
		"counts": func() (string, []any) {
			return buildSLICountsQuery("helios", SLIFilter{Range: month, Service: "checkout"})
		},
		"windows": func() (string, []any) {
			return buildSLIWindowsQuery("helios", SLIFilter{Service: "checkout"}, now,
				[]time.Duration{5 * time.Minute, time.Hour, 6 * time.Hour, 30 * 24 * time.Hour})
		},
		"transactions": func() (string, []any) {
			return buildTransactionsQuery("helios", model.TransactionFilter{Range: month})
		},
		"transaction baselines": func() (string, []any) {
			return buildTransactionBaselinesQuery("helios", model.TransactionFilter{Range: month})
		},
	} {
		sql, args := build()
		if !strings.Contains(sql, "_1h") {
			t.Errorf("%s: a month must read the hour tier:\n%s", name, sql)
		}
		assertBindable(t, sql, args)
	}
}
