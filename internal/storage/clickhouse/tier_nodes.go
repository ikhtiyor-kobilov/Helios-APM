package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// TierNodes counts every service's instances by state over a window, for the
// health ring the flow map draws around each tier.
//
// One pass over the instance rollup for the whole estate rather than one
// Instances call per node on the map: a thousand-service map would otherwise
// be a thousand queries every refresh. Each instance is graded on its own
// calls and errors in Go (model.TierNodes.Count), so the boundaries live in
// one place.
func (q *Queries) TierNodes(ctx context.Context, f model.TierNodesFilter) (map[string]model.TierNodes, error) {
	sql, args := buildTierNodesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query tier nodes: %w", err)
	}
	defer rows.Close()

	out := make(map[string]model.TierNodes, 64)
	for rows.Next() {
		var (
			service, instance string
			calls, errs       uint64
		)
		if err := rows.Scan(&service, &instance, &calls, &errs); err != nil {
			return nil, fmt.Errorf("scan tier node: %w", err)
		}
		tier := out[service]
		tier.Count(calls, errs)
		out[service] = tier
	}
	return out, rows.Err()
}

// tierNodesLimit bounds the rows read: an estate of a thousand services at a
// few dozen pods each is well under it, and a runaway instance id (a pod name
// with a request id in it) cannot turn one map refresh into a scan of
// millions of rows sent to Go.
const tierNodesLimit = 200_000

func buildTierNodesQuery(db string, f model.TierNodesFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	service_name,
	instance_id,
	sum(calls)  AS calls,
	sum(errors) AS errors
FROM %s.instances_1m%s
GROUP BY service_name, instance_id
LIMIT %d`, db, p.where(), tierNodesLimit)
	return sql, p.args
}
