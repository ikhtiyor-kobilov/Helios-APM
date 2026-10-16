package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// The PostgreSQL receiver's events, as they arrive (checked against
// otelcol-contrib 0.130.0 on 2026-10-16).
const (
	eventQuerySample = "db.server.query_sample"
	eventTopQuery    = "db.server.top_query"
)

const (
	defaultActivityQueries = 20
	maxActivityQueries     = 100
)

// ownStatements leaves out what the receiver itself runs to sample the
// database — its reads of pg_stat_activity and pg_stat_statements are active
// sessions too, and would otherwise be the busiest "workload" of an idle
// database.
const ownStatements = "positionCaseInsensitive(log_attrs['db.query.text'], 'pg_stat_') = 0 AND positionCaseInsensitive(log_attrs['db.query.text'], 'pg_catalog.') = 0"

// DatabaseActivity reads one database's wait states and top statements.
func (q *Queries) DatabaseActivity(ctx context.Context, f model.DatabaseActivityFilter) (model.DatabaseActivity, error) {
	out := model.DatabaseActivity{Range: f.Range, WaitStates: []model.WaitState{}, Queries: []model.DBQuery{}}

	sql, args := buildActivityPresenceQuery(q.db(), f)
	var events uint64
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&events); err != nil {
		return out, fmt.Errorf("query database activity: %w", err)
	}
	out.Collected = events > 0
	if !out.Collected {
		return out, nil
	}

	sql, args = buildWaitStatesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query wait states: %w", err)
	}
	for rows.Next() {
		var w model.WaitState
		if err := rows.Scan(&w.Type, &w.Event, &w.Samples); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan wait state: %w", err)
		}
		out.Samples += w.Samples
		out.WaitStates = append(out.WaitStates, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("wait states: %w", err)
	}
	for i := range out.WaitStates {
		out.WaitStates[i].Share = float64(out.WaitStates[i].Samples) / float64(out.Samples)
	}

	sql, args = buildTopQueriesQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query top statements: %w", err)
	}
	for rows.Next() {
		var d model.DBQuery
		if err := rows.Scan(&d.QueryID, &d.Query, &d.Calls, &d.TotalMs, &d.Rows, &d.BlocksRead, &d.BlocksHit, &d.Plan, &d.LastSeen); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan top statement: %w", err)
		}
		if d.Calls > 0 {
			d.MeanMs = d.TotalMs / float64(d.Calls)
		}
		out.Queries = append(out.Queries, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("top statements: %w", err)
	}
	if len(out.Queries) == 0 {
		return out, nil
	}

	ids := make([]string, len(out.Queries))
	for i, d := range out.Queries {
		ids[i] = d.QueryID
	}
	sql, args = buildQueryWaitsQuery(q.db(), f, ids)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query statement waits: %w", err)
	}
	defer rows.Close()
	waits := map[string]*model.WaitState{}
	for rows.Next() {
		var (
			id string
			w  model.WaitState
		)
		if err := rows.Scan(&id, &w.Type, &w.Event, &w.Samples); err != nil {
			return out, fmt.Errorf("scan statement wait: %w", err)
		}
		waits[id] = &w
	}
	for i := range out.Queries {
		out.Queries[i].Wait = waits[out.Queries[i].QueryID]
	}
	return out, rows.Err()
}

// activityEvents is the predicate both kinds of event share: one database's
// service name, the window, the environment.
func activityEvents(f model.DatabaseActivityFilter, event string) *predicates {
	p := &predicates{}
	p.add("service_name = ?", f.Name)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("log_attrs['event.name'] = ?", event)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	return p
}

func buildActivityPresenceQuery(db string, f model.DatabaseActivityFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Name)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("log_attrs['event.name'] IN (?, ?)", eventQuerySample, eventTopQuery)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	return fmt.Sprintf("SELECT count() FROM %s.logs%s", db, p.where()), p.args
}

// waitTypeExpr names an active session's wait; one waiting on nothing is on
// the CPU.
const waitTypeExpr = "if(log_attrs['postgresql.wait_event_type'] = '', '" + model.WaitTypeCPU + "', log_attrs['postgresql.wait_event_type'])"

// buildWaitStatesQuery counts the active sessions sampled, by what they were
// waiting on. An idle session waits on its client (ClientRead) by
// definition; counting those would say an idle database is busy reading.
func buildWaitStatesQuery(db string, f model.DatabaseActivityFilter) (string, []any) {
	p := activityEvents(f, eventQuerySample)
	p.add("log_attrs['postgresql.state'] = 'active'")
	p.add(ownStatements)
	return fmt.Sprintf(`SELECT %s AS type, log_attrs['postgresql.wait_event'] AS event, count() AS samples
FROM %s.logs%s
GROUP BY type, event
ORDER BY samples DESC
LIMIT 20`, waitTypeExpr, db, p.where()), p.args
}

// buildTopQueriesQuery is each statement's largest report in the window — the
// counters are totals, and one statement can have several entries whose
// reports alternate — ranked by total execution time, with its latest plan.
func buildTopQueriesQuery(db string, f model.DatabaseActivityFilter) (string, []any) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultActivityQueries
	}
	limit = min(limit, maxActivityQueries)
	p := activityEvents(f, eventTopQuery)
	p.add(ownStatements)
	return fmt.Sprintf(`SELECT
	qid,
	argMax(text, calls) AS query,
	max(calls) AS total_calls,
	argMax(total_ms, calls) AS total,
	argMax(rows, calls) AS total_rows,
	argMax(blocks_read, calls) AS read,
	argMax(blocks_hit, calls) AS hit,
	argMaxIf(plan, ts, plan != '') AS latest_plan,
	max(ts) AS last_seen
FROM (
	SELECT
		log_attrs['postgresql.queryid'] AS qid,
		log_attrs['db.query.text'] AS text,
		toUInt64OrZero(log_attrs['postgresql.calls']) AS calls,
		toFloat64OrZero(log_attrs['postgresql.total_exec_time']) AS total_ms,
		toUInt64OrZero(log_attrs['postgresql.rows']) AS rows,
		toUInt64OrZero(log_attrs['postgresql.shared_blks_read']) AS blocks_read,
		toUInt64OrZero(log_attrs['postgresql.shared_blks_hit']) AS blocks_hit,
		log_attrs['postgresql.query_plan'] AS plan,
		timestamp AS ts
	FROM %s.logs%s
)
WHERE qid != ''
GROUP BY qid
HAVING total_calls > 0
ORDER BY total DESC
LIMIT %d`, db, p.where(), limit), p.args
}

// buildQueryWaitsQuery is, per statement, the wait its active samples were
// in most often. query_sample spells the id query_id; top_query, queryid.
func buildQueryWaitsQuery(db string, f model.DatabaseActivityFilter, ids []string) (string, []any) {
	p := activityEvents(f, eventQuerySample)
	p.add("log_attrs['postgresql.state'] = 'active'")
	p.addIn("log_attrs['postgresql.query_id']", ids)
	return fmt.Sprintf(`SELECT qid, argMax(type, n), argMax(event, n), max(n)
FROM (
	SELECT log_attrs['postgresql.query_id'] AS qid, %s AS type, log_attrs['postgresql.wait_event'] AS event, count() AS n
	FROM %s.logs%s
	GROUP BY qid, type, event
)
GROUP BY qid`, waitTypeExpr, db, p.where()), p.args
}
