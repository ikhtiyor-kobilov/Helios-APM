package clickhouse

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

var resourcesAt = time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

func resourceWindow() model.ResourceFilter {
	return model.ResourceFilter{
		Range:       model.TimeRange{From: resourcesAt.Add(-time.Hour), To: resourcesAt},
		Environment: "production", Step: 2 * time.Minute,
	}
}

func TestFoldContainers_ReadsDockersPercentOfACoreAsCores(t *testing.T) {
	got := foldContainers([]containerRow{{
		service: "orders", id: "c1", name: "orders-1", host: "node-01", lastSeen: resourcesAt,
		memoryPeak: 512e6, memoryLimit: 1024e6,
		cpuMean: 250, cpuPeak: 400, cpuLimit: 4,
		throttled: 90, periods: 300,
	}}, nil, nil)

	c := got["orders"][0]
	if !near(c.CPUMeanCores, 2.5) || !near(c.CPUPeakCores, 4) || !near(c.CPULimitCores, 4) {
		t.Errorf("cpu = %v mean, %v peak, %v limit", c.CPUMeanCores, c.CPUPeakCores, c.CPULimitCores)
	}
	if !near(c.CPUThrottled, 0.3) {
		t.Errorf("throttled = %v, want 90 of 300", c.CPUThrottled)
	}
	if !near(c.MemoryLimitBytes, 1024e6) || c.Unlimited {
		t.Errorf("limit = %v, unlimited = %v", c.MemoryLimitBytes, c.Unlimited)
	}
}

func TestFoldContainers_AnIdleContainersFewPeriodsAreNotThrottling(t *testing.T) {
	got := foldContainers([]containerRow{{
		service: "orders", id: "c1", lastSeen: resourcesAt, throttled: 4, periods: 22,
	}}, nil, nil)
	if c := got["orders"][0]; c.CPUThrottled != 0 {
		t.Errorf("throttled = %v: 4 of 22 is a share of nothing", c.CPUThrottled)
	}
}

func TestFoldContainers_TheHostsMemoryAsALimitIsNoLimit(t *testing.T) {
	rows := []containerRow{
		{service: "orders", id: "c1", host: "h1", lastSeen: resourcesAt, memoryPeak: 1e9, memoryLimit: 8e9},
		{service: "billing", id: "c2", host: "h1", lastSeen: resourcesAt, memoryPeak: 1e9, memoryLimit: 2e9},
		// A host that sends no system metrics: nothing to compare with, so the
		// limit stands rather than being called no limit on a guess.
		{service: "ledger", id: "c3", host: "h2", lastSeen: resourcesAt, memoryPeak: 1e9, memoryLimit: 8e9},
	}
	got := foldContainers(rows, nil, map[string]float64{"h1": 8.05e9})

	if c := got["orders"][0]; !c.Unlimited || c.MemoryLimitBytes != 0 {
		t.Errorf("orders = %+v", c)
	}
	if c := got["billing"][0]; c.Unlimited || !near(c.MemoryLimitBytes, 2e9) {
		t.Errorf("billing = %+v", c)
	}
	if c := got["ledger"][0]; c.Unlimited || !near(c.MemoryLimitBytes, 8e9) {
		t.Errorf("ledger = %+v", c)
	}
}

func TestFoldContainers_ARestartIsNotASecondReplica(t *testing.T) {
	rows := []containerRow{
		{service: "orders", id: "gone", lastSeen: resourcesAt.Add(-40 * time.Minute), memoryPeak: 1e9},
		{service: "orders", id: "now-a", lastSeen: resourcesAt, memoryPeak: 1e9},
		{service: "orders", id: "now-b", lastSeen: resourcesAt.Add(-30 * time.Second), memoryPeak: 1e9},
	}
	got := foldContainers(rows, nil, nil)["orders"]
	if len(got) != 2 {
		t.Fatalf("containers = %+v, want the two still reporting", got)
	}
	for _, c := range got {
		if c.ID == "gone" {
			t.Errorf("a container that stopped reporting was counted: %+v", c)
		}
	}
}

func TestFoldContainers_KeepsEachContainersOwnFloors(t *testing.T) {
	floors := map[string][]model.HeapFloor{"c1": {{Timestamp: resourcesAt, Bytes: 5}}}
	got := foldContainers([]containerRow{
		{service: "orders", id: "c1", lastSeen: resourcesAt},
		{service: "orders", id: "c2", lastSeen: resourcesAt},
	}, floors, nil)["orders"]
	for _, c := range got {
		if (c.ID == "c1") != (len(c.Floors) == 1) {
			t.Errorf("%s floors = %+v", c.ID, c.Floors)
		}
	}
}

