package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

const (
	defaultInstanceLimit = 100
	maxInstanceLimit     = 500
)

// Instances lists the processes behind one service.
//
// The window before is read the same way, because the question an instance
// list is opened with is almost never "how is this pod" — it is "which of
// these is not like the others, and was it like that an hour ago". An instance
// missing from the window before is left without a comparison rather than
// compared against zero: a pod that started ten minutes ago has not got worse.
//
// Scope is the caller's business at the handler: an instance list is reached
// through a service, and a caller who may not see the service never gets here.
func (q *Queries) Instances(ctx context.Context, f model.InstanceFilter) ([]model.ServiceInstance, error) {
	instances, err := q.instances(ctx, f, f.Range)
	if err != nil {
		return nil, err
	}

	before := f
	before.Range = f.Range.Previous()
	if before.Range.Duration() > 0 {
		was, err := q.instances(ctx, before, before.Range)
		if err != nil {
			return nil, err
		}
		previous := make(map[string]model.RED, len(was))
		for _, instance := range was {
			previous[instance.ID] = instance.RED
		}
		for i := range instances {
			if red, ok := previous[instances[i].ID]; ok {
				instances[i].Previous = &red
			}
		}
	}

	// Resources are read beside the RED rows rather than instead of them. A
	// service that sends no metrics, or an instance whose metrics pillar is
	// off, still gets its list: the machine is the second question, and a
	// failure to answer it must not take away the answer to the first.
	if len(instances) > 0 {
		if resources, err := q.InstanceResources(ctx, f); err == nil {
			for i := range instances {
				if res, ok := resources[instances[i].ID]; ok {
					instances[i].Resources = &res
				}
			}
		}
	}
	return instances, nil
}

func (q *Queries) instances(ctx context.Context, f model.InstanceFilter, window model.TimeRange) ([]model.ServiceInstance, error) {
	f.Range = window
	sql, args := buildInstancesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query instances: %w", err)
	}
	defer rows.Close()

	instances := make([]model.ServiceInstance, 0, 16)
	for rows.Next() {
		var (
			instance model.ServiceInstance
			calls    uint64
			errs     uint64
			latency  []float64
		)
		if err := rows.Scan(&instance.ID, &instance.Version, &instance.LastSeen,
			&calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan instance: %w", err)
		}
		instance.RED = model.NewRED(calls, errs, quantilesFrom(latency), window.Duration())
		instances = append(instances, instance)
	}
	return instances, rows.Err()
}

func buildInstancesQuery(db string, f model.InstanceFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	limit := f.Limit
	switch {
	case limit <= 0:
		limit = defaultInstanceLimit
	case limit > maxInstanceLimit:
		limit = maxInstanceLimit
	}

	// Ordered by failures first and traffic second, because a list of forty
	// pods is read for the one that is wrong. Alphabetical order would put the
	// answer in the middle of the page.
	sql := fmt.Sprintf(`SELECT
	instance_id,
	argMax(toString(service_version), ts) AS version,
	max(ts)     AS last_seen,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s.instances_1m%s
GROUP BY instance_id
ORDER BY errors DESC, calls DESC
LIMIT %d`, latencyLevels, db, p.where(), limit)

	return sql, p.args
}
