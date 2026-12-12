package clickhouse

import (
	"context"
	"fmt"
	"sort"

	"github.com/helios-io/helios/internal/model"
)

// maxDatabaseNames is how many names one engine's node is labelled with. The
// query reads one more than the label shows, so the console can tell two
// databases from "two of several".
const maxDatabaseNames = 3

// DatabaseNames is the db.name of each database an application calls, keyed by
// the node the map draws it as. Only calls without peer.service are read: a
// call that names its peer already has a node of its own, and the node these
// labels go on is the one peerNameExpr names: the server's address, or its
// engine where no address was recorded.
//
// It reads the spans table rather than the graph rollup because the rollup
// does not keep db.name, and it is read only for one application's map, so the
// scan is bounded by that application's services and the window.
func (q *Queries) DatabaseNames(ctx context.Context, f model.DatabaseNamesFilter) (map[string][]string, error) {
	sql, args := buildDatabaseNamesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("database names: %w", err)
	}
	defer rows.Close()

	out := map[string][]string{}
	for rows.Next() {
		var (
			node  string
			names []string
		)
		if err := rows.Scan(&node, &names); err != nil {
			return nil, fmt.Errorf("database names: scan: %w", err)
		}
		sort.Strings(names)
		out[node] = names
	}
	return out, rows.Err()
}

func buildDatabaseNamesQuery(db string, f model.DatabaseNamesFilter) (string, []any) {
	p := &predicates{}
	p.add("span_kind IN ('client', 'producer')")
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("peer_service = ''")
	p.add("db_system != ''")
	p.add("db_name != ''")
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.Services)

	sql := fmt.Sprintf(`SELECT
	%s                                           AS node,
	groupUniqArray(%d)(toString(db_name))        AS names
FROM %s.spans%s
GROUP BY node`, peerNameExpr, maxDatabaseNames, db, p.where())
	return sql, p.args
}
