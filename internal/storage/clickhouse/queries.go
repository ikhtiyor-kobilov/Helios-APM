package clickhouse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sirius-io/sirius/internal/causal"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/parallel"
)

// ErrNotFound means the store holds nothing for the identifier asked about.
// It is model's sentinel rather than a new one, so the API can recognise a
// missing trace without importing the storage layer.
var ErrNotFound = model.ErrNotFound

const (
	defaultTraceLimit = 100
	maxTraceLimit     = 1000

	// maxOperations bounds a service's endpoint list. A service with more
	// distinct operations than this has a cardinality problem, and returning
	// all of them would make the page unusable anyway.
	maxOperations = 500

	// maxTraceSpans bounds one trace fetch. A runaway trace must not be able
	// to exhaust the API process's memory.
	maxTraceSpans = 20000

	// rollupGrain is the granularity of service_ops_1m. No chart can ask for
	// anything finer, because nothing finer was stored.
	rollupGrain = time.Minute
)

// latencyLevels are the percentiles every rollup reports. t-digest states are
// level-agnostic, so these need not match the levels used at write time.
const latencyLevels = "quantilesTDigestMerge(0.5, 0.95, 0.99)(duration_quantiles)"

// Queries is the read side of the span store.
//
// It is deliberately separate from the writers: the collector process needs
// SpanWriter and never these, and the API process needs these and never the
// writers.
type Queries struct {
	client *Client
}

func NewQueries(c *Client) *Queries { return &Queries{client: c} }

func (q *Queries) db() string { return quoteIdent(q.client.Database) }

// --- filter plumbing --------------------------------------------------------

// predicates accumulates conditions together with the arguments that bind
// them, so a clause can never be added without its value and the two cannot
// drift out of order.
type predicates struct {
	clauses []string
	args    []any
}

func (p *predicates) add(clause string, args ...any) {
	p.clauses = append(p.clauses, clause)
	p.args = append(p.args, args...)
}

func (p *predicates) addIf(cond bool, clause string, args ...any) {
	if cond {
		p.add(clause, args...)
	}
}

// addScope restricts a column to the services a principal may see.
//
// Nil is unrestricted and adds nothing. An empty non-nil slice is a caller
// scoped to no services at all, which must match no rows rather than be
// skipped — skipping it would turn "sees nothing" into "sees everything".
func (p *predicates) addScope(column string, services []string) {
	if services == nil {
		return
	}
	if len(services) == 0 {
		p.add("1 = 0")
		return
	}

	p.addIn(column, services)
}

// addIn restricts a column to a list of values, expanded into one placeholder
// per value rather than bound as a slice, so the generated SQL is the same
// shape whatever the driver does with array arguments. An empty list is left
// to the caller: what it means depends on the column.
func (p *predicates) addIn(column string, values []string) {
	if len(values) == 0 {
		return
	}
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	p.add(column+" IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(values)), ", ")+")", args...)
}

// addScopeEither restricts a row with two service columns to those with at
// least one end inside the caller's scope. The other end may still be a name
// the caller must not learn, so a caller using this owes a second pass over
// the rows it returns.
func (p *predicates) addScopeEither(first, second string, services []string) {
	if services == nil {
		return
	}
	if len(services) == 0 {
		p.add("1 = 0")
		return
	}

	list := strings.TrimSuffix(strings.Repeat("?, ", len(services)), ", ")
	args := make([]any, 0, len(services)*2)
	for range 2 {
		for _, name := range services {
			args = append(args, name)
		}
	}
	p.add("("+first+" IN ("+list+") OR "+second+" IN ("+list+"))", args...)
}

// addScopeAny restricts a row whose subject is an array of services — a trace
// touches several — to those overlapping the caller's scope.
func (p *predicates) addScopeAny(column string, services []string) {
	if services == nil {
		return
	}
	if len(services) == 0 {
		p.add("1 = 0")
		return
	}

	args := make([]any, len(services))
	for i, name := range services {
		args[i] = name
	}
	p.add("hasAny("+column+", ["+strings.TrimSuffix(strings.Repeat("?, ", len(services)), ", ")+"])", args...)
}

func (p *predicates) join(keyword string) string {
	if len(p.clauses) == 0 {
		return ""
	}
	return "\n" + keyword + " " + strings.Join(p.clauses, "\n  AND ")
}

func (p *predicates) where() string { return p.join("WHERE") }

// boundedLimit keeps one request from pulling the whole retention window
// through the API process.
func boundedLimit(n int) int {
	switch {
	case n <= 0:
		return defaultTraceLimit
	case n > maxTraceLimit:
		return maxTraceLimit
	default:
		return n
	}
}

// boundedStep snaps a chart step to the rollup grain. Asking for finer
// resolution than was stored produces empty buckets, not detail.
func boundedStep(step time.Duration) time.Duration {
	if step < rollupGrain {
		return rollupGrain
	}
	return step.Truncate(rollupGrain)
}

// minRateWindow is the least a bucket is divided by: a second or two of a
// minute that has just begun is too little to call a rate.
const minRateWindow = 30 * time.Second

// bucketWindow is how much of a series bucket the window has rows for: all of
// it in the middle, and part of it at the ends. Rows are kept by the minute and
// a minute is read when it starts inside the window, so the first bucket counts
// from the first whole minute and the last one until the end of the window's
// last minute, or until now while that minute is still filling. Dividing those
// by the whole step drew every live chart falling to nothing at its right edge.
func bucketWindow(bucket time.Time, step time.Duration, r model.TimeRange, now time.Time) time.Duration {
	ceil := func(at time.Time) time.Time {
		if whole := at.Truncate(rollupGrain); whole.Before(at) {
			return whole.Add(rollupGrain)
		}
		return at
	}
	from, to := bucket, bucket.Add(step)
	if first := ceil(r.From); first.After(from) {
		from = first
	}
	if last := ceil(r.To); last.Before(to) {
		to = last
	}
	if now.Before(to) {
		to = now
	}
	return min(max(to.Sub(from), minRateWindow), step)
}

