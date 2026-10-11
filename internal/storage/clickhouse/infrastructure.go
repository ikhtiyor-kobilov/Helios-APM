package clickhouse

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// hostExpr names a host the way buildHostQuery does: the host.name resource
// attribute, or the reporting service where a hostmetrics receiver was given
// none. The two must agree or a host's series join to nothing.
const hostExpr = `if(resource_attrs['host.name'] != '', resource_attrs['host.name'], service_name)`

// Infrastructure reads the hosts and containers a window's metrics describe.
//
// Five reads, each small: the hosts' saturation (shared with the
// investigation, so a host the root-cause panel calls full is the host this
// page calls full), which services report from each host, each host's CPU and
// memory over time, the containers' saturation, and what each container is.
func (q *Queries) Infrastructure(ctx context.Context, f model.InfrastructureFilter) (model.Infrastructure, error) {
	step := boundedStep(f.Step)
	out := model.Infrastructure{Range: f.Range, StepSeconds: int(step.Seconds()),
		Hosts: []model.Host{}, Containers: []model.Container{}}
	signals := model.SignalFilter{Range: f.Range, Environment: f.Environment, AllowedServices: f.AllowedServices}

	snapshots, err := q.Hosts(ctx, signals)
	if err != nil {
		return model.Infrastructure{}, err
	}
	meta, err := q.hostMeta(ctx, f)
	if err != nil {
		return model.Infrastructure{}, err
	}
	series, err := q.hostSeries(ctx, f, step)
	if err != nil {
		return model.Infrastructure{}, err
	}
	for name, snapshot := range snapshots {
		host := model.Host{
			Name: name, CPU: snapshot.CPU, Memory: snapshot.Memory, Disk: snapshot.Disk,
			Saturated: snapshot.Saturated(), Series: series[name],
		}
		if m, ok := meta[name]; ok {
			host.Services, host.LastSeen = m.services, m.lastSeen
		}
		out.Hosts = append(out.Hosts, host)
	}
	sort.Slice(out.Hosts, func(i, j int) bool {
		a, b := out.Hosts[i], out.Hosts[j]
		if a.Saturated != b.Saturated {
			return a.Saturated
		}
		if a.CPU != b.CPU {
			return a.CPU > b.CPU
		}
		return a.Name < b.Name
	})

	containers, err := q.containerSnapshots(ctx, f)
	if err != nil {
		return model.Infrastructure{}, err
	}
	about, err := q.containerMeta(ctx, f)
	if err != nil {
		return model.Infrastructure{}, err
	}
	for service, snapshot := range containers {
		c := model.Container{
			Service: service, CPU: snapshot.CPU, Memory: snapshot.Memory,
			CPUThrottled: snapshot.CPUThrottled, Saturated: snapshot.Saturated(),
		}
		if m, ok := about[service]; ok {
			c.Name, c.Image, c.Host, c.LastSeen = m.name, m.image, m.host, m.lastSeen
		}
		out.Containers = append(out.Containers, c)
	}
	sort.Slice(out.Containers, func(i, j int) bool {
		a, b := out.Containers[i], out.Containers[j]
		if a.Saturated != b.Saturated {
			return a.Saturated
		}
		if a.CPU != b.CPU {
			return a.CPU > b.CPU
		}
		return a.Service < b.Service
	})
	return out, nil
}

func infraPredicates(f model.InfrastructureFilter) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)
	return p
}

type hostInfo struct {
	services []string
	lastSeen time.Time
}

// buildHostMetaQuery lists, per host, the services that report from it and
// when the host itself last reported. A host is only listed when it sent its
// own system metrics: a service tagged with a host.name is not a host.
func buildHostMetaQuery(db string, f model.InfrastructureFilter) (string, []any) {
	p := infraPredicates(f)
	sql := fmt.Sprintf(`SELECT %s AS host,
	arraySort(groupUniqArrayIf(toString(service_name), NOT startsWith(metric_name, 'system.'))) AS services,
	maxIf(timestamp, startsWith(metric_name, 'system.')) AS last_seen
FROM %s.metrics%s
GROUP BY host
HAVING countIf(startsWith(metric_name, 'system.')) > 0`, hostExpr, db, p.where())
	return sql, p.args
}

func (q *Queries) hostMeta(ctx context.Context, f model.InfrastructureFilter) (map[string]hostInfo, error) {
	sql, args := buildHostMetaQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query host meta: %w", err)
	}
	defer rows.Close()

	out := map[string]hostInfo{}
	for rows.Next() {
		var (
			name string
			info hostInfo
		)
		if err := rows.Scan(&name, &info.services, &info.lastSeen); err != nil {
			return nil, fmt.Errorf("scan host meta: %w", err)
		}
		out[name] = info
	}
	return out, rows.Err()
}

