package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

const (
	defaultBackendLimit = 50
	maxBackendLimit     = 200

	// maxStatements bounds the statement list. A ranked list nobody reads past
	// the twentieth row does not need a hundredth.
	maxStatements = 25
	// maxStatementServices bounds the senders listed beside one statement.
	maxStatementServices = 8
)

// peerNameExpr resolves what a client span was talking to, exactly as
// servicegraph.peerName resolves it and as migration 023 writes it.
//
// All three have to agree. A backend named one way on the map, another way in
// the facets table and a third way here would be three different things on
// three screens, and the operator would be the one reconciling them.
//
// A database or broker is named by its address before its engine, so two
// PostgreSQL servers are two backends. An HTTP call is named by its host: the
// graph only ever draws a host no instrumented service answered for, and a
// host that is a service is not a backend, so the name never reaches a page.
const peerNameExpr = `multiIf(peer_service != '', toString(peer_service),
	db_system != '', if(net_peer_name != '', toString(net_peer_name), toString(db_system)),
	messaging_system != '', if(net_peer_name != '', toString(net_peer_name), toString(messaging_system)),
	rpc_system != '', toString(rpc_service),
	http_method != '', if(net_peer_name != '', toString(net_peer_name), domain(http_url)),
	'')`

// statementShapeFormat collapses a statement to its shape.
//
// The literals are what make a thousand identical queries look like a thousand
// queries: `WHERE id = 8412` and `WHERE id = 8413` are one statement taken
// twice, and a list that does not say so is a list of single-call rows with no
// total worth ranking. Strings go first, so a number inside a quoted literal
// is already gone by the time the digits are replaced.
//
// It is deliberately crude — it is not a SQL parser and does not try to be.
// The cost of over-collapsing is two statements that share a shape being
// counted together; the cost of not collapsing at all is a page that cannot be
// read.
const statementShapeFormat = `replaceRegexpAll(
	replaceRegexpAll(
		replaceRegexpAll(%s, '''([^'']*)''', '?'),
		'\\b\\d+\\b', '?'),
	'\\s+', ' ')`

// shapeExpr applies that collapsing to any column. The statement list uses
// it on SQL; the error list uses it on exception messages, where the same
// argument holds: `order 8412 not found` and `order 8413 not found` are one
// failure that happened twice.
func shapeExpr(column string) string { return fmt.Sprintf(statementShapeFormat, column) }

// Backends lists what the estate calls but does not run.
//
// The numbers come from the edge rollup rather than from spans: an edge is
// already one row per caller per minute, it keeps thirty days, and it is the
// same measurement the map draws, so a database cannot be slow on this page
// and fine on that one. What the rollup cannot say is which of its servers are
// backends at all, which is a question about who reports for themselves — so
// the service names are read too, and anything that reports is not a backend.
func (q *Queries) Backends(ctx context.Context, f model.BackendFilter) ([]model.Backend, error) {
	services, err := q.serviceNames(ctx, model.TopologyFilter{
		Range: f.Range, Environment: f.Environment,
	})
	if err != nil {
		return nil, err
	}

	backends, err := q.backends(ctx, f, f.Range, services)
	if err != nil {
		return nil, err
	}

	before := f
	before.Range = f.Range.Previous()
	if before.Range.Duration() > 0 {
		was, err := q.backends(ctx, before, before.Range, services)
		if err != nil {
			return nil, err
		}
		attachPreviousBackends(backends, was)
	}

	facets, err := q.Facets(ctx, model.TopologyFilter{Range: f.Range, Environment: f.Environment})
	if err != nil {
		return nil, err
	}
	for i := range backends {
		if facet, ok := facets[backends[i].Name]; ok {
			backends[i].Technology = facet.Technology
		}
	}
	return backends, nil
}