// --- services ---------------------------------------------------------------

// entryPointKinds selects the spans that are work asked of a service: a
// request it served or a message it consumed. The entry-point, instance and
// release rollups count the same two kinds.
const entryPointKinds = "span_kind IN ('server', 'consumer')"

func buildServicesQuery(db string, f model.ServiceFilter) (string, []any) {
	p := &predicates{}
	// A service's own throughput is what was asked of it: the requests it
	// served and the messages it consumed. Counting its client spans too would
	// double every call in the system; leaving consumers out would leave a
	// queue worker off the list, and so out of reach of every alert rule.
	p.add(entryPointKinds)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_ops", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	service_name,
	groupUniqArray(toString(deployment_env))  AS environments,
	groupUniqArray(toString(service_version)) AS versions,
	max(ts)     AS last_seen,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY service_name
ORDER BY calls DESC`, latencyLevels, src, p.where())

	return sql, append(srcArgs, p.args...)
}

// Services lists every service seen in the window with its RED rollup.
func (q *Queries) Services(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error) {
	sql, args := buildServicesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query services: %w", err)
	}
	defer rows.Close()

	summaries := make([]model.ServiceSummary, 0, 16)
	for rows.Next() {
		var (
			s       model.ServiceSummary
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&s.Name, &s.Environments, &s.Versions, &s.LastSeen, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		s.RED = model.NewRED(calls, errs, quantilesFrom(latency), f.Range.Duration())
		summaries = append(summaries, s)
	}
	return summaries, rows.Err()
}

// maxTrendPoints bounds a trend read: a few hundred services by a hundred
// buckets is a sparkline per row, and anything past that is a query nobody
// asked for.
const maxTrendPoints = 50_000

func buildServiceTrendsQuery(db string, f model.ServiceTrendFilter) (string, []any) {
	step := boundedStep(f.Step)
	stepSeconds := int64(step.Seconds())

	p := &predicates{}
	// The same calls the list counts — what was asked of each service — so a
	// row's sparkline adds up to the number printed beside it.
	p.add(entryPointKinds)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_ops", f.Range, step)
	sql := fmt.Sprintf(`SELECT
	service_name,
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY service_name, bucket
ORDER BY service_name, bucket
LIMIT %d`, latencyLevels, src, p.where(), maxTrendPoints)

	args := append([]any{stepSeconds, stepSeconds}, srcArgs...)
	return sql, append(args, p.args...)
}

// ServiceTrends returns every service's calls, errors and p95 over the window,
// bucketed — one read for the whole list rather than one per row.
func (q *Queries) ServiceTrends(ctx context.Context, f model.ServiceTrendFilter) ([]model.ServiceTrend, error) {
	sql, args := buildServiceTrendsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query service trends: %w", err)
	}
	defer rows.Close()

	trends := make([]model.ServiceTrend, 0, 16)
	for rows.Next() {
		var (
			name    string
			point   model.TrendPoint
			latency []float64
		)
		if err := rows.Scan(&name, &point.Timestamp, &point.Calls, &point.Errors, &latency); err != nil {
			return nil, fmt.Errorf("scan service trend: %w", err)
		}
		point.P95 = quantilesFrom(latency).P95
		// Rows arrive ordered by service, so a new name is a new trend.
		if n := len(trends); n == 0 || trends[n-1].Service != name {
			trends = append(trends, model.ServiceTrend{Service: name})
		}
		last := &trends[len(trends)-1]
		last.Points = append(last.Points, point)
	}
	return trends, rows.Err()
}

func buildOperationsQuery(db, service string, f model.ServiceFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	src, srcArgs := tieredSource(db, "service_ops", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	span_name,
	toString(span_kind) AS kind,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY span_name, kind
ORDER BY calls DESC
LIMIT %d`, latencyLevels, src, p.where(), maxOperations)

	return sql, append(srcArgs, p.args...)
}

// Operations lists what a service was asked to do, and what it asked of others.
func (q *Queries) Operations(ctx context.Context, service string, f model.ServiceFilter) ([]model.OperationSummary, error) {
	sql, args := buildOperationsQuery(q.db(), service, f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query operations of %s: %w", service, err)
	}
	defer rows.Close()

	ops := make([]model.OperationSummary, 0, 16)
	for rows.Next() {
		var (
			op      model.OperationSummary
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&op.Name, &op.Kind, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan operation: %w", err)
		}
		op.RED = model.NewRED(calls, errs, quantilesFrom(latency), f.Range.Duration())
		ops = append(ops, op)
	}
	return ops, rows.Err()
}

// direction says which side of an edge the service under inspection sits on.
type direction int

const (
	// downstream: the service is the caller, so the peers are what it depends on.
	downstream direction = iota
	// upstream: the service is the callee, so the peers are what depends on it.
	upstream
)

