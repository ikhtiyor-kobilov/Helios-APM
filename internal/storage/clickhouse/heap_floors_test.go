package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildHeapFloorsQuery_TakesTheLowestSumPerBucket(t *testing.T) {
	sql, args := buildHeapFloorsQuery("helios", model.HeapFilter{Range: window, Service: "orders", Step: 5 * time.Minute})
	assertBindable(t, sql, args)

	// Pools are summed at a moment first; the floor is the lowest of those.
	if !strings.Contains(sql, "sum(value) AS v") || !strings.Contains(sql, "min(v) AS floor") {
		t.Errorf("a floor is the minimum of the per-moment sum\n%s", sql)
	}
	// Metaspace and code cache are not the heap that leaks.
	if !strings.Contains(sql, "attrs['jvm.memory.type'] = 'heap'") {
		t.Errorf("JVM non-heap pools are not filtered out\n%s", sql)
	}
	if args[0] != int64(300) {
		t.Errorf("step = %v, want 300 seconds", args[0])
	}
}

func TestFoldHeapSeries_OneSeriesPerInstanceFromItsPreferredMetric(t *testing.T) {
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	floor := []model.HeapFloor{{Timestamp: at, Bytes: 1}}
	floors := map[heapKey][]model.HeapFloor{
		// A JVM sends both its heap and its process footprint; the heap wins.
		{"jvm-1", "process.memory.usage"}:   floor,
		{"jvm-1", "jvm.memory.used"}:        floor,
		{"node-1", "v8js.memory.heap.used"}: floor,
	}
	ceilings := map[heapKey]float64{{"jvm-1", "jvm.memory.limit"}: 512}

	got := foldHeapSeries(floors, ceilings)
	if len(got) != 2 {
		t.Fatalf("series = %+v, want one per instance", got)
	}
	if got[0].Instance != "jvm-1" || got[0].Metric != "jvm.memory.used" || got[0].LimitBytes != 512 {
		t.Errorf("jvm-1 = %+v, want its heap with the heap's limit", got[0])
	}
	if got[1].Instance != "node-1" || got[1].LimitBytes != 0 {
		t.Errorf("node-1 = %+v, want its V8 heap and no limit (none was sent)", got[1])
	}
}
