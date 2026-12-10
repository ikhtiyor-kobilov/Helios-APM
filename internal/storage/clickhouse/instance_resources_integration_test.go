//go:build integration

package clickhouse_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// The resource reads run against a real server: the per-timestamp sum, the
// heap flag and the cumulative difference are all SQL the unit tests can only
// look at.
func TestQueries_InstanceResourcesReadWhatAJVMReports(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".metrics DELETE WHERE service_name = ?", service)
	})

	at := bucketStart()
	start := at.Add(-time.Hour)
	point := func(ts time.Time, name, unit string, kind model.PointKind, value float64, attrs map[string]string) model.MetricPoint {
		return model.MetricPoint{
			Timestamp: ts, StartTimestamp: start, Name: name, Unit: unit, Kind: kind,
			Temporality: model.TemporalityCumulative,
			ServiceName: service, ServiceInstanceID: "pod-a", DeploymentEnv: "itest",
			Attributes: attrs, Value: value,
		}
	}
	heap := map[string]string{"jvm.memory.type": "heap", "jvm.memory.pool.name": "G1 Old Gen"}
	eden := map[string]string{"jvm.memory.type": "heap", "jvm.memory.pool.name": "G1 Eden Space"}
	meta := map[string]string{"jvm.memory.type": "non_heap", "jvm.memory.pool.name": "Metaspace"}

	var points []model.MetricPoint
	for i, ts := range []time.Time{at, at.Add(time.Minute)} {
		points = append(points,
			point(ts, "jvm.cpu.recent_utilization", "1", model.PointGauge, 0.2+0.6*float64(i), nil),
			point(ts, "jvm.memory.used", "By", model.PointSum, 600e6, heap),
			point(ts, "jvm.memory.used", "By", model.PointSum, 200e6, eden),
			point(ts, "jvm.memory.used", "By", model.PointSum, 100e6, meta),
			point(ts, "jvm.memory.limit", "By", model.PointSum, 1000e6, heap),
			point(ts, "jvm.thread.count", "{thread}", model.PointSum, 40, map[string]string{"jvm.thread.daemon": "true"}),
			point(ts, "jvm.thread.count", "{thread}", model.PointSum, 10, map[string]string{"jvm.thread.daemon": "false"}),
		)
		gcPause := model.MetricPoint{
			Timestamp: ts, StartTimestamp: start, Name: "jvm.gc.duration", Unit: "s", Kind: model.PointHistogram,
			Temporality: model.TemporalityCumulative,
			ServiceName: service, ServiceInstanceID: "pod-a", DeploymentEnv: "itest",
			Attributes: map[string]string{"jvm.gc.name": "G1 Young Generation"},
			Count:      uint64(100 + i), Sum: 50 + 6*float64(i), // six seconds inside the window
		}
		points = append(points, gcPause)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, points); err != nil {
		t.Fatalf("WriteMetrics: %v", err)
	}

	f := model.InstanceFilter{Service: service, Range: testRange(at)}
	got, err := chstore.NewQueries(client).InstanceResources(ctx, f)
	if err != nil {
		t.Fatalf("InstanceResources: %v", err)
	}
	res, ok := got["pod-a"]
	if !ok {
		t.Fatalf("no resources for pod-a: %+v", got)
	}
	if math.Abs(res.CPUPeak-0.8) > 1e-9 {
		t.Errorf("cpu peak = %v, want 0.8", res.CPUPeak)
	}
	if res.MemoryBytes != 900e6 {
		t.Errorf("memory = %v, want every pool summed at one moment (900MB)", res.MemoryBytes)
	}
	if res.HeapUsedBytes != 800e6 || res.HeapLimitBytes != 1000e6 {
		t.Errorf("heap = %v of %v, want 800MB of 1000MB", res.HeapUsedBytes, res.HeapLimitBytes)
	}
	if res.Threads != 50 {
		t.Errorf("threads = %v, want daemon and non-daemon together (50)", res.Threads)
	}
	if want := 6 / f.Range.Duration().Seconds(); math.Abs(res.GCShare-want) > 1e-9 {
		t.Errorf("gc share = %v, want %v (six seconds of the window)", res.GCShare, want)
	}
}