func buildDependenciesQuery(db, service string, f model.ServiceFilter, dir direction) (string, []any) {
	self, peer := "client_service", "server_service"
	if dir == upstream {
		self, peer = "server_service", "client_service"
	}

	p := &predicates{}
	p.add(self+" = ?", service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	// The peer is a service name, so listing it to somebody who may not see
	// that service tells them it exists.
	p.addScope(peer, f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_edges", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	%s AS peer,
	connection_type,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY peer, connection_type
ORDER BY calls DESC`, peer, latencyLevels, src, p.where())

	return sql, append(srcArgs, p.args...)
}

func (q *Queries) dependencies(ctx context.Context, service string, f model.ServiceFilter, dir direction) ([]model.Dependency, error) {
	sql, args := buildDependenciesQuery(q.db(), service, f, dir)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query dependencies of %s: %w", service, err)
	}
	defer rows.Close()

	deps := make([]model.Dependency, 0, 8)
	for rows.Next() {
		var (
			d       model.Dependency
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&d.Service, &d.ConnectionType, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan dependency: %w", err)
		}
		d.RED = model.NewRED(calls, errs, quantilesFrom(latency), f.Range.Duration())
		deps = append(deps, d)
	}
	return deps, rows.Err()
}

// Service returns everything the service page shows, or ErrNotFound if the
// service reported nothing in the window.
func (q *Queries) Service(ctx context.Context, name string, f model.ServiceFilter) (model.ServiceDetail, error) {
	services, err := q.Services(ctx, f)
	if err != nil {
		return model.ServiceDetail{}, err
	}

	detail := model.ServiceDetail{Range: f.Range}
	found := false
	for _, s := range services {
		if s.Name == name {
			detail.ServiceSummary = s
			found = true
			break
		}
	}
	if !found {
		return model.ServiceDetail{}, fmt.Errorf("service %q: %w", name, ErrNotFound)
	}

	if detail.Operations, err = q.Operations(ctx, name, f); err != nil {
		return model.ServiceDetail{}, err
	}
	if detail.Downstreams, err = q.dependencies(ctx, name, f, downstream); err != nil {
		return model.ServiceDetail{}, err
	}
	if detail.Upstreams, err = q.dependencies(ctx, name, f, upstream); err != nil {
		return model.ServiceDetail{}, err
	}
	return detail, nil
}

// --- topology ---------------------------------------------------------------

// topologyServiceFilter is how a map filter asks the service rollup its
// question. Both the node query and Topology itself go through it so the scope
// cannot be carried by one and dropped by the other — which is exactly what
// happened while Topology built its own filter inline.
func topologyServiceFilter(f model.TopologyFilter) model.ServiceFilter {
	return model.ServiceFilter{
		Range: f.Range, Environment: f.Environment, AllowedServices: f.AllowedServices,
	}
}

func buildTopologyEdgesQuery(db string, f model.TopologyFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	// Either end, not both. An edge with one end outside the scope is usually
	// a call into infrastructure, which belongs on a scoped map — the far end
	// that is a *service* the caller may not see is dropped by visibleEdges,
	// which knows which names are services and which are databases.
	p.addScopeEither("client_service", "server_service", f.AllowedServices)

	src, srcArgs := tieredSource(db, "service_edges", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	client_service,
	server_service,
	connection_type,
	sum(calls)    AS calls,
	sum(errors)   AS errors,
	sum(timeouts) AS timeouts,
	%s AS latency
FROM %s%s
GROUP BY client_service, server_service, connection_type
ORDER BY calls DESC`, latencyLevels, src, p.where())

	return sql, append(srcArgs, p.args...)
}

// buildServiceNamesQuery lists the services that reported in the window,
// deliberately unscoped: it is used to tell a service the caller may not see
// from a database, and a scoped copy of it could not make that distinction.
// The names never leave the process.
func buildServiceNamesQuery(db string, f model.TopologyFilter) (string, []any) {
	p := &predicates{}
	p.add(entryPointKinds)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	src, srcArgs := tieredSource(db, "service_ops", f.Range, 0)
	return fmt.Sprintf(`SELECT DISTINCT service_name FROM %s%s`, src, p.where()), append(srcArgs, p.args...)
}

// visibleEdges drops the edges whose far end is a service the caller may not
// see, and keeps the ones whose far end is infrastructure.
//
// A nil allowed set is an unrestricted caller. An empty one is a caller scoped
// to no services at all, which must see no edges rather than every edge —
// collapsing the two would promote them to an operator.
func visibleEdges(edges []model.TopologyEdge, allowed, services map[string]struct{}) []model.TopologyEdge {
	if allowed == nil {
		return edges
	}
	permitted := func(name string) bool {
		if _, ok := allowed[name]; ok {
			return true
		}
		// Not in scope. Infrastructure is not a service and has no owner, so
		// it is only ever seen through a call somebody permitted made to it.
		_, isService := services[name]
		return !isService
	}

	kept := edges[:0]
	for _, e := range edges {
		// One end must be permitted *and* in scope: an edge between two
		// databases is nobody's to see.
		if _, client := allowed[e.Client]; !client {
			if _, server := allowed[e.Server]; !server {
				continue
			}
		}
		if permitted(e.Client) && permitted(e.Server) {
			kept = append(kept, e)
		}
	}
	return kept
}

// infrastructureNodes invents a node for every edge endpoint that has no
// rollup of its own. That last step is what puts PostgreSQL and Redis on the
// map: they never emit a span, so the only evidence they exist is that
// something called them, and the only measurement anyone has of them is the
// sum of those calls.
//
// The result is ordered by name so two polls of an unchanged graph produce the
// same answer, and the map's layout does not shuffle underneath a cursor.
func infrastructureNodes(edges []model.TopologyEdge, known map[string]struct{}, window time.Duration) []model.TopologyNode {
	type accumulator struct {
		node     model.TopologyNode
		was      model.RED
		hadEdges bool
	}
	infra := make(map[string]*accumulator)

	for _, e := range edges {
		if _, ok := known[e.Server]; ok {
			continue
		}
		acc, ok := infra[e.Server]
		if !ok {
			acc = &accumulator{node: model.TopologyNode{Name: e.Server, Kind: model.NodeInfrastructure}}
			infra[e.Server] = acc
		}
		acc.node.Calls += e.Calls
		acc.node.Errors += e.Errors
		// The worst caller's tail rather than a mean of them: the point of the
		// number is that somebody is waiting that long.
		if e.Latency.P99 > acc.node.Latency.P99 {
			acc.node.Latency = e.Latency
		}
		if e.Previous != nil {
			acc.hadEdges = true
			acc.was.Calls += e.Previous.Calls
			acc.was.Errors += e.Previous.Errors
			if e.Previous.Latency.P99 > acc.was.Latency.P99 {
				acc.was.Latency = e.Previous.Latency
			}
		}
	}

	names := make([]string, 0, len(infra))
	for name := range infra {
		names = append(names, name)
	}
	sort.Strings(names)

	nodes := make([]model.TopologyNode, 0, len(infra))
	for _, name := range names {
		acc := infra[name]
		acc.node.RED = model.NewRED(acc.node.Calls, acc.node.Errors, acc.node.Latency, window)
		// How it was reached is most of what it is: a name at the end of a db
		// edge is a database whatever else the telemetry did or did not say.
		acc.node.ConnectionType = dominantConnectionType(edges, name)
		if acc.hadEdges {
			was := model.NewRED(acc.was.Calls, acc.was.Errors, acc.was.Latency, window)
			acc.node.Previous = &was
		}
		nodes = append(nodes, acc.node)
	}
	return nodes
}

// edgeKey identifies an edge across two windows. The connection type is part
// of it: the same pair of services talking over HTTP and over gRPC are two
// edges on the map and must not inherit each other's history.
func edgeKey(e model.TopologyEdge) [3]string {
	return [3]string{e.Client, e.Server, e.ConnectionType}
}

// attachPreviousNodes hangs the earlier window's rollup on each node it can
// match by name. A node with no match keeps a nil Previous.
func attachPreviousNodes(nodes []model.TopologyNode, previous []model.ServiceSummary) {
	was := make(map[string]model.RED, len(previous))
	for _, s := range previous {
		was[s.Name] = s.RED
	}
	for i := range nodes {
		if red, ok := was[nodes[i].Name]; ok {
			nodes[i].Previous = &red
		}
	}
}

func attachPreviousEdges(edges []model.TopologyEdge, previous []model.TopologyEdge) {
	was := make(map[[3]string]model.RED, len(previous))
	for _, e := range previous {
		was[edgeKey(e)] = e.RED
	}
	for i := range edges {
		if red, ok := was[edgeKey(edges[i])]; ok {
			edges[i].Previous = &red
		}
	}
}

// Topology returns the service map for a window.
//
// Nodes come from the operation rollup and edges from the graph rollup, then
// any edge endpoint with no rollup of its own is added as infrastructure. That
// last step is what puts PostgreSQL and Redis on the map: they never emit a
// span, so the only evidence they exist is that something called them.
func (q *Queries) Topology(ctx context.Context, f model.TopologyFilter) (model.Topology, error) {
	// Up to six reads, none of which needs another's answer: the nodes and
	// edges of this window and the one before, the unscoped roster, and the
	// facets. They run side by side — at a thousand services each is a scan
	// of its own, and the map waited for the sum of them when it ran them in
	// a row.
	before := f
	before.Range = f.Range.Previous()
	compare := before.Range.Duration() > 0

	var (
		wg                          sync.WaitGroup
		services, wasServices       []model.ServiceSummary
		edges, wasEdges             []model.TopologyEdge
		all                         map[string]struct{}
		facets                      map[string]model.EntityFacet
		errServices, errEdges       error
		errWasServices, errWasEdges error
		errAll, errFacets           error
	)
	// At most parallel.Reads at once, the same share of the connection pool
	// every other read-path fan-out takes.
	slots := make(chan struct{}, parallel.Reads)
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			fn()
		}()
	}
	run(func() { services, errServices = q.Services(ctx, topologyServiceFilter(f)) })
	run(func() { edges, errEdges = q.topologyEdges(ctx, f, f.Range) })
	// A scoped caller's edge query asked for either end, so the far end may be
	// a service they must not learn exists. Telling that apart from a database
	// needs the unscoped roster of service names, which is why this query runs
	// only for a scoped caller and its answer never leaves this function.
	if f.AllowedServices != nil {
		run(func() { all, errAll = q.serviceNames(ctx, f) })
	}
	// The window before, read the same way. Two queries rather than one scan
	// with conditional aggregates: the rollups are small, and the alternative
	// is a second copy of the service query that could drift out of step with
	// the one the service list uses.
	if compare {
		run(func() { wasServices, errWasServices = q.Services(ctx, topologyServiceFilter(before)) })
		run(func() { wasEdges, errWasEdges = q.topologyEdges(ctx, before, before.Range) })
	}
	// What each node is, as opposed to how it is doing. A failure here costs
	// the map its icons rather than its numbers, so it is the only error
	// deliberately swallowed in this function.
	run(func() { facets, errFacets = q.Facets(ctx, f) })
	wg.Wait()

	for _, err := range []error{errServices, errEdges, errAll, errWasServices, errWasEdges} {
		if err != nil {
			return model.Topology{}, err
		}
	}

	topo := model.Topology{
		Range: f.Range,
		Nodes: make([]model.TopologyNode, 0, len(services)),
		Edges: edges,
	}
	known := make(map[string]struct{}, len(services))
	for _, s := range services {
		known[s.Name] = struct{}{}
		topo.Nodes = append(topo.Nodes, model.TopologyNode{
			Name:         s.Name,
			Kind:         model.NodeService,
			Environments: s.Environments,
			Versions:     s.Versions,
			LastSeen:     s.LastSeen,
			RED:          s.RED,
		})
	}
	if f.AllowedServices != nil {
		topo.Edges = visibleEdges(topo.Edges, setOf(f.AllowedServices), all)
	}
	if compare {
		attachPreviousNodes(topo.Nodes, wasServices)
		attachPreviousEdges(topo.Edges, wasEdges)
	}

	// An infrastructure node's RED is the sum of the calls made to it, which is
	// the only measurement anyone has of it. Derived after the scope pass, so a
	// dropped edge cannot put a node on the map on its own, and after the
	// comparison, so its own history is the sum of its edges' histories.
	topo.Nodes = append(topo.Nodes, infrastructureNodes(topo.Edges, known, f.Range.Duration())...)

	if errFacets == nil {
		attachFacets(topo.Nodes, facets)
	}
	return topo, nil
}

