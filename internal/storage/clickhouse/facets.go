package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// Facets reads what the nodes on a map are made of.
//
// One row per name, so this is a single small read however large the graph is
// — the alternative, asking per node, would be one query per circle on the
// screen. The answer is keyed by the same name the topology uses, because the
// materialized view behind it resolves a peer exactly as servicegraph does.
//
// Deliberately unscoped: the result never leaves the process except by being
// attached to nodes the caller was already allowed to see.
func (q *Queries) Facets(ctx context.Context, f model.TopologyFilter) (map[string]model.EntityFacet, error) {
	sql, args := buildFacetsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query entity facets: %w", err)
	}
	defer rows.Close()

	facets := make(map[string]model.EntityFacet, 32)
	for rows.Next() {
		var (
			name  string
			facet model.EntityFacet
		)
		if err := rows.Scan(&name, &facet.Technology, &facet.Language,
			&facet.Runtime, &facet.RuntimeVersion, &facet.SDK); err != nil {
			return nil, fmt.Errorf("scan entity facet: %w", err)
		}
		if !facet.Empty() {
			facets[name] = facet
		}
	}
	return facets, rows.Err()
}

func buildFacetsQuery(db string, f model.TopologyFilter) (string, []any) {
	p := &predicates{}
	// No time predicate. A facet is not a measurement over the window: the
	// language a service is written in does not stop being true because the
	// map is showing the last five minutes and the deploy was an hour ago.
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	sql := fmt.Sprintf(`SELECT
	name,
	max(technology)      AS technology,
	max(language)        AS language,
	max(runtime)         AS runtime,
	max(runtime_version) AS runtime_version,
	max(sdk)             AS sdk
FROM %s.entity_facets%s
GROUP BY name`, db, p.where())

	return sql, p.args
}

// attachFacets puts what is known about each node onto it, and leaves a node
// nothing was reported about without a facet rather than with an empty one: a
// console that can tell "no instrumentation said" from "said nothing" can
// explain the gap instead of drawing a blank icon.
func attachFacets(nodes []model.TopologyNode, facets map[string]model.EntityFacet) {
	for i := range nodes {
		facet, ok := facets[nodes[i].Name]
		if !ok || facet.Empty() {
			continue
		}
		nodes[i].Facet = &facet
	}
}

// dominantConnectionType is how a node that never reports for itself was
// reached, judged by call volume rather than by the first edge seen: a cache
// that one service talks to over HTTP and forty talk to over its own protocol
// is a cache.
func dominantConnectionType(edges []model.TopologyEdge, server string) string {
	var (
		best  string
		calls uint64
	)
	for _, e := range edges {
		if e.Server != server || e.ConnectionType == "" {
			continue
		}
		// Strictly greater, so a tie keeps the first edge seen. The edge
		// query orders by call volume, so that is the busiest one and two
		// polls of an unchanged graph answer the same way.
		if e.Calls > calls {
			best, calls = e.ConnectionType, e.Calls
		}
	}
	return best
}
