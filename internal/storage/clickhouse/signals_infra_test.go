package clickhouse

import (
	"math"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// What the Collector's hostmetrics and docker_stats receivers send, read the
// way an investigation reads it. Each case here was a false "saturated" before
// it was a test: the ranking believed every one of them.

// The query has to keep what tells a breakdown from a total and one container
// from its neighbour, and has to leave a read-only mount out: a squashfs is
// 100% full by construction.
func TestResourceQueryKeepsStateContainerAndDropsReadOnlyMounts(t *testing.T) {
	sql, _ := buildResourceQuery("helios", model.SignalFilter{Range: window})
	for _, want := range []string{
		"attrs['state']",
		"resource_attrs['container.id']",
		"attrs['mode'] != 'ro'",
		"quantiles(0.25, 0.75)(value)",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("the resource query is missing %s:\n%s", want, sql)
		}
	}
}

// system.cpu.utilization arrives one series per state, idle among them. The
// idle series is the largest number on a quiet host, and its peak read as CPU
// made every host with hostmetrics "CPU saturated".
func TestHostCPUIsTheComplementOfIdle(t *testing.T) {
	quiet := snapshotsFrom([]resourceRow{
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "idle", peak: 0.99, trough: 0.7, lower: 0.7},
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "user", peak: 0.2, trough: 0.01},
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "system", peak: 0.1, trough: 0.0},
	})["infra"]
	if !near(quiet.CPU, 0.3) || quiet.Saturated() {
		t.Fatalf("a host at most 30%% busy read as CPU %v", quiet.CPU)
	}

	busy := snapshotsFrom([]resourceRow{
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "idle", peak: 0.5, trough: 0.02, lower: 0.04},
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "user", peak: 0.8, trough: 0.4},
	})["infra"]
	if !near(busy.CPU, 0.96) || !busy.Saturated() {
		t.Fatalf("a host 96%% busy read as CPU %v", busy.CPU)
	}
}

// Memory states partition the total: free and cached are large on a healthy
// Linux, and only "used" is the pressure.
func TestHostMemoryReadsOnlyTheUsedState(t *testing.T) {
	snapshot := snapshotsFrom([]resourceRow{
		{service: "infra", metric: "system.memory.utilization", unit: "1", state: "used", peak: 0.52, trough: 0.5},
		{service: "infra", metric: "system.memory.utilization", unit: "1", state: "cached", peak: 0.9, trough: 0.9},
		{service: "infra", metric: "system.memory.utilization", unit: "1", state: "free", peak: 0.4, trough: 0.3},
	})["infra"]
	if !near(snapshot.Memory, 0.52) {
		t.Fatalf("memory = %v, want the used state's 0.52", snapshot.Memory)
	}
}

// A metric whose unit or name says percent is a percentage at every value.
// docker_stats sends container.memory.percent with unit "1", and a container
// using 0.9% of the host's memory was read as a ratio of 0.9.
func TestAPercentIsAPercentAtEveryValue(t *testing.T) {
	cases := []struct {
		metric, unit string
		value, want  float64
	}{
		{"container.memory.percent", "1", 0.9, 0.009},
		{"container.memory.percent", "1", 91, 0.91},
		{"app.memory.usage", "%", 1.2, 0.012},
		{"app_cpu_pct", "", 94, 0.94},
	}
	for _, tc := range cases {
		var snapshot model.ResourceSnapshot
		applyResourceMetric(&snapshot, resourceRow{metric: tc.metric, unit: tc.unit, peak: tc.value, trough: tc.value})
		got := math.Max(snapshot.Memory, snapshot.CPU)
		if !near(got, tc.want) {
			t.Errorf("%s (%q) at %v became %v, want %v", tc.metric, tc.unit, tc.value, got, tc.want)
		}
	}
}