// topologyEdges reads one window of the edge rollup. The range is passed
// separately so the caller cannot forget to move it when asking about the
// window before.
func (q *Queries) topologyEdges(ctx context.Context, f model.TopologyFilter, window model.TimeRange) ([]model.TopologyEdge, error) {
	f.Range = window
	sql, args := buildTopologyEdgesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query topology edges: %w", err)
	}
	defer rows.Close()

	edges := make([]model.TopologyEdge, 0, 16)
	for rows.Next() {
		var (
			e        model.TopologyEdge
			calls    uint64
			errs     uint64
			timeouts uint64
			latency  []float64
		)
		if err := rows.Scan(&e.Client, &e.Server, &e.ConnectionType,
			&calls, &errs, &timeouts, &latency); err != nil {
			return nil, fmt.Errorf("scan topology edge: %w", err)
		}
		e.RED = model.NewRED(calls, errs, quantilesFrom(latency), window.Duration())
		e.TimeoutRate = model.ErrorRatio(timeouts, calls)
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

// serviceNames is the unscoped roster of services that reported in the window.
func (q *Queries) serviceNames(ctx context.Context, f model.TopologyFilter) (map[string]struct{}, error) {
	sql, args := buildServiceNamesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query service names: %w", err)
	}
	defer rows.Close()

	names := make(map[string]struct{}, 32)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan service name: %w", err)
		}
		names[name] = struct{}{}
	}
	return names, rows.Err()
}