func (q *Queries) backends(ctx context.Context, f model.BackendFilter, window model.TimeRange, services map[string]struct{}) ([]model.Backend, error) {
	f.Range = window
	sql, args := buildBackendsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query backends: %w", err)
	}
	defer rows.Close()

	backends := make([]model.Backend, 0, 32)
	for rows.Next() {
		var (
			backend model.Backend
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&backend.Name, &backend.ConnectionType, &calls, &errs,
			&latency, &backend.TotalNs, &backend.Callers); err != nil {
			return nil, fmt.Errorf("scan backend: %w", err)
		}
		// A server that reports for itself is a service, and a service already
		// has a page. The edge to it is still an edge; it is just not a
		// backend.
		if _, reports := services[backend.Name]; reports || backend.Name == "" {
			continue
		}
		backend.RED = model.NewRED(calls, errs, quantilesFrom(latency), window.Duration())
		sort.Strings(backend.Callers)
		backends = append(backends, backend)
	}
	return backends, rows.Err()
}

func buildBackendsQuery(db string, f model.BackendFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.Name != "", "server_service = ?", f.Name)
	// The scope is on the caller, not on the backend: a database has no team,
	// and what a scoped caller may see of it is the traffic their own services
	// send it.
	p.addScope("client_service", f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_edges", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	server_service,
	toString(argMax(connection_type, calls)) AS connection_type,
	-- Not aliased to their own column names: ClickHouse would then resolve the
	-- calls inside argMax to the alias rather than to the column, and refuse
	-- the query as an aggregate nested in an aggregate. Same trap as the SLI
	-- reads, one table over.
	sum(calls)  AS call_count,
	sum(errors) AS error_count,
	%s AS latency,
	sum(duration_sum) AS total_ns,
	groupUniqArray(toString(client_service)) AS callers
FROM %s%s
GROUP BY server_service
ORDER BY total_ns DESC
LIMIT %d`, latencyLevels, src, p.where(), boundedBackendLimit(f.Limit))

	return sql, append(srcArgs, p.args...)
}

func boundedBackendLimit(n int) int {
	switch {
	case n <= 0:
		return defaultBackendLimit
	case n > maxBackendLimit:
		return maxBackendLimit
	default:
		return n
	}
}

// attachPreviousBackends pairs each backend with itself in the window before,
// and leaves one that was not called then without a comparison rather than
// against zero.
func attachPreviousBackends(now, before []model.Backend) {
	was := make(map[string]model.RED, len(before))
	for _, backend := range before {
		was[backend.Name] = backend.RED
	}
	for i := range now {
		if red, ok := was[now[i].Name]; ok {
			now[i].Previous = &red
		}
	}
}

// BackendDetail is one backend: who calls it, and what they ask it to do.
func (q *Queries) BackendDetail(ctx context.Context, f model.BackendFilter) (model.BackendDetail, error) {
	detail := model.BackendDetail{Range: f.Range}

	backends, err := q.Backends(ctx, f)
	if err != nil {
		return model.BackendDetail{}, err
	}
	for _, backend := range backends {
		if backend.Name == f.Name {
			detail.Backend = backend
		}
	}
	if detail.Name == "" {
		// Either nothing called it in this window, or the name belongs to a
		// service, which has a page of its own. Both are "not found" to the
		// caller and neither is an error here.
		detail.Name = f.Name
		return detail, nil
	}

	callers, err := q.backendCallers(ctx, f)
	if err != nil {
		return model.BackendDetail{}, err
	}
	detail.CallerDetail = callers

	statements, from, err := q.backendStatements(ctx, f)
	if err != nil {
		return model.BackendDetail{}, err
	}
	detail.Statements = statements
	detail.StatementsFrom = from
	return detail, nil
}

func buildBackendCallersQuery(db string, f model.BackendFilter) (string, []any) {
	p := &predicates{}
	p.add("server_service = ?", f.Name)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("client_service", f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_edges", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	client_service,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency,
	sum(duration_sum) AS total_ns
FROM %s%s
GROUP BY client_service
ORDER BY total_ns DESC
LIMIT %d`, latencyLevels, src, p.where(), maxStatements)

	return sql, append(srcArgs, p.args...)
}

