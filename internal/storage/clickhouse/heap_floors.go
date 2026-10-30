package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The heap a leak shows in, per runtime, in order of preference: the managed
// heap where the runtime names one, the process's footprint where it does
// not. One per instance — the first it reports — because the floors of two
// different measurements are not one line.
var heapFloorMetrics = []string{
	"jvm.memory.used",
	"process.runtime.jvm.memory.usage",
	"v8js.memory.heap.used",
	"go.memory.used",
	"process.runtime.go.mem.heap_alloc",
	"dotnet.process.memory.working_set",
	"process.memory.usage",
}

// heapOnly keeps a JVM metric's heap pools and drops metaspace and code
// cache, which grow on their own schedule and are not what leaks.
const heapOnly = `(metric_name NOT IN ('jvm.memory.used', 'process.runtime.jvm.memory.usage', 'jvm.memory.limit', 'process.runtime.jvm.memory.limit')
	OR attrs['jvm.memory.type'] = 'heap' OR attrs['type'] = 'heap')`

// buildHeapFloorsQuery reads each instance's heap floor per bucket: series
// summed at each timestamp (a JVM sends one per pool), then the lowest of
// those sums in the bucket.
func buildHeapFloorsQuery(db string, f model.HeapFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIn("metric_name", heapFloorMetrics)
	p.add(heapOnly)

	sql := fmt.Sprintf(`SELECT instance, metric, bucket, min(v) AS floor
FROM (
	SELECT
		service_instance_id AS instance,
		metric_name AS metric,
		toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS bucket,
		timestamp,
		sum(value) AS v
	FROM %s.metrics%s
	GROUP BY instance, metric, bucket, timestamp
)
GROUP BY instance, metric, bucket
ORDER BY instance, metric, bucket`, db, p.where())
	return sql, append([]any{stepSeconds, stepSeconds}, p.args...)
}

// buildHeapLimitsQuery reads each instance's heap ceiling, where its runtime
// reports one.
func buildHeapLimitsQuery(db string, f model.HeapFilter) (string, []any) {
	limits := make([]string, 0, len(heapPairs))
	for _, pair := range heapPairs {
		limits = append(limits, pair.limit)
	}
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIn("metric_name", limits)
	p.add(heapOnly)

	sql := fmt.Sprintf(`SELECT instance, metric, max(v) AS ceiling
FROM (
	SELECT service_instance_id AS instance, metric_name AS metric, timestamp, sum(value) AS v
	FROM %s.metrics%s
	GROUP BY instance, metric, timestamp
)
GROUP BY instance, metric`, db, p.where())
	return sql, p.args
}

// heapKey is one instance's one metric.
type heapKey struct{ instance, metric string }

// HeapFloors reads the heap floors of a service's processes.
func (q *Queries) HeapFloors(ctx context.Context, f model.HeapFilter) ([]model.HeapSeries, error) {
	floors := map[heapKey][]model.HeapFloor{}

	sql, args := buildHeapFloorsQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query heap floors: %w", err)
	}
	for rows.Next() {
		var (
			k      heapKey
			bucket time.Time
			floor  float64
		)
		if err := rows.Scan(&k.instance, &k.metric, &bucket, &floor); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan heap floor: %w", err)
		}
		floors[k] = append(floors[k], model.HeapFloor{Timestamp: bucket, Bytes: floor})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate heap floors: %w", err)
	}

	ceilings := map[heapKey]float64{}
	sql, args = buildHeapLimitsQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query heap limits: %w", err)
	}
	for rows.Next() {
		var (
			k       heapKey
			ceiling float64
		)
		if err := rows.Scan(&k.instance, &k.metric, &ceiling); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan heap limit: %w", err)
		}
		ceilings[k] = ceiling
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate heap limits: %w", err)
	}

	return foldHeapSeries(floors, ceilings), nil
}

// foldHeapSeries keeps one series per instance — its most preferred heap
// metric — with the ceiling that metric is paired with, ordered by instance.
func foldHeapSeries(floors map[heapKey][]model.HeapFloor, ceilings map[heapKey]float64) []model.HeapSeries {
	limitOf := map[string]string{}
	for _, pair := range heapPairs {
		limitOf[pair.used] = pair.limit
	}
	instances := map[string]bool{}
	for k := range floors {
		instances[k.instance] = true
	}

	out := make([]model.HeapSeries, 0, len(instances))
	for instance := range instances {
		for _, metric := range heapFloorMetrics {
			points := floors[heapKey{instance, metric}]
			if len(points) == 0 {
				continue
			}
			out = append(out, model.HeapSeries{
				Instance:   instance,
				Metric:     metric,
				LimitBytes: ceilings[heapKey{instance, limitOf[metric]}],
				Floors:     points,
			})
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Instance < out[j].Instance })
	return out
}