func setOf(names []string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, name := range names {
		out[name] = struct{}{}
	}
	return out
}

// --- traces -----------------------------------------------------------------

// traceIndexColumns is shared by the list and the single-trace lookup so the
// two can never disagree about what a trace summary contains.
const traceIndexColumns = `
	min(t.start_ts)                 AS trace_start,
	max(t.end_ts)                   AS trace_end,
	max(t.duration_ns)              AS duration_ns,
	max(t.root_service)             AS root_service,
	max(t.root_operation)           AS root_operation,
	sum(t.span_count)               AS span_count,
	sum(t.error_count)              AS error_count,
	groupUniqArrayArray(t.services) AS services,
	max(t.deployment_env)           AS environment`

func buildTracesQuery(db string, f model.TraceFilter) (string, []any) {
	// Source columns stay qualified with the table alias. An unqualified
	// start_ts in WHERE resolves to the aggregate alias in the SELECT list,
	// and ClickHouse rejects an aggregate in WHERE.
	where := &predicates{}
	where.add("t.start_ts >= ? AND t.start_ts < ?", f.Range.From, f.Range.To)
	if len(f.Attributes) > 0 {
		// trace_index keeps no attributes, so the spans table answers which
		// traces have a span carrying all of them. Same window on the span
		// timestamp, which prunes partitions; shortcut: a matching span that
		// starts after the window's end is missed, widen if that is reported.
		spans := &predicates{}
		spans.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
		for _, key := range sortedKeys(f.Attributes) {
			spans.addSpanAttribute("", key, f.Attributes[key])
		}
		where.add(fmt.Sprintf("t.trace_id IN (SELECT trace_id FROM %s.spans%s)", db, spans.where()), spans.args...)
	}
	// A subquery per word, so the words may sit on different spans: the
	// route on the root, the statement on a child. shortcut: a substring scan
	// of the window's spans, no token index; add one if a day's search is slow.
	for _, word := range f.Keywords {
		where.add(fmt.Sprintf(`t.trace_id IN (SELECT trace_id FROM %s.spans
	WHERE timestamp >= ? AND timestamp < ?
	AND positionCaseInsensitiveUTF8(concat(span_name, ' ', http_route, ' ', db_statement, ' ', status_message, ' ', arrayStringConcat(mapValues(span_attrs), ' ')), ?) > 0)`, db),
			f.Range.From, f.Range.To, word)
	}

	// Everything else is a property of the whole trace, so it can only be
	// tested after the group is formed.
	having := &predicates{}
	having.addIf(f.Service != "", "has(services, ?)", f.Service)
	having.addIf(f.Operation != "", "root_operation = ?", f.Operation)
	having.addIf(f.Environment != "", "environment = ?", f.Environment)
	having.addIf(f.MinDurationNS > 0, "duration_ns >= ?", f.MinDurationNS)
	having.addIf(f.Status == model.StatusFilterError, "error_count > 0")
	having.addIf(f.Status == model.StatusFilterOK, "error_count = 0")
	// A trace spans services by nature, so the rule is overlap rather than
	// containment: a scoped caller may open a trace that touches at least one
	// service they are allowed to see. The spans of the others are removed at
	// the API, not here.
	having.addScopeAny("services", f.AllowedServices)

	order := "trace_start DESC"
	if f.Order == model.TraceOrderDuration {
		// Ties by recency, so a plateau of equally slow traces lists its
		// newest first.
		order = "duration_ns DESC, trace_start DESC"
	}

	sql := fmt.Sprintf(`SELECT
	t.trace_id,%s
FROM %s.trace_index AS t%s
GROUP BY t.trace_id%s
ORDER BY %s
LIMIT ?`, traceIndexColumns, db, where.where(), having.join("HAVING"), order)

	args := append(where.args, having.args...)
	return sql, append(args, boundedLimit(f.Limit))
}

// Traces lists the traces matching a filter, newest first.
func (q *Queries) Traces(ctx context.Context, f model.TraceFilter) ([]model.TraceSummary, error) {
	sql, args := buildTracesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query traces: %w", err)
	}
	defer rows.Close()

	traces := make([]model.TraceSummary, 0, boundedLimit(f.Limit))
	for rows.Next() {
		summary, err := scanTraceSummary(rows)
		if err != nil {
			return nil, err
		}
		traces = append(traces, summary)
	}
	return traces, rows.Err()
}

// scanner is the subset of driver.Rows and driver.Row that both trace readers
// need, so the summary is scanned by one function in both paths.
type scanner interface {
	Scan(dest ...any) error
}

