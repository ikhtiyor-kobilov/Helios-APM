package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// What each service holds of its machine, for every language at once.
//
// Two sources, joined on the service's name because that is all they share: the
// container runtime (docker_stats), which sees every language from the outside,
// and the runtime's own metrics, which see one from the inside. A container's
// points carry no service.instance.id, so a replica on one side cannot be paired
// with a replica on the other.

const (
	containerMemoryMetric = "container.memory.usage.total"
	containerLimitMetric  = "container.memory.usage.limit"
	containerCPUMetric    = "container.cpu.utilization"
	containerQuotaMetric  = "container.cpu.limit"
	containerThrottled    = "container.cpu.throttling_data.throttled_periods"
	containerPeriods      = "container.cpu.throttling_data.periods"

	// A replica that last reported this long before its service's newest has
	// stopped: a restart gives a container and most runtimes a new id, and the
	// old one is not a second replica. Five minutes outlasts the slowest export
	// interval the SDKs default to.
	stoppedAfter = 5 * time.Minute

	// Docker reports the host's memory as the limit of a container with none.
	// A little below it, because the two are read differently.
	hostLimitShare = 0.97

	// One hour of telemetry names a service's language as well as any more.
	languageLookback = time.Hour

	// Per-service reads run four at a time, as the other per-service reads do.
	resourceReadsAtOnce = 4
)

// containerRow is one container's window, as read.
type containerRow struct {
	service, id, name, host string
	lastSeen                time.Time
	memoryPeak, memoryLimit float64
	// cpuMean and cpuPeak are percentages of one core: 250 is two and a half.
	cpuMean, cpuPeak, cpuLimit float64
	throttled, periods         float64
}

// instanceSeen is one process that reported runtime metrics in the window.
type instanceSeen struct {
	service, instance string
	lastSeen          time.Time
}

// containerPredicates keeps rows with no environment: docker_stats has no idea
// of one, and filtering on it exactly would empty the page at the first click.
func containerPredicates(f model.ResourceFilter) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env IN (?, '')", f.Environment)
	p.addScope("service_name", f.AllowedServices)
	return p
}

func buildResourceContainersQuery(db string, f model.ResourceFilter) (string, []any) {
	p := containerPredicates(f)
	p.addIn("metric_name", []string{containerMemoryMetric, containerLimitMetric, containerCPUMetric, containerQuotaMetric, containerThrottled, containerPeriods})
	sql := fmt.Sprintf(`SELECT service_name, resource_attrs['container.id'] AS container,
	argMax(resource_attrs['container.name'], timestamp) AS name,
	argMax(resource_attrs['host.name'], timestamp) AS host,
	max(timestamp) AS last_seen,
	maxIf(value, metric_name = '%[3]s') AS memory_peak,
	maxIf(value, metric_name = '%[4]s') AS memory_limit,
	ifNotFinite(avgIf(value, metric_name = '%[5]s'), 0) AS cpu_mean,
	maxIf(value, metric_name = '%[5]s') AS cpu_peak,
	maxIf(value, metric_name = '%[6]s') AS cpu_limit,
	maxIf(value, metric_name = '%[7]s') - minIf(value, metric_name = '%[7]s') AS throttled,
	maxIf(value, metric_name = '%[8]s') - minIf(value, metric_name = '%[8]s') AS periods
FROM %[1]s.metrics%[2]s
GROUP BY service_name, container
HAVING container != ''`, db, p.where(), containerMemoryMetric, containerLimitMetric, containerCPUMetric, containerQuotaMetric, containerThrottled, containerPeriods)
	return sql, p.args
}

// buildContainerFloorsQuery is each container's lowest memory per bucket: for a
// language with no heap metric, what tells memory that returns from memory
// that stays.
func buildContainerFloorsQuery(db string, f model.ResourceFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())
	p := containerPredicates(f)
	p.add("metric_name = ?", containerMemoryMetric)
	sql := fmt.Sprintf(`SELECT resource_attrs['container.id'] AS container,
	toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS bucket,
	min(value) AS floor
FROM %s.metrics%s
GROUP BY container, bucket
ORDER BY container, bucket`, db, p.where())
	return sql, append([]any{stepSeconds, stepSeconds}, p.args...)
}

