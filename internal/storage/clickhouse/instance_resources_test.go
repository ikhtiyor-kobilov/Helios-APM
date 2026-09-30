package clickhouse

import (
	"math"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestFoldInstanceResourcesJVM(t *testing.T) {
	readings := map[string][]gaugeReading{
		"pod-a": {
			{metric: "jvm.cpu.recent_utilization", unit: "1", peak: 0.92, mean: 0.40},
			{metric: "jvm.memory.used", unit: "By", heap: true, peak: 900e6},
			{metric: "jvm.memory.used", unit: "By", heap: false, peak: 100e6},
			{metric: "jvm.memory.limit", unit: "By", heap: true, peak: 1000e6},
			// A non-heap pool with its own ceiling must not be added to the
			// heap's: metaspace's limit is not the heap's.
			{metric: "jvm.memory.limit", unit: "By", heap: false, peak: 500e6},
			{metric: "jvm.thread.count", unit: "{thread}", peak: 212},
		},
	}
	gc := map[string]float64{"pod-a": 30} // thirty seconds of an hour

	got := foldInstanceResources(readings, gc, 3600)["pod-a"]

	if !near(got.CPUPeak, 0.92) || !near(got.CPUMean, 0.40) {
		t.Errorf("cpu = %v/%v, want 0.40 mean and 0.92 peak", got.CPUMean, got.CPUPeak)
	}
	if !near(got.MemoryBytes, 1000e6) {
		t.Errorf("memory = %v, want heap and non-heap together", got.MemoryBytes)
	}
	if !near(got.HeapUsedBytes, 900e6) || !near(got.HeapLimitBytes, 1000e6) {
		t.Errorf("heap = %v of %v, want 900MB of 1000MB", got.HeapUsedBytes, got.HeapLimitBytes)
	}
	if !near(got.HeapFraction(), 0.9) {
		t.Errorf("heap fraction = %v, want 0.9", got.HeapFraction())
	}
	if !near(got.GCShare, 30.0/3600) {
		t.Errorf("gc share = %v, want %v", got.GCShare, 30.0/3600)
	}
	if got.Threads != 212 {
		t.Errorf("threads = %v, want 212", got.Threads)
	}
}

func TestFoldInstanceResourcesPrefersResidentMemory(t *testing.T) {
	readings := map[string][]gaugeReading{
		"p": {
			{metric: "go.memory.used", unit: "By", peak: 50e6},
			{metric: "process.memory.usage", unit: "By", peak: 80e6},
		},
	}
	if got := foldInstanceResources(readings, nil, 60)["p"].MemoryBytes; got != 80e6 {
		t.Errorf("memory = %v, want the process's resident 80MB over the runtime's 50MB", got)
	}
}

func TestFoldInstanceResourcesReadsPercentAndIgnoresQuantities(t *testing.T) {
	readings := map[string][]gaugeReading{
		"pct": {{metric: "process.cpu.utilization", unit: "%", peak: 75, mean: 50}},
		"odd": {{metric: "process.cpu.utilization", unit: "s", peak: 5000, mean: 5000}},
	}
	out := foldInstanceResources(readings, nil, 60)
	if !near(out["pct"].CPUPeak, 0.75) {
		t.Errorf("75%% became %v", out["pct"].CPUPeak)
	}
	if _, ok := out["odd"]; ok {
		t.Errorf("a CPU figure in seconds was read as a share: %+v", out["odd"])
	}
}

// docker_stats' container.cpu.utilization is a percentage of one core with
// unit "1": an API using half a percent of a core read as 49% busy here. It
// is a share only beside the container's core count, which this panel does
// not pair, so it is not read at all.
func TestFoldInstanceResourcesLeavesDockerCPUAlone(t *testing.T) {
	for _, name := range gaugeMetricNames() {
		if name == "container.cpu.utilization" {
			t.Fatal("container.cpu.utilization is read as a share of the machine")
		}
	}
}

// An instance that sent no metrics has no entry at all, so the row shows a
// dash rather than 0% CPU.
func TestFoldInstanceResourcesOmitsSilentInstances(t *testing.T) {
	out := foldInstanceResources(map[string][]gaugeReading{"quiet": nil}, nil, 60)
	if len(out) != 0 {
		t.Fatalf("out = %+v, want nothing for an instance with no readings", out)
	}
}

func TestFoldInstanceResourcesCapsGCShare(t *testing.T) {
	out := foldInstanceResources(nil, map[string]float64{"p": 120}, 60)
	if out["p"].GCShare != 1 {
		t.Fatalf("gc share = %v, want capped at 1", out["p"].GCShare)
	}
}

func TestInstanceResourceQueries(t *testing.T) {
	f := model.InstanceFilter{Service: "checkout", Range: window, Environment: "prod"}

	gauge, args := buildInstanceGaugeQuery("helios", f)
	for _, want := range []string{"FROM helios.metrics", "service_name = ?", "deployment_env = ?",
		"'jvm.memory.used'", "!= 'idle'", "GROUP BY instance, metric, unit, heap, timestamp"} {
		if !strings.Contains(gauge, want) && !containsArg(args, strings.Trim(want, "'")) {
			t.Errorf("gauge query is missing %q:\n%s", want, gauge)
		}
	}
	if strings.Count(gauge, "?") != len(args) {
		t.Errorf("gauge query has %d placeholders for %d args", strings.Count(gauge, "?"), len(args))
	}

	gc, args := buildInstanceGCQuery("helios", f)
	for _, want := range []string{"cumulative", "hist_sum", "series_hash", "'cycles'", "'concurrent'"} {
		if !strings.Contains(gc, want) {
			t.Errorf("gc query is missing %q:\n%s", want, gc)
		}
	}
	if strings.Count(gc, "?") != len(args) {
		t.Errorf("gc query has %d placeholders for %d args", strings.Count(gc, "?"), len(args))
	}
}
