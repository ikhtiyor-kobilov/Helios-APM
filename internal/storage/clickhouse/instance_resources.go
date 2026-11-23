package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// What each process's runtime says about its machine.
//
// Metric names are OpenTelemetry's semantic conventions, the current ones and
// the process.runtime.* ones the older agents still send, for the four
// runtimes that report them: JVM, Go, Node and .NET. A name not on these lists
// is not guessed at — a wrong "CPU" is worse than a dash.

var (
	// cpuMetrics are shares of the machine, unit "1". Not
	// container.cpu.utilization: docker_stats sends it as a percentage of one
	// core under the same unit, and it is a share only beside the container's
	// core count — which the investigation pairs and this panel does not.
	cpuMetrics = []string{
		"process.cpu.utilization",
		"jvm.cpu.recent_utilization",
		"process.runtime.jvm.cpu.utilization",
	}
	// memoryMetrics are in order of preference: resident memory is the
	// process's whole footprint, a runtime's own figure only its managed part.
	// A container's memory is not on this list: docker_stats points carry no
	// service.instance.id, so per instance they would all fold into one blank
	// row. The resources page reads them per container instead.
	memoryMetrics = []string{
		"process.memory.usage",
		"jvm.memory.used",
		"process.runtime.jvm.memory.usage",
		"go.memory.used",
		"process.runtime.go.mem.heap_alloc",
		"v8js.memory.heap.used",
		"dotnet.process.memory.working_set",
	}
	// heapPairs are a managed heap's use and its ceiling, reported together.
	heapPairs = []struct{ used, limit string }{
		{"jvm.memory.used", "jvm.memory.limit"},
		{"process.runtime.jvm.memory.usage", "process.runtime.jvm.memory.limit"},
		{"v8js.memory.heap.used", "v8js.memory.heap.limit"},
		{"go.memory.used", "go.memory.limit"},
	}
	// committedMetrics are what a JVM took from the operating system, in use
	// or not: the number that looks like the process's size from outside.
	committedMetrics = []string{"jvm.memory.committed", "process.runtime.jvm.memory.committed"}
	threadMetrics    = []string{
		"jvm.thread.count",
		"process.runtime.jvm.threads.count",
		"process.thread.count",
		"go.goroutine.count",
		"process.runtime.go.goroutines",
		"dotnet.thread_pool.thread.count",
		"process.runtime.dotnet.thread_pool.threads.count",
	}
	// gcMetrics are time spent collecting, as a histogram of pauses or a
	// counter of total pause time.
	gcMetrics = []string{
		"jvm.gc.duration",
		"process.runtime.jvm.gc.duration",
		"v8js.gc.duration",
		"dotnet.gc.pause.time",
		"process.runtime.go.gc.pause_total_ns",
	}
)

// jvmScoped are the metrics whose series split heap from non-heap.
var jvmScoped = map[string]bool{
	"jvm.memory.used": true, "jvm.memory.limit": true,
	"process.runtime.jvm.memory.usage": true, "process.runtime.jvm.memory.limit": true,
	"jvm.memory.committed": true, "process.runtime.jvm.memory.committed": true,
}

func gaugeMetricNames() []string {
	names := append([]string{}, cpuMetrics...)
	names = append(names, memoryMetrics...)
	names = append(names, threadMetrics...)
	names = append(names, committedMetrics...)
	for _, pair := range heapPairs {
		names = append(names, pair.limit)
	}
	return dedupe(names)
}

func dedupe(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// buildInstanceGaugeQuery reads the level metrics per instance.
//
// Series are summed at each timestamp before the peak is taken: a JVM reports
// one series per memory pool and a CPU gauge one per state, and the process's
// figure is their sum at one moment — not the largest single pool. Idle CPU is
// left out of that sum, or every process would read as 100% busy.
func buildInstanceGaugeQuery(db string, f model.InstanceFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIn("metric_name", gaugeMetricNames())
	p.add("attrs['state'] != 'idle' AND attrs['cpu.mode'] != 'idle'")

	sql := fmt.Sprintf(`SELECT instance, metric, unit, heap, max(v) AS peak, avg(v) AS mean
FROM (
	SELECT
		service_instance_id AS instance,
		metric_name AS metric,
		unit,
		CAST(attrs['jvm.memory.type'] = 'heap' OR attrs['type'] = 'heap', 'Bool') AS heap,
		timestamp,
		sum(value) AS v
	FROM %s.metrics%s
	GROUP BY instance, metric, unit, heap, timestamp
)
GROUP BY instance, metric, unit, heap`, db, p.where())
	return sql, p.args
}

// buildInstanceGCQuery reads time spent collecting, per instance.
//
// A cumulative series is differenced across the window and a delta series
// summed; either way the answer is seconds spent inside the window. Concurrent
// collector cycles (ZGC's, G1's marking) run beside the application rather
// than stopping it, so they are left out: counting them would make a healthy
// ZGC look like it spends half its life paused.
func buildInstanceGCQuery(db string, f model.InstanceFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIn("metric_name", gcMetrics)
	p.add("positionCaseInsensitive(concat(attrs['jvm.gc.name'], attrs['gc']), 'cycles') = 0")
	p.add("positionCaseInsensitive(concat(attrs['jvm.gc.name'], attrs['gc']), 'concurrent') = 0")

	sql := fmt.Sprintf(`SELECT instance, unit, sum(spent) AS spent
FROM (
	SELECT
		service_instance_id AS instance,
		unit,
		if(any(temporality) = 'cumulative',
			greatest(max(if(kind = 'histogram', hist_sum, value)) - min(if(kind = 'histogram', hist_sum, value)), 0),
			sum(if(kind = 'histogram', hist_sum, value))) AS spent
	FROM %s.metrics%s
	GROUP BY instance, metric_name, unit, series_hash
)
GROUP BY instance, unit`, db, p.where())
	return sql, p.args
}

// gaugeReading is one metric's peak and mean for one instance.
type gaugeReading struct {
	metric, unit string
	heap         bool
	peak, mean   float64
}

// InstanceResources reads what each instance's runtime reported.
func (q *Queries) InstanceResources(ctx context.Context, f model.InstanceFilter) (map[string]model.InstanceResources, error) {
	readings := map[string][]gaugeReading{}

	sql, args := buildInstanceGaugeQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query instance resources: %w", err)
	}
	for rows.Next() {
		var (
			instance string
			r        gaugeReading
		)
		if err := rows.Scan(&instance, &r.metric, &r.unit, &r.heap, &r.peak, &r.mean); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan instance resource: %w", err)
		}
		readings[instance] = append(readings[instance], r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate instance resources: %w", err)
	}

	gc := map[string]float64{}
	sql, args = buildInstanceGCQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query instance gc: %w", err)
	}
	for rows.Next() {
		var (
			instance, unit string
			spent          float64
		)
		if err := rows.Scan(&instance, &unit, &spent); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan instance gc: %w", err)
		}
		gc[instance] += spent * secondsPer(unit)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate instance gc: %w", err)
	}

	return foldInstanceResources(readings, gc, f.Range.Duration().Seconds()), nil
}