// container.cpu.utilization is a percentage of one core — 250 is two and a
// half cores — so it is a share of nothing until it is divided by the cores
// the container may use: its limit when one is set, else the host's count.
func TestContainerCPUIsAShareOfItsCores(t *testing.T) {
	cases := []struct {
		name string
		rows []resourceRow
		want float64
	}{
		{"unlimited on eight cores", []resourceRow{
			{service: "order", container: "c1", metric: "container.cpu.utilization", unit: "1", upper: 90},
			{service: "order", container: "c1", metric: "container.cpu.logical.count", unit: "{cpus}", peak: 8},
		}, 0.1125},
		{"two and a half cores of eight", []resourceRow{
			{service: "order", container: "c1", metric: "container.cpu.utilization", unit: "1", upper: 250},
			{service: "order", container: "c1", metric: "container.cpu.logical.count", unit: "{cpus}", peak: 8},
		}, 0.3125},
		{"the limit wins over the host", []resourceRow{
			{service: "order", container: "c1", metric: "container.cpu.utilization", unit: "1", upper: 190},
			{service: "order", container: "c1", metric: "container.cpu.logical.count", unit: "{cpus}", peak: 8},
			{service: "order", container: "c1", metric: "container.cpu.limit", unit: "{cpus}", peak: 2},
		}, 0.95},
		{"no core count is not a judgement", []resourceRow{
			{service: "order", container: "c1", metric: "container.cpu.utilization", unit: "1", upper: 90},
		}, 0},
		// Two replicas of one service are paired separately: a busy one with a
		// low limit is the finding, and the other's larger count must not
		// dilute it.
		{"replicas are paired per container", []resourceRow{
			{service: "order", container: "c1", metric: "container.cpu.utilization", unit: "1", upper: 190},
			{service: "order", container: "c1", metric: "container.cpu.limit", unit: "{cpus}", peak: 2},
			{service: "order", container: "c2", metric: "container.cpu.utilization", unit: "1", upper: 50},
			{service: "order", container: "c2", metric: "container.cpu.logical.count", unit: "{cpus}", peak: 16},
		}, 0.95},
	}
	for _, tc := range cases {
		got := snapshotsFrom(tc.rows)["order"].CPU
		if !near(got, tc.want) {
			t.Errorf("%s: CPU = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// CPU is judged by the level it held for a quarter of the window, not by its
// worst sample. Seen on this host: an API under a 0.75-core limit idles at 0%
// and bursts to 91% of a core for one 15s sample every few minutes, and Redis
// read 42% once among thirty-eight samples of 1–9%. Judged by the peak, both
// were saturated in every ten-minute window, and every incident ranked them.
func TestContainerCPUIsTheLevelHeldNotABurst(t *testing.T) {
	bursty := snapshotsFrom([]resourceRow{
		{service: "api", container: "c1", metric: "container.cpu.utilization", unit: "1", peak: 91, trough: 0, upper: 3},
		{service: "api", container: "c1", metric: "container.cpu.limit", unit: "{cpus}", peak: 0.75, trough: 0.75},
	})["api"]
	if bursty.Saturated() {
		t.Fatalf("one burst made the container saturated: CPU = %v", bursty.CPU)
	}

	held := snapshotsFrom([]resourceRow{
		{service: "api", container: "c1", metric: "container.cpu.utilization", unit: "1", peak: 91, trough: 0, upper: 72},
		{service: "api", container: "c1", metric: "container.cpu.limit", unit: "{cpus}", peak: 0.75, trough: 0.75},
	})["api"]
	if !near(held.CPU, 0.96) || !held.Saturated() {
		t.Fatalf("a container at 96%% of its limit for a quarter of the window read as CPU %v", held.CPU)
	}
}

// The same for a host, and one more trap: hostmetrics sends a series per core,
// so the lowest idle in the window is the busiest core at its busiest scrape.
// On this 12-core host that read 73% busy while three quarters of the
// core-samples were more than two thirds idle.
func TestHostCPUIsTheLevelHeldAcrossItsCores(t *testing.T) {
	snapshot := snapshotsFrom([]resourceRow{
		{service: "infra", metric: "system.cpu.utilization", unit: "1", state: "idle", peak: 0.99, trough: 0.27, lower: 0.68},
	})["infra"]
	if !near(snapshot.CPU, 0.32) || snapshot.Saturated() {
		t.Fatalf("a host busy on one core for one scrape read as CPU %v", snapshot.CPU)
	}
}

// A container throttled against its CPU quota is slow at any utilisation the
// host would call healthy. Both counters are cumulative, so the window's share
// is the ratio of their increases.
func TestContainerThrottlingIsTheShareOfPeriodsThrottled(t *testing.T) {
	snapshot := snapshotsFrom([]resourceRow{
		{service: "order", container: "c1", metric: "container.cpu.throttling_data.throttled_periods", unit: "{periods}", peak: 1300, trough: 1000},
		{service: "order", container: "c1", metric: "container.cpu.throttling_data.periods", unit: "{periods}", peak: 2000, trough: 1000},
	})["order"]
	if !near(snapshot.CPUThrottled, 0.3) {
		t.Fatalf("throttled = %v, want 300/1000", snapshot.CPUThrottled)
	}
	if !snapshot.Saturated() {
		t.Fatal("a container throttled in 30% of its periods is not called saturated")
	}

	// Seen on this host: an idle API under a 0.75-core limit ran in 22 periods
	// across forty seconds and was throttled in 4 of them. A share of so few is
	// noise, and the container was barely running.
	sparse := snapshotsFrom([]resourceRow{
		{service: "api", container: "c1", metric: "container.cpu.throttling_data.throttled_periods", unit: "{periods}", peak: 422, trough: 418},
		{service: "api", container: "c1", metric: "container.cpu.throttling_data.periods", unit: "{periods}", peak: 1919, trough: 1897},
	})["api"]
	if sparse.CPUThrottled != 0 {
		t.Fatalf("22 periods were judged: throttled = %v", sparse.CPUThrottled)
	}

	idle := snapshotsFrom([]resourceRow{
		{service: "order", container: "c1", metric: "container.cpu.throttling_data.throttled_periods", unit: "{periods}", peak: 10, trough: 10},
		{service: "order", container: "c1", metric: "container.cpu.throttling_data.periods", unit: "{periods}", peak: 10, trough: 10},
	})["order"]
	if idle.CPUThrottled != 0 {
		t.Fatalf("no periods elapsed, yet throttled = %v", idle.CPUThrottled)
	}
}

// container.memory.fails counts the times the limit was hit. Any increase in
// the window is the limit reached, whatever the percentage says at the
// scrape: the kernel reclaimed or killed its way back under it in between.
func TestContainerMemoryFailuresAreTheLimitReached(t *testing.T) {
	hit := snapshotsFrom([]resourceRow{
		{service: "order", container: "c1", metric: "container.memory.percent", unit: "1", peak: 40, trough: 30},
		{service: "order", container: "c1", metric: "container.memory.fails", unit: "{fails}", peak: 5, trough: 3},
	})["order"]
	if hit.Memory != 1 {
		t.Fatalf("memory = %v after the limit was hit twice", hit.Memory)
	}

	steady := snapshotsFrom([]resourceRow{
		{service: "order", container: "c1", metric: "container.memory.percent", unit: "1", peak: 40, trough: 30},
		{service: "order", container: "c1", metric: "container.memory.fails", unit: "{fails}", peak: 3, trough: 3},
	})["order"]
	if !near(steady.Memory, 0.4) {
		t.Fatalf("memory = %v with no new failures, want the percentage's 0.4", steady.Memory)
	}
}

// Settings and counts that happen to be named like a resource. cpu.shares is
// a weight of 1024 with unit "1", and the blockio queue is a count of
// operations, not a lag.
func TestDockerSettingsAreNotUtilisation(t *testing.T) {
	snapshot := snapshotsFrom([]resourceRow{
		{service: "order", container: "c1", metric: "container.cpu.shares", unit: "1", peak: 1024, trough: 1024},
		{service: "order", container: "c1", metric: "container.blockio.io_queued_recursive", unit: "{operations}", peak: 900, trough: 0},
		{service: "order", container: "c1", metric: "container.cpu.limit", unit: "{cpus}", peak: 2, trough: 2},
		{service: "order", container: "c1", metric: "container.cpu.logical.count", unit: "{cpus}", peak: 8, trough: 8},
	})["order"]
	if snapshot.Saturated() || snapshot.CPU != 0 || snapshot.QueueLagSeconds != 0 {
		t.Fatalf("a setting was read as a measurement: %#v", snapshot)
	}
}

// A host carries every service on it, and hostmetrics report under a service
// of their own, so the host read is not narrowed to the incident's services.
// It is still narrowed to what the caller may see.
func TestHostQueryReadsHostmetricsAcrossServicesWithinScope(t *testing.T) {
	f := model.SignalFilter{
		Range: window, Service: "order", Services: []string{"order", "payment"},
		AllowedServices: []string{"infra"},
	}
	sql, args := buildHostQuery("helios", f)
	assertBindable(t, sql, args)
	for _, want := range []string{
		"startsWith(metric_name, 'system.')",
		"resource_attrs['host.name']",
		"attrs['state']",
		"attrs['mode'] != 'ro'",
		"quantiles(0.25, 0.75)(value)",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("the host query is missing %s:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "service_name = ?") || len(args) != 3 {
		t.Errorf("the host query was narrowed to the incident's services (%d args):\n%s", len(args), sql)
	}

	empty, _ := buildHostQuery("helios", model.SignalFilter{Range: window, AllowedServices: []string{}})
	if !strings.Contains(empty, "1 = 0") {
		t.Errorf("the host query does not refuse an empty scope:\n%s", empty)
	}
}