func scanTraceSummary(s scanner) (model.TraceSummary, error) {
	var (
		summary model.TraceSummary
		id      []byte
	)
	err := s.Scan(&id, &summary.Start, &summary.End, &summary.DurationNS,
		&summary.RootService, &summary.RootOperation,
		&summary.SpanCount, &summary.ErrorCount, &summary.Services, &summary.Environment)
	if err != nil {
		return model.TraceSummary{}, fmt.Errorf("scan trace: %w", err)
	}
	copy(summary.TraceID[:], id)
	return summary, nil
}

func buildTraceSummaryQuery(db string) (string, []any) {
	return fmt.Sprintf(`SELECT
	t.trace_id,%s
FROM %s.trace_index AS t
WHERE t.trace_id = ?
GROUP BY t.trace_id`, traceIndexColumns, db), nil
}

// traceSpanAttrs is a span's attributes with its first exception event's
// exception.* attributes folded in. SDKs record a thrown exception as an
// event, so without this the waterfall, the replay and the log root cause
// would see a failed span with no exception type and no stack. The span's own
// attribute of the same name wins: mapUpdate takes the second map's values.
const traceSpanAttrs = `mapUpdate(if(` + exceptionEventIndex + ` > 0,
		mapFilter((k, v) -> startsWith(k, 'exception.'), ` + exceptionEvent + `), map()), span_attrs)`

func buildTraceSpansQuery(db string, id model.TraceID, window model.TimeRange) (string, []any) {
	sql := fmt.Sprintf(`SELECT
	span_id, parent_span_id,
	service_name, service_version, span_name, toString(span_kind),
	timestamp, duration_ns,
	toString(status_code), status_message,
	http_method, http_route, http_status_code,
	db_system, db_operation, db_statement,
	peer_service, %s,
	arrayMap(x -> lower(hex(x)), link_trace_id),
	arrayMap(x -> lower(hex(x)), link_span_id),
	%s
FROM %s.spans
WHERE trace_id = ?
  AND timestamp >= fromUnixTimestamp64Nano(?)
  AND timestamp <= fromUnixTimestamp64Nano(?)
ORDER BY timestamp
LIMIT ?`, traceSpanAttrs, traceFailureColumns(), db)

	// The bounds go over the wire as nanoseconds rather than as time values.
	// A time parameter binds as DateTime, and comparing that against the
	// DateTime64(9) column truncates the bound to the second — which silently
	// drops every span in the last fractional second of the trace.
	return sql, []any{
		fixedString(id.Bytes()),
		window.From.UnixNano(),
		window.To.UnixNano(),
		maxTraceSpans,
	}
}

// Trace fetches one trace and every span the store kept for it.
//
// The window comes from trace_index first. Without it the span scan would have
// no partition to prune to, because trace_id is not part of the spans sort key.
func (q *Queries) Trace(ctx context.Context, id model.TraceID) (model.Trace, error) {
	summarySQL, _ := buildTraceSummaryQuery(q.db())

	summary, err := scanTraceSummary(q.client.Conn.QueryRow(ctx, summarySQL, fixedString(id.Bytes())))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return model.Trace{}, fmt.Errorf("trace %s: %w", id, ErrNotFound)
	case err != nil:
		// A scan failure is a schema problem, not a missing trace. Reporting
		// it as 404 would send someone hunting for a trace that is right there.
		return model.Trace{}, fmt.Errorf("trace %s: %w", id, err)
	case summary.SpanCount == 0:
		return model.Trace{}, fmt.Errorf("trace %s: %w", id, ErrNotFound)
	}
	summary.TraceID = id

	sql, args := buildTraceSpansQuery(q.db(), id, model.TimeRange{From: summary.Start, To: summary.End})
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.Trace{}, fmt.Errorf("query spans of trace %s: %w", id, err)
	}
	defer rows.Close()

	trace := model.Trace{TraceSummary: summary, Spans: make([]model.TraceSpan, 0, summary.SpanCount)}
	// silent are the failed spans with no message of their own: their
	// request's log line is looked up after, as the errors page does.
	var silent []int
	for rows.Next() {
		var (
			s                     model.TraceSpan
			spanID, parentID      []byte
			linkTraces, linkSpans []string
			failure               traceFailure
		)
		err := rows.Scan(&spanID, &parentID,
			&s.Service, &s.ServiceVersion, &s.Operation, &s.Kind,
			&s.Start, &s.DurationNS,
			&s.Status, &s.StatusMessage,
			&s.HTTPMethod, &s.HTTPRoute, &s.HTTPStatusCode,
			&s.DBSystem, &s.DBOperation, &s.DBStatement,
			&s.PeerService, &s.Attributes,
			&linkTraces, &linkSpans,
			&failure.operation, &failure.typ, &failure.shape, &failure.message, &failure.target)
		if err != nil {
			return model.Trace{}, fmt.Errorf("scan trace span: %w", err)
		}
		copy(s.SpanID[:], spanID)
		copy(s.ParentSpanID[:], parentID)
		s.Links = parseLinks(linkTraces, linkSpans)
		redactFreeText(&s)
		s.Failure = spanFailure(s, failure)
		if s.Failure != nil && needsLog(s.Failure.Type, failure.message) {
			silent = append(silent, len(trace.Spans))
		}
		trace.Spans = append(trace.Spans, s)
	}
	if err := rows.Err(); err != nil {
		return model.Trace{}, err
	}
	q.addSpanFailureLogs(ctx, id, trace.Spans, silent, model.TimeRange{From: summary.Start, To: summary.End})
	return trace, nil
}