// buildHostMemoryQuery is each host's total memory, the states added up at one
// moment. Not scoped: it is compared with a limit and never shown, and a team
// scoped to its own services must still learn that its container has no limit.
// The slab states are already inside "used".
//
// One value per state and moment, and the window's median of the totals: the
// maximum took any odd moment for the host's size. A 7-day window once read a
// host above its own memory, so two containers with no limit (Docker reports
// the host's memory as theirs) were told to shrink "their limit" (the host's
// size), while the 24-hour window said, correctly, that they have none.
func buildHostMemoryQuery(db string, f model.ResourceFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("metric_name = 'system.memory.usage'")
	p.add("NOT startsWith(attrs['state'], 'slab')")
	sql := fmt.Sprintf(`SELECT host, quantileExact(0.5)(v) AS total
FROM (
	SELECT host, timestamp, sum(sv) AS v
	FROM (
		SELECT %s AS host, timestamp, attrs['state'] AS state, max(value) AS sv
		FROM %s.metrics%s
		GROUP BY host, timestamp, state
	)
	GROUP BY host, timestamp
)
GROUP BY host`, hostExpr, db, p.where())
	return sql, p.args
}

func buildRuntimeInstancesQuery(db string, f model.ResourceFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)
	p.addIn("metric_name", append(gaugeMetricNames(), gcMetrics...))
	sql := fmt.Sprintf(`SELECT service_name, service_instance_id, max(timestamp) AS last_seen
FROM %s.metrics%s
GROUP BY service_name, service_instance_id`, db, p.where())
	return sql, p.args
}

// buildResourceLanguagesQuery reads the SDK's language from one signal's table.
func buildResourceLanguagesQuery(db, table string, f model.ResourceFilter) (string, []any) {
	from := f.Range.From
	if earliest := f.Range.To.Add(-languageLookback); from.Before(earliest) {
		from = earliest
	}
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", from, f.Range.To)
	p.add("resource_attrs['telemetry.sdk.language'] != ''")
	p.addScope("service_name", f.AllowedServices)
	sql := fmt.Sprintf(`SELECT service_name, any(resource_attrs['telemetry.sdk.language'])
FROM %s.%s%s
GROUP BY service_name`, db, table, p.where())
	return sql, p.args
}

// foldContainers turns the rows into each service's live containers.
func foldContainers(rows []containerRow, floors map[string][]model.HeapFloor, hostMemory map[string]float64) map[string][]model.ContainerFootprint {
	newest := map[string]time.Time{}
	for _, r := range rows {
		if r.lastSeen.After(newest[r.service]) {
			newest[r.service] = r.lastSeen
		}
	}

	out := map[string][]model.ContainerFootprint{}
	for _, r := range rows {
		if newest[r.service].Sub(r.lastSeen) > stoppedAfter {
			continue
		}
		c := model.ContainerFootprint{
			ID: r.id, Name: r.name, Host: r.host,
			MemoryPeakBytes: r.memoryPeak, MemoryLimitBytes: r.memoryLimit,
			CPUMeanCores: r.cpuMean / 100, CPUPeakCores: r.cpuPeak / 100, CPULimitCores: r.cpuLimit,
			Floors: floors[r.id],
		}
		if host := hostMemory[r.host]; host > 0 && r.memoryLimit >= hostLimitShare*host {
			c.Unlimited, c.MemoryLimitBytes = true, 0
		}
		if r.periods >= minThrottlePeriods {
			c.CPUThrottled = clampShare(r.throttled / r.periods)
		}
		out[r.service] = append(out[r.service], c)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	}
	return out
}

// liveInstances is, per service, the instances still reporting at its end.
func liveInstances(seen []instanceSeen) map[string]map[string]bool {
	newest := map[string]time.Time{}
	for _, s := range seen {
		if s.lastSeen.After(newest[s.service]) {
			newest[s.service] = s.lastSeen
		}
	}
	out := map[string]map[string]bool{}
	for _, s := range seen {
		if newest[s.service].Sub(s.lastSeen) > stoppedAfter {
			continue
		}
		if out[s.service] == nil {
			out[s.service] = map[string]bool{}
		}
		out[s.service][s.instance] = true
	}
	return out
}