func TestLiveInstances_DropsThoseThatStoppedReporting(t *testing.T) {
	got := liveInstances([]instanceSeen{
		{service: "orders", instance: "old", lastSeen: resourcesAt.Add(-40 * time.Minute)},
		{service: "orders", instance: "new", lastSeen: resourcesAt},
		{service: "billing", instance: "b1", lastSeen: resourcesAt.Add(-40 * time.Minute)},
	})
	if len(got["orders"]) != 1 || !got["orders"]["new"] {
		t.Errorf("orders = %v", got["orders"])
	}
	// Judged within its own service: billing's only instance is its newest.
	if !got["billing"]["b1"] {
		t.Errorf("billing = %v", got["billing"])
	}
}

func TestFoldInstanceResources_ReadsCommittedAndNonHeap(t *testing.T) {
	got := foldInstanceResources(map[string][]gaugeReading{"pod": {
		{metric: "jvm.memory.used", heap: true, peak: 300e6},
		{metric: "jvm.memory.used", heap: false, peak: 120e6},
		{metric: "jvm.memory.committed", heap: true, peak: 3600e6},
		{metric: "jvm.memory.committed", heap: false, peak: 130e6},
		{metric: "jvm.memory.limit", heap: true, peak: 4000e6},
	}}, nil, 3600)["pod"]

	if !near(got.HeapCommittedBytes, 3600e6) {
		t.Errorf("committed = %v, want the heap's alone", got.HeapCommittedBytes)
	}
	if !near(got.NonHeapBytes, 120e6) {
		t.Errorf("non-heap = %v, want what is used, not committed", got.NonHeapBytes)
	}
	if !near(got.HeapUsedBytes, 300e6) || !near(got.MemoryBytes, 420e6) {
		t.Errorf("used = %v, memory = %v: committed must not leak into them", got.HeapUsedBytes, got.MemoryBytes)
	}
}

func TestResourceQueries(t *testing.T) {
	f := resourceWindow()
	f.AllowedServices = []string{"orders"}

	sql, args := buildResourceContainersQuery("helios", f)
	for _, want := range []string{"container.memory.usage.total", "container.memory.usage.limit", "container.cpu.utilization", "service_name IN"} {
		if !strings.Contains(sql, want) {
			t.Errorf("containers query lacks %q:\n%s", want, sql)
		}
	}
	// docker_stats knows nothing of environments: filtering on one exactly
	// would hide every container the moment a reader picks production.
	if !strings.Contains(sql, "deployment_env IN (?, '')") {
		t.Errorf("containers query should keep rows with no environment:\n%s", sql)
	}
	if len(args) == 0 {
		t.Error("no args")
	}

	sql, args = buildContainerFloorsQuery("helios", f)
	if !strings.Contains(sql, "min(") || !slices.Contains(args, any("container.memory.usage.total")) {
		t.Errorf("floors query:\n%s\nargs: %v", sql, args)
	}

	// The host's size is compared and never shown, so a team scoped to its own
	// services must still be able to tell that its container has no limit.
	sql, _ = buildHostMemoryQuery("helios", f)
	if strings.Contains(sql, "service_name IN") {
		t.Errorf("host memory query is scoped:\n%s", sql)
	}
	if !strings.Contains(sql, "system.memory.usage") || !strings.Contains(sql, "slab") {
		t.Errorf("host memory query, slab is already inside used:\n%s", sql)
	}

	sql, args = buildRuntimeInstancesQuery("helios", f)
	if !strings.Contains(sql, "service_name IN") || !slices.Contains(args, any("jvm.memory.used")) {
		t.Errorf("runtime instances query:\n%s\nargs: %v", sql, args)
	}
}

// Node sends no heap limit, and the bytes it uses are still a fact: without them
// a container at 99% with 26 MiB of heap could not be told from a full heap.
func TestFoldInstanceResources_ReadsAHeapWithNoLimit(t *testing.T) {
	got := foldInstanceResources(map[string][]gaugeReading{"pod": {
		{metric: "v8js.memory.heap.used", peak: 30e6},
	}}, nil, 3600)["pod"]
	if !near(got.HeapUsedBytes, 30e6) || got.HeapLimitBytes != 0 {
		t.Errorf("heap = %v of %v", got.HeapUsedBytes, got.HeapLimitBytes)
	}
	if got.HeapFraction() != 0 {
		t.Errorf("fraction = %v, a share of no limit is not a share", got.HeapFraction())
	}
}