// redactFreeText redacts a span's error text as ingest now does, for the spans
// stored before it did: the status message and the exception's message and
// stack, which quote a failed connection's connection string. Redacting text
// already redacted changes nothing.
func redactFreeText(s *model.TraceSpan) {
	s.StatusMessage = causal.RedactText(s.StatusMessage)
	for _, key := range []string{"exception.message", "exception.stacktrace"} {
		if v, ok := s.Attributes[key]; ok {
			s.Attributes[key] = causal.RedactText(v)
		}
	}
}

// parseLinks pairs the two parallel link columns back into links. The writer
// keeps them the same length (flattenLinks); a pair that does not parse — a
// zero id an SDK sent, a row from before the columns were filled — is dropped
// rather than offered as a link to nowhere.
func parseLinks(traceIDs, spanIDs []string) []model.Link {
	if len(traceIDs) == 0 || len(traceIDs) != len(spanIDs) {
		return nil
	}
	links := make([]model.Link, 0, len(traceIDs))
	for i := range traceIDs {
		traceID, err := model.ParseTraceID(traceIDs[i])
		if err != nil || traceID.IsZero() {
			continue
		}
		spanID, err := model.ParseSpanID(spanIDs[i])
		if err != nil || spanID.IsZero() {
			continue
		}
		links = append(links, model.Link{TraceID: traceID, SpanID: spanID})
	}
	if len(links) == 0 {
		return nil
	}
	return links
}

// maxLinkedFrom bounds the other direction: a fan-out that put one trace on a
// thousand consumers needs the first fifty to be understood, not all of them.
const maxLinkedFrom = 50

// The id is cast to FixedString(16) before it meets the array. has() and
// indexOf() over Array(FixedString(16)) and a String take String as the common
// type, and a FixedString cast to String loses its trailing zero bytes: every
// trace id ending in 0x00, one in 256, then matched nothing, and its consumers
// were missing from the trace page. `trace_id = ?` is not affected: there the
// constant is cast to the column's type.
func buildLinkedFromQuery(db string, id model.TraceID, window model.TimeRange) (string, []any) {
	sql := fmt.Sprintf(`SELECT
	trace_id, span_id, service_name, span_name, timestamp,
	link_span_id[indexOf(link_trace_id, toFixedString(?, 16))] AS target
FROM %s.spans
WHERE timestamp >= fromUnixTimestamp64Nano(?)
  AND timestamp <= fromUnixTimestamp64Nano(?)
  AND has(link_trace_id, toFixedString(?, 16))
  AND trace_id != ?
ORDER BY timestamp
LIMIT ?`, db)

	// Nanoseconds for the bounds, for the reason buildTraceSpansQuery gives.
	traceID := fixedString(id.Bytes())
	return sql, []any{
		traceID,
		window.From.UnixNano(),
		window.To.UnixNano(),
		traceID,
		traceID,
		maxLinkedFrom,
	}
}

// LinkedFrom finds the spans in other traces that link to this one, among
// those that started inside the window.
func (q *Queries) LinkedFrom(ctx context.Context, id model.TraceID, window model.TimeRange) ([]model.LinkedSpan, error) {
	sql, args := buildLinkedFromQuery(q.db(), id, window)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query spans linked to trace %s: %w", id, err)
	}
	defer rows.Close()

	linked := make([]model.LinkedSpan, 0, 4)
	for rows.Next() {
		var (
			l                       model.LinkedSpan
			traceID, spanID, target []byte
		)
		if err := rows.Scan(&traceID, &spanID, &l.Service, &l.Operation, &l.Start, &target); err != nil {
			return nil, fmt.Errorf("scan linked span: %w", err)
		}
		copy(l.TraceID[:], traceID)
		copy(l.SpanID[:], spanID)
		copy(l.Target[:], target)
		linked = append(linked, l)
	}
	return linked, rows.Err()
}

// --- RED series -------------------------------------------------------------

func buildREDQuery(db string, f model.REDFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())
	src, srcArgs := tieredSource(db, "service_ops", f.Range, boundedStep(f.Step))

	p := &predicates{}
	// Optional. No service named is "all of them together", which is the
	// throughput of the whole map rather than of one node on it.
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addScope("service_name", f.AllowedServices)
	// No kind asked for is the service's own work, as in the service list,
	// which is what a latency baseline is fitted to.
	if f.Kind == "" {
		p.add(entryPointKinds)
	} else {
		p.add("span_kind = ?", f.Kind)
	}
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Operation != "", "span_name = ?", f.Operation)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	// The bucket is computed rather than expressed as INTERVAL ? SECOND
	// because the interval unit is part of the syntax and cannot be bound.
	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY bucket
ORDER BY bucket`, latencyLevels, src, p.where())

	args := append([]any{stepSeconds, stepSeconds}, srcArgs...)
	return sql, append(args, p.args...)
}

// RED returns the time series behind a rate/error/duration chart.
func (q *Queries) RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error) {
	step := boundedStep(f.Step)
	sql, args := buildREDQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.REDSeries{}, fmt.Errorf("query red series for %s: %w", f.Service, err)
	}
	defer rows.Close()

	series := model.REDSeries{
		Service:     f.Service,
		Operation:   f.Operation,
		Range:       f.Range,
		StepSeconds: int(step.Seconds()),
		Points:      make([]model.REDPoint, 0, 64),
	}
	for rows.Next() {
		var (
			point   model.REDPoint
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&point.Timestamp, &calls, &errs, &latency); err != nil {
			return model.REDSeries{}, fmt.Errorf("scan red point: %w", err)
		}
		// Each point's rate is over its own bucket, not the whole range.
		point.RED = model.NewRED(calls, errs, quantilesFrom(latency), bucketWindow(point.Timestamp, step, f.Range, tierClock()))
		series.Points = append(series.Points, point)
	}
	return series, rows.Err()
}

// fixedString binds an identifier to a FixedString column.
//
// A []byte argument is sent as Array(UInt8), which ClickHouse refuses to
// compare with FixedString; the same bytes as a string are accepted. The
// insert path does not need this because a prepared batch knows the column
// type in advance, while a query parameter does not.
func fixedString(b []byte) string { return string(b) }

// quantilesFrom converts the array a t-digest merge returns into named
// percentiles, tolerating a short array rather than panicking on one.
func quantilesFrom(values []float64) model.Quantiles {
	at := func(i int) uint64 {
		// An empty window's quantile is NaN, and uint64(NaN) is 2^63 on
		// amd64: a p95 of 292 years. Undefined reads as nothing measured.
		if i >= len(values) || math.IsNaN(values[i]) || math.IsInf(values[i], 0) || values[i] < 0 {
			return 0
		}
		return uint64(values[i])
	}
	return model.Quantiles{P50: at(0), P95: at(1), P99: at(2)}
}

// --- edge series ------------------------------------------------------------

func buildEdgeREDQuery(db string, f model.EdgeREDFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())
	src, srcArgs := tieredSource(db, "service_edges", f.Range, boundedStep(f.Step))

	p := &predicates{}
	p.addIf(f.Client != "", "client_service = ?", f.Client)
	p.addScope("client_service", f.AllowedClients)
	p.add("server_service = ?", f.Server)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.ConnectionType != "", "connection_type = ?", f.ConnectionType)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s%s
GROUP BY bucket
ORDER BY bucket`, latencyLevels, src, p.where())

	args := append([]any{stepSeconds, stepSeconds}, srcArgs...)
	return sql, append(args, p.args...)
}