// A bursty container and a busy one, read through the real quartiles: one
// scrape at the limit among thirty-nine idle ones is not saturation, a third
// of the window at the limit is. (At exactly a quarter the quantile
// interpolates between the two levels, so the line is not tested on.)
func TestQueries_ResourcesJudgeContainerCPUByTheLevelHeld(t *testing.T) {
	client := connect(t)
	bursty, busy := uniqueService(t)+"_bursty", uniqueService(t)+"_busy"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".metrics DELETE WHERE service_name IN (?, ?)", bursty, busy)
	})

	at := bucketStart()
	var points []model.MetricPoint
	for _, service := range []string{bursty, busy} {
		for i := 0; i < 40; i++ {
			percent := 0.0
			if service == bursty && i == 20 || service == busy && i%3 == 0 {
				percent = 74 // of one core, under a 0.75-core limit
			}
			resource := map[string]string{"container.id": service}
			ts := at.Add(time.Duration(i) * 15 * time.Second)
			points = append(points,
				model.MetricPoint{Timestamp: ts, Name: "container.cpu.utilization", Unit: "1", Kind: model.PointGauge,
					ServiceName: service, DeploymentEnv: "itest", ResourceAttributes: resource, Value: percent},
				model.MetricPoint{Timestamp: ts, Name: "container.cpu.limit", Unit: "{cpus}", Kind: model.PointGauge,
					ServiceName: service, DeploymentEnv: "itest", ResourceAttributes: resource, Value: 0.75},
			)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, points); err != nil {
		t.Fatalf("WriteMetrics: %v", err)
	}

	got, err := chstore.NewQueries(client).Resources(ctx, model.SignalFilter{
		Range: model.TimeRange{From: at, To: at.Add(10 * time.Minute)}, Services: []string{bursty, busy},
	})
	if err != nil {
		t.Fatalf("Resources: %v", err)
	}
	if got[bursty].Saturated() {
		t.Errorf("one burst in forty scrapes was saturation: CPU = %v", got[bursty].CPU)
	}
	if !got[busy].Saturated() {
		t.Errorf("a third of the window at the limit was not saturation: CPU = %v", got[busy].CPU)
	}
}

// Docker reports the host's memory as the limit of a container with none.
// A host read larger than itself over seven days, because the host's size
// was the window's largest moment, and its unlimited containers were told to
// shrink "their limit" (the host's size). Two agents writing the same moment, and one
// odd moment, no longer make the host bigger.
func TestQueries_ResourceFootprintsKnowAContainerWithNoLimit(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	host := service + "-host"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".metrics DELETE WHERE service_name IN (?, ?)", service, "itest-agent")
	})

	const gib = 1 << 30
	at := bucketStart()
	hostRes := map[string]string{"host.name": host}
	containerRes := map[string]string{"container.id": service + "-c1", "container.name": service + ".1", "host.name": host}
	var points []model.MetricPoint
	gauge := func(ts time.Time, svc, name string, res, attrs map[string]string, v float64) model.MetricPoint {
		return model.MetricPoint{Timestamp: ts, Name: name, Unit: "By", Kind: model.PointGauge, ServiceName: svc,
			ResourceAttributes: res, Attributes: attrs, Value: v}
	}
	for i := 0; i < 10; i++ {
		ts := at.Add(time.Duration(i) * 30 * time.Second)
		// The host: 6 GiB in two states, written twice at the same moment
		// (two agents), and once a moment that reads three times its size.
		writers := 1
		if i%2 == 0 {
			writers = 2
		}
		for w := 0; w < writers; w++ {
			used, free := 4.0*gib, 2.0*gib
			if i == 7 {
				used = 16 * gib
			}
			points = append(points,
				gauge(ts, "itest-agent", "system.memory.usage", hostRes, map[string]string{"state": "used"}, used),
				gauge(ts, "itest-agent", "system.memory.usage", hostRes, map[string]string{"state": "free"}, free))
		}
		points = append(points,
			gauge(ts, service, "container.memory.usage.total", containerRes, nil, 120*(1<<20)),
			gauge(ts, service, "container.memory.usage.limit", containerRes, nil, 6*gib))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, points); err != nil {
		t.Fatalf("WriteMetrics: %v", err)
	}

	footprints, err := chstore.NewQueries(client).ResourceFootprints(ctx, model.ResourceFilter{
		Range: model.TimeRange{From: at.Add(-time.Minute), To: at.Add(10 * time.Minute)},
	})
	if err != nil {
		t.Fatalf("ResourceFootprints: %v", err)
	}
	for _, f := range footprints {
		if f.Service != service {
			continue
		}
		if len(f.Containers) != 1 || !f.Containers[0].Unlimited || f.Containers[0].MemoryLimitBytes != 0 {
			t.Fatalf("containers = %+v, want one with no limit", f.Containers)
		}
		return
	}
	t.Fatalf("no footprint for %s", service)
}