// ResourceFootprints reads every service's containers and runtimes in the window.
func (q *Queries) ResourceFootprints(ctx context.Context, f model.ResourceFilter) ([]model.ServiceFootprint, error) {
	rows, err := q.resourceContainers(ctx, f)
	if err != nil {
		return nil, err
	}
	floors, err := q.containerFloors(ctx, f)
	if err != nil {
		return nil, err
	}
	hosts, err := q.hostMemory(ctx, f)
	if err != nil {
		return nil, err
	}
	containers := foldContainers(rows, floors, hosts)

	seen, err := q.runtimeInstances(ctx, f)
	if err != nil {
		return nil, err
	}
	live := liveInstances(seen)

	languages := map[string]string{}
	for _, table := range []string{"metrics", "spans"} {
		if err := q.resourceLanguages(ctx, f, table, languages); err != nil {
			return nil, err
		}
	}

	processes, err := q.resourceProcesses(ctx, f, live)
	if err != nil {
		return nil, err
	}

	names := map[string]bool{}
	for name := range containers {
		names[name] = true
	}
	for name := range processes {
		names[name] = true
	}
	out := make([]model.ServiceFootprint, 0, len(names))
	for name := range names {
		out = append(out, model.ServiceFootprint{
			Service: name, Language: languages[name],
			Containers: containers[name], Processes: processes[name],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Service < out[j].Service })
	return out, nil
}

func (q *Queries) resourceContainers(ctx context.Context, f model.ResourceFilter) ([]containerRow, error) {
	sql, args := buildResourceContainersQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query resource containers: %w", err)
	}
	defer rows.Close()

	var out []containerRow
	for rows.Next() {
		var r containerRow
		if err := rows.Scan(&r.service, &r.id, &r.name, &r.host, &r.lastSeen,
			&r.memoryPeak, &r.memoryLimit, &r.cpuMean, &r.cpuPeak, &r.cpuLimit, &r.throttled, &r.periods); err != nil {
			return nil, fmt.Errorf("scan resource container: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (q *Queries) containerFloors(ctx context.Context, f model.ResourceFilter) (map[string][]model.HeapFloor, error) {
	sql, args := buildContainerFloorsQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query container floors: %w", err)
	}
	defer rows.Close()

	out := map[string][]model.HeapFloor{}
	for rows.Next() {
		var (
			container string
			floor     model.HeapFloor
		)
		if err := rows.Scan(&container, &floor.Timestamp, &floor.Bytes); err != nil {
			return nil, fmt.Errorf("scan container floor: %w", err)
		}
		out[container] = append(out[container], floor)
	}
	return out, rows.Err()
}

func (q *Queries) hostMemory(ctx context.Context, f model.ResourceFilter) (map[string]float64, error) {
	sql, args := buildHostMemoryQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query host memory: %w", err)
	}
	defer rows.Close()

	out := map[string]float64{}
	for rows.Next() {
		var (
			host  string
			total float64
		)
		if err := rows.Scan(&host, &total); err != nil {
			return nil, fmt.Errorf("scan host memory: %w", err)
		}
		out[host] = total
	}
	return out, rows.Err()
}

func (q *Queries) runtimeInstances(ctx context.Context, f model.ResourceFilter) ([]instanceSeen, error) {
	sql, args := buildRuntimeInstancesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query runtime instances: %w", err)
	}
	defer rows.Close()

	var out []instanceSeen
	for rows.Next() {
		var s instanceSeen
		if err := rows.Scan(&s.service, &s.instance, &s.lastSeen); err != nil {
			return nil, fmt.Errorf("scan runtime instance: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (q *Queries) resourceLanguages(ctx context.Context, f model.ResourceFilter, table string, into map[string]string) error {
	sql, args := buildResourceLanguagesQuery(q.db(), table, f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("query %s languages: %w", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var service, language string
		if err := rows.Scan(&service, &language); err != nil {
			return fmt.Errorf("scan %s language: %w", table, err)
		}
		into[service] = language
	}
	return rows.Err()
}

// resourceProcesses reads each service's runtimes through the same two reads
// the service page uses, so the two pages cannot disagree about a process.
func (q *Queries) resourceProcesses(ctx context.Context, f model.ResourceFilter, live map[string]map[string]bool) (map[string][]model.ProcessFootprint, error) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		slots    = make(chan struct{}, resourceReadsAtOnce)
		out      = make(map[string][]model.ProcessFootprint, len(live))
	)
	for service, instances := range live {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			processes, err := q.serviceProcesses(ctx, f, service, instances)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			if len(processes) > 0 {
				out[service] = processes
			}
		}()
	}
	wg.Wait()
	return out, firstErr
}

func (q *Queries) serviceProcesses(ctx context.Context, f model.ResourceFilter, service string, instances map[string]bool) ([]model.ProcessFootprint, error) {
	resources, err := q.InstanceResources(ctx, model.InstanceFilter{Range: f.Range, Service: service, Environment: f.Environment})
	if err != nil {
		return nil, err
	}
	series, err := q.HeapFloors(ctx, model.HeapFilter{Range: f.Range, Service: service, Environment: f.Environment, Step: f.Step})
	if err != nil {
		return nil, err
	}

	byInstance := make(map[string]*model.HeapSeries, len(series))
	for i := range series {
		byInstance[series[i].Instance] = &series[i]
	}
	out := []model.ProcessFootprint{}
	for instance := range instances {
		res, reported := resources[instance]
		heap := byInstance[instance]
		if !reported && heap == nil {
			continue
		}
		out = append(out, model.ProcessFootprint{Instance: instance, Resources: res, Heap: heap})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Instance < out[j].Instance })
	return out, nil
}