func (q *Queries) backendCallers(ctx context.Context, f model.BackendFilter) ([]model.BackendCaller, error) {
	sql, args := buildBackendCallersQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query backend callers: %w", err)
	}
	defer rows.Close()

	callers := make([]model.BackendCaller, 0, 16)
	for rows.Next() {
		var (
			caller  model.BackendCaller
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&caller.Service, &calls, &errs, &latency, &caller.TotalNs); err != nil {
			return nil, fmt.Errorf("scan backend caller: %w", err)
		}
		caller.RED = model.NewRED(calls, errs, quantilesFrom(latency), f.Range.Duration())
		callers = append(callers, caller)
	}
	return callers, rows.Err()
}

// backendStatements reads what is actually being asked of a backend.
//
// It reads spans rather than a rollup, because no rollup keeps statement text
// — and it is the one read here that is bounded by span retention rather than
// by the window. The answer says where it starts, so a thirty-day page does
// not present a week of statements as if it were the month above it.
func (q *Queries) backendStatements(ctx context.Context, f model.BackendFilter) ([]model.BackendStatement, time.Time, error) {
	sql, args := buildBackendStatementsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("query backend statements: %w", err)
	}
	defer rows.Close()

	statements := make([]model.BackendStatement, 0, maxStatements)
	var oldest time.Time
	for rows.Next() {
		var (
			statement model.BackendStatement
			latency   []float64
			first     time.Time
		)
		if err := rows.Scan(&statement.Statement, &statement.Operation, &statement.Database,
			&statement.Calls, &statement.Errors, &statement.TotalNs, &statement.MaxNs,
			&latency, &first, &statement.Services); err != nil {
			return nil, time.Time{}, fmt.Errorf("scan backend statement: %w", err)
		}
		if statement.Calls > 0 {
			statement.AvgNs = statement.TotalNs / statement.Calls
		}
		statement.P95Ns = quantilesFrom(latency).P95
		sort.Strings(statement.Services)
		statements = append(statements, statement)

		// Where these rows actually start. Retention is a setting rather than
		// a constant, so the only honest answer is the one the data gives.
		if oldest.IsZero() || first.Before(oldest) {
			oldest = first
		}
	}
	return statements, oldest, rows.Err()
}

func buildBackendStatementsQuery(db string, f model.BackendFilter) (string, []any) {
	p := &predicates{}
	// Calls made to the backend: client and producer spans, and a consumer's
	// receive from a broker, which is as much a call to the broker as the
	// publish was. A server span carrying the same attributes would be the
	// backend's own work, and backends by definition do not report any.
	p.add("(span_kind IN ('client', 'producer') OR (span_kind = 'consumer' AND messaging_system != ''))")
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add(peerNameExpr+" = ?", f.Name)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	// The statement where there is one, and the operation where there is not:
	// a Redis GET and a Kafka publish carry no statement, and a list that only
	// showed SQL would show nothing at all for half the backends on the page.
	shape := fmt.Sprintf(`if(db_statement != '', %s,
	if(db_operation != '', toString(db_operation),
	if(messaging_operation != '', toString(messaging_operation), toString(span_name))))`, shapeExpr("db_statement"))

	sql := fmt.Sprintf(`SELECT
	trimBoth(%s) AS statement,
	max(toString(db_operation))  AS operation,
	-- The schema, or the topic or queue, whatever the engine or broker: one
	-- publish to two topics is two rows. messaging.destination is the name
	-- older SDKs (semconv before 1.17) give the same thing.
	multiIf(db_name != '', toString(db_name),
		span_attrs['messaging.destination.name'] != '', span_attrs['messaging.destination.name'],
		span_attrs['messaging.destination']) AS database,
	count()                      AS calls,
	countIf(status_code = 'error') AS errors,
	sum(duration_ns)             AS total_ns,
	max(duration_ns)             AS max_ns,
	quantilesTDigest(0.5, 0.95, 0.99)(duration_ns) AS latency,
	min(timestamp)               AS first_seen,
	groupUniqArray(%d)(toString(service_name)) AS services
FROM %s.spans%s
GROUP BY statement, database
ORDER BY total_ns DESC
LIMIT %d`, shape, maxStatementServices, db, p.where(), maxStatements)

	return sql, p.args
}