// foldInstanceResources turns raw readings into one figure per resource.
func foldInstanceResources(readings map[string][]gaugeReading, gc map[string]float64, windowSeconds float64) map[string]model.InstanceResources {
	out := make(map[string]model.InstanceResources, len(readings)+len(gc))
	for instance, rs := range readings {
		var res model.InstanceResources
		byMetric := map[string][]gaugeReading{}
		for _, r := range rs {
			byMetric[r.metric] = append(byMetric[r.metric], r)
		}

		for _, name := range cpuMetrics {
			for _, r := range byMetric[name] {
				res.CPUPeak = maxFloat(res.CPUPeak, share(r.peak, r.unit))
				res.CPUMean = maxFloat(res.CPUMean, share(r.mean, r.unit))
			}
			if res.CPUPeak > 0 {
				break
			}
		}

		for _, name := range memoryMetrics {
			// Heap and non-heap are separate rows of one JVM metric; the
			// process's managed memory is both.
			total := 0.0
			for _, r := range byMetric[name] {
				total += r.peak
			}
			if total > 0 {
				res.MemoryBytes = total
				break
			}
		}

		for _, pair := range heapPairs {
			used := heapSide(byMetric[pair.used], jvmScoped[pair.used])
			limit := heapSide(byMetric[pair.limit], jvmScoped[pair.limit])
			// A runtime may report what it uses and no ceiling, as Node's SDK
			// does. A pair with both wins over one with only the first.
			if used > 0 && res.HeapUsedBytes == 0 {
				res.HeapUsedBytes = used
			}
			if used > 0 && limit > 0 {
				res.HeapUsedBytes, res.HeapLimitBytes = used, limit
				break
			}
		}

		for _, name := range committedMetrics {
			res.HeapCommittedBytes = maxFloat(res.HeapCommittedBytes, heapSide(byMetric[name], true))
		}
		for _, name := range []string{"jvm.memory.used", "process.runtime.jvm.memory.usage"} {
			for _, r := range byMetric[name] {
				if !r.heap {
					res.NonHeapBytes = maxFloat(res.NonHeapBytes, r.peak)
				}
			}
		}

		for _, name := range threadMetrics {
			for _, r := range byMetric[name] {
				res.Threads = maxFloat(res.Threads, r.peak)
			}
			if res.Threads > 0 {
				break
			}
		}
		out[instance] = res
	}

	if windowSeconds > 0 {
		for instance, seconds := range gc {
			res := out[instance]
			res.GCShare = min(seconds/windowSeconds, 1)
			out[instance] = res
		}
	}

	for instance, res := range out {
		if res == (model.InstanceResources{}) {
			delete(out, instance)
		}
	}
	return out
}

// heapSide is the heap half of a JVM memory metric, or the whole of any other.
func heapSide(rs []gaugeReading, jvm bool) float64 {
	total := 0.0
	for _, r := range rs {
		if jvm && !r.heap {
			continue
		}
		total += r.peak
	}
	return total
}

// share reads a utilisation onto 0..1 by its unit. OTLP's "1" is already a
// share; "%" is not; anything else was not a utilisation to begin with.
func share(v float64, unit string) float64 {
	switch strings.TrimSpace(unit) {
	case "%":
		v /= 100
	case "1", "":
	default:
		return 0
	}
	switch {
	case v < 0:
		return 0
	case v > 1:
		return 1
	}
	return v
}

// secondsPer converts a duration unit onto seconds.
func secondsPer(unit string) float64 {
	switch strings.TrimSpace(unit) {
	case "ms":
		return 1e-3
	case "us":
		return 1e-6
	case "ns":
		return 1e-9
	default:
		return 1
	}
}