// buildEdgeGradesQuery sorts one edge's calls in the window into the
// transaction grades, against the edge's own median over the week before.
//
// The median comes from the rollup, which keeps a month; the calls from the
// raw table, which keeps a week and is ordered by both ends, so the read is
// one edge's rows and no more. A merge over no rows is NaN, and NaN is "no
// baseline": nothing is graded rather than everything being slow.
func buildEdgeGradesQuery(db string, f model.EdgeREDFilter) (string, []any) {
	edge := func(column string, from, to time.Time) *predicates {
		p := &predicates{}
		p.add("client_service = ?", f.Client)
		p.add("server_service = ?", f.Server)
		p.add(column+" >= ? AND "+column+" < ?", from, to)
		p.addIf(f.ConnectionType != "", "connection_type = ?", f.ConnectionType)
		p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
		return p
	}
	base := edge("ts", f.Range.From.Add(-requestBaselineWindow), f.Range.From)
	calls := edge("timestamp", f.Range.From, f.Range.To)

	// A scalar subquery is Nullable whatever it selects, and a Nullable column
	// does not scan into a uint64: ifNull makes it the plain number it is.
	sql := fmt.Sprintf(`WITH ifNull((
	SELECT toUInt64(ifNotFinite(quantilesTDigestMerge(0.5, 0.9, 0.95, 0.99)(duration_quantiles)[1], 0))
	FROM %[1]s.service_edges_1m%[2]s
), 0) AS baseline
SELECT
	baseline,
	countIf(is_error) AS failed,
	countIf(NOT is_error AND (baseline = 0 OR duration_ns <= %[4]d * baseline)) AS normal,
	countIf(NOT is_error AND baseline > 0 AND duration_ns > %[4]d * baseline AND duration_ns <= %[5]d * baseline) AS slow,
	countIf(NOT is_error AND baseline > 0 AND duration_ns > %[5]d * baseline AND duration_ns <= %[6]d * baseline) AS very_slow,
	countIf(NOT is_error AND baseline > 0 AND duration_ns > %[6]d * baseline) AS stalled
FROM %[1]s.service_edges_raw%[3]s`, db, base.where(), calls.where(),
		model.SlowMultiple, model.VerySlowMultiple, model.StalledMultiple)

	return sql, append(base.args, calls.args...)
}

// EdgeRED returns the RED series of one call relationship.
//
// It is what makes an uninstrumented dependency analysable at all: PostgreSQL
// and Redis emit no spans, so the only measurement of them that exists is the
// one their callers took.
func (q *Queries) EdgeRED(ctx context.Context, f model.EdgeREDFilter) (model.REDSeries, error) {
	step := boundedStep(f.Step)
	sql, args := buildEdgeREDQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.REDSeries{}, fmt.Errorf("query edge series %s -> %s: %w", f.Client, f.Server, err)
	}
	defer rows.Close()

	series := model.REDSeries{
		Service:     f.Client,
		Operation:   "-> " + f.Server,
		Range:       f.Range,
		StepSeconds: int(step.Seconds()),
		Points:      make([]model.REDPoint, 0, 64),
	}
	for rows.Next() {
		var (
			point   model.REDPoint
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&point.Timestamp, &calls, &errs, &latency); err != nil {
			return model.REDSeries{}, fmt.Errorf("scan edge series point: %w", err)
		}
		point.RED = model.NewRED(calls, errs, quantilesFrom(latency), bucketWindow(point.Timestamp, step, f.Range, tierClock()))
		series.Points = append(series.Points, point)
	}
	if err := rows.Err(); err != nil {
		return model.REDSeries{}, err
	}

	// shortcut: an every-caller series (a database's own) is not graded — the
	// raw table is keyed by caller first, so it would be a scan of every edge;
	// grade it per caller if a database panel ever needs it.
	if f.Client == "" {
		return series, nil
	}
	sql, args = buildEdgeGradesQuery(q.db(), f)
	var g model.TransactionHealth
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(
		&g.BaselineNs, &g.Failed, &g.Normal, &g.Slow, &g.VerySlow, &g.Stalled); err != nil {
		return model.REDSeries{}, fmt.Errorf("grade edge %s -> %s: %w", f.Client, f.Server, err)
	}
	if g.BaselineNs > 0 {
		g.SlowNs = g.BaselineNs * model.SlowMultiple
		g.VerySlowNs = g.BaselineNs * model.VerySlowMultiple
		g.StalledNs = g.BaselineNs * model.StalledMultiple
	}
	series.Grades = &g
	return series, nil
}