// buildHostSeriesQuery is each host's CPU and memory per bucket.
//
// CPU is the complement of idle averaged over the host's cores, memory the
// "used" state's share, as hostmetrics reports them with utilisation enabled.
// A bucket with neither leaves its average undefined; the scan reads that as
// zero, which the console draws as a gap's floor rather than a value.
func buildHostSeriesQuery(db string, f model.InfrastructureFilter, step time.Duration) (string, []any) {
	stepSeconds := int64(step.Seconds())
	p := infraPredicates(f)
	p.add("metric_name IN ('system.cpu.utilization', 'system.memory.utilization')")

	sql := fmt.Sprintf(`SELECT %s AS host,
	toDateTime(intDiv(toUnixTimestamp(timestamp), ?) * ?) AS bucket,
	1 - avgIf(value, metric_name = 'system.cpu.utilization' AND attrs['state'] = 'idle') AS cpu,
	avgIf(value, metric_name = 'system.memory.utilization' AND attrs['state'] = 'used') AS memory
FROM %s.metrics%s
GROUP BY host, bucket
ORDER BY host, bucket`, hostExpr, db, p.where())
	return sql, append([]any{stepSeconds, stepSeconds}, p.args...)
}

func (q *Queries) hostSeries(ctx context.Context, f model.InfrastructureFilter, step time.Duration) (map[string][]model.HostPoint, error) {
	sql, args := buildHostSeriesQuery(q.db(), f, step)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query host series: %w", err)
	}
	defer rows.Close()

	out := map[string][]model.HostPoint{}
	for rows.Next() {
		var (
			host  string
			point model.HostPoint
		)
		if err := rows.Scan(&host, &point.Timestamp, &point.CPU, &point.Memory); err != nil {
			return nil, fmt.Errorf("scan host point: %w", err)
		}
		point.CPU, point.Memory = fraction(point.CPU), fraction(point.Memory)
		out[host] = append(out[host], point)
	}
	return out, rows.Err()
}

// fraction clamps a utilisation into 0..1 and reads an undefined average —
// a bucket with no samples of that metric — as zero. A CPU of 1 - NaN is
// "nothing said", and 1.0 would be a host on fire.
func fraction(v float64) float64 {
	switch {
	case math.IsNaN(v), math.IsInf(v, 0), v < 0:
		return 0
	case v > 1:
		return 1
	default:
		return v
	}
}

// buildContainerQuery is buildResourceQuery narrowed to docker_stats, so the
// containers fold through the same code the investigation uses: CPU against
// the container's own limit, throttling paired within one container.
func buildContainerQuery(db string, f model.InfrastructureFilter) (string, []any) {
	p := infraPredicates(f)
	p.add("startsWith(metric_name, 'container.')")
	sql := fmt.Sprintf(`SELECT service_name, resource_attrs['container.id'] AS container, metric_name, unit, attrs['state'] AS state,
       max(value) AS peak, min(value) AS trough, quantiles(0.25, 0.75)(value) AS quartiles
FROM %s.metrics%s
GROUP BY service_name, container, metric_name, unit, state`, db, p.where())
	return sql, p.args
}

func (q *Queries) containerSnapshots(ctx context.Context, f model.InfrastructureFilter) (map[string]model.ResourceSnapshot, error) {
	sql, args := buildContainerQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query containers: %w", err)
	}
	defer rows.Close()

	var read []resourceRow
	for rows.Next() {
		var r resourceRow
		var quartiles []float64
		if err := rows.Scan(&r.service, &r.container, &r.metric, &r.unit, &r.state, &r.peak, &r.trough, &quartiles); err != nil {
			return nil, fmt.Errorf("scan container: %w", err)
		}
		r.setQuartiles(quartiles)
		read = append(read, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate containers: %w", err)
	}
	return snapshotsFrom(read), nil
}

type containerInfo struct {
	name, image, host string
	lastSeen          time.Time
}

func buildContainerMetaQuery(db string, f model.InfrastructureFilter) (string, []any) {
	p := infraPredicates(f)
	p.add("startsWith(metric_name, 'container.')")
	sql := fmt.Sprintf(`SELECT service_name,
	argMax(resource_attrs['container.name'], timestamp)       AS name,
	argMax(resource_attrs['container.image.name'], timestamp) AS image,
	argMax(resource_attrs['host.name'], timestamp)            AS host,
	max(timestamp) AS last_seen
FROM %s.metrics%s
GROUP BY service_name`, db, p.where())
	return sql, p.args
}

func (q *Queries) containerMeta(ctx context.Context, f model.InfrastructureFilter) (map[string]containerInfo, error) {
	sql, args := buildContainerMetaQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query container meta: %w", err)
	}
	defer rows.Close()

	out := map[string]containerInfo{}
	for rows.Next() {
		var (
			service string
			info    containerInfo
		)
		if err := rows.Scan(&service, &info.name, &info.image, &info.host, &info.lastSeen); err != nil {
			return nil, fmt.Errorf("scan container meta: %w", err)
		}
		out[service] = info
	}
	return out, rows.Err()
}
