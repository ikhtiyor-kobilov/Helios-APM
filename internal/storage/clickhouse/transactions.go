package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

const (
	defaultTransactionLimit = 25
	maxTransactionLimit     = 200

	// transactionBaselineWindow is how much of a transaction's own history
	// decides what "normal" costs for it.
	//
	// A week, because the shape of a working week is the thing a shorter
	// baseline gets wrong: an hour of Sunday night is not what Monday morning
	// should be graded against, and a month would take a fortnight to notice
	// that a transaction has become permanently slower. It ends where the
	// graded window begins, so the window being looked at never decides its
	// own baseline.
	transactionBaselineWindow = 7 * 24 * time.Hour
)

// transactionQuantiles merges the t-digest states transactions_1m keeps, the
// same way every other rollup here reports percentiles.
const transactionQuantiles = "quantilesTDigestMerge(0.5, 0.95, 0.99)(duration_quantiles)"

// transactionNameExpr collapses the identifiers out of a transaction name:
// `GET /orders/8412` and `GET /orders/8413` are the same transaction, and an
// instrumentation that cannot see a route template reports them as two.
//
// It is applied segment by segment because a path is a list of segments and
// only a whole segment is an identifier — `/v2/orders` keeps its `v2`, and
// `/orders/2` does not. Splitting on `/` also leaves the method alone:
// "GET /orders/12" splits to ["GET ", "orders", "12"].
//
// The same expression is written into migration 012, where it names the rows
// of transactions_1m at insert time. This copy names the rows of trace_index
// at read time, and the two have to agree or a transaction's path joins to
// nothing. A test compares them; they must stay in step.
const transactionNameExpr = `arrayStringConcat(arrayMap(part -> multiIf(
		match(part, '^[0-9]+$'),                                                                      '{id}',
		match(part, '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'), '{uuid}',
		match(part, '^[0-9a-fA-F]{16,}$'),                                                            '{hash}',
		match(part, '^[^@/ ]+@[^@/ ]+[.][^@/ ]+$'),                                                   '{email}',
		part), splitByChar('/', %s)), '/')`

// Transactions returns what the system was asked to do over a window, measured
// end to end.
//
// A transaction is the root operation of a trace, not an endpoint of a
// service: "POST /checkout" is what a customer did, and the twelve service
// calls under it are how it was done. A service rollup cannot say this — it
// measures each of the twelve separately and none of them is the thing that
// either worked or did not. A checkout that takes 4s because it makes forty
// 100ms calls has no slow service in it anywhere.
//
// It takes four reads, because the answer comes from four places:
//
//   - the numbers, from the transactions_1m rollup, which is kept for
//     forty-five days and so can answer for any window an objective is made
//     over;
//   - the same numbers over the window before, so "20% slower than it was" is
//     a comparison against a stretch of equal length rather than against a
//     remembered figure;
//   - what this transaction normally costs, from the week before the window,
//     which is what makes "slow" a statement about this transaction rather
//     than about a millisecond threshold somebody guessed;
//   - the path — the services each transaction crossed, and how many spans it
//     took — from trace_index, which knows it per trace and keeps it for
//     seven days.
//
// That last split is why a window running past the trace TTL loses the paths
// and keeps the measurements, instead of going blank at the seven-day mark.
func (q *Queries) Transactions(ctx context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error) {
	transactions, ladders, err := q.transactions(ctx, f, f.Range)
	if err != nil {
		return nil, err
	}

	// The window before, read exactly the same way, so "20% slower than it was"
	// is a comparison against a stretch of equal length rather than against a
	// remembered number.
	before := f
	before.Range = f.Range.Previous()
	if before.Range.Duration() > 0 {
		was, _, err := q.transactions(ctx, before, before.Range)
		if err != nil {
			return nil, err
		}
		attachPreviousTransactions(transactions, was)
	}

	if len(transactions) > 0 {
		baselines, err := q.transactionBaselines(ctx, f)
		if err != nil {
			return nil, err
		}
		attachTransactionHealth(transactions, ladders, baselines, f.Thresholds)

		paths, err := q.transactionPaths(ctx, f, transactions)
		if err != nil {
			return nil, err
		}
		attachTransactionPaths(transactions, paths, f.AllowedServices)
	}
	for i := range transactions {
		status := model.GradeTransaction(transactions[i])
		transactions[i].Status = &status
	}
	return transactions, nil
}

// transactions reads one window of the rollup.
//
// It returns the ladder counts beside the rows rather than on them: they are
// how the scorecard is computed and not something the API answers with, and a
// caller that only wants the window before does not need them at all.
func (q *Queries) transactions(ctx context.Context, f model.TransactionFilter, window model.TimeRange) ([]model.BusinessTransaction, map[[2]string][]uint64, error) {
	f.Range = window
	sql, args := buildTransactionsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query transactions: %w", err)
	}
	defer rows.Close()

	out := make([]model.BusinessTransaction, 0, 32)
	ladders := make(map[[2]string][]uint64, 32)
	for rows.Next() {
		var (
			tx      model.BusinessTransaction
			calls   uint64
			errs    uint64
			latency []float64
			// The merged ladder comes back as floats, the same way the SLI
			// reads do: a merged sumForEach is a Float64 array however the
			// state was built.
			under []float64
		)
		if err := rows.Scan(&tx.Service, &tx.Name, &calls, &errs, &latency, &under); err != nil {
			return nil, nil, fmt.Errorf("scan transaction: %w", err)
		}
		tx.RED = model.NewRED(calls, errs, quantilesFrom(latency), window.Duration())
		out = append(out, tx)
		ladders[[2]string{tx.Service, tx.Name}] = countsFrom(under)
	}
	return out, ladders, rows.Err()
}

// countsFrom turns a merged ladder into counts. A negative element cannot come
// from a sum of non-negative terms, but a merge read at two granularities can
// produce one, and converting it to a uint64 would make it enormous.
func countsFrom(values []float64) []uint64 {
	counts := make([]uint64, len(values))
	for i, value := range values {
		if value > 0 {
			counts[i] = uint64(value)
		}
	}
	return counts
}

func buildTransactionsQuery(db string, f model.TransactionFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	// The entry point is what a transaction is named by, so the scope is on the
	// root service. A trace that merely passes through a service the caller may
	// see is not theirs to list: its name would be the name of a service they
	// were not given.
	p.addIf(f.Service != "", "service = ?", f.Service)
	p.addIf(f.Name != "", "name = ?", f.Name)
	p.addScope("service", f.AllowedServices)
	p.addScope("service", f.Services)
	if f.Name == "" {
		addTransactionExclusions(p, f.Exclude)
	}

	src, srcArgs := tieredSource(db, "transactions", f.Range, 0)
	sql := fmt.Sprintf(`SELECT
	service,
	name,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency,
	arrayMap(count -> toFloat64(count), sumForEachMerge(fast)) AS under
FROM %s%s
GROUP BY service, name
ORDER BY calls DESC
LIMIT %d`, transactionQuantiles, src, p.where(), boundedTransactionLimit(f.Limit))

	return sql, append(srcArgs, p.args...)
}

// addTransactionExclusions leaves out what the detection rules exclude. It is
// a predicate rather than a filter on the rows that come back, because the
// query is ranked by calls and limited: a health check filtered out afterwards
// would still have taken the first place in the limit.
func addTransactionExclusions(p *predicates, rules []model.TransactionRule) {
	for _, rule := range rules {
		if rule.Service == "" {
			p.add("NOT (name LIKE ?)", rule.LikePattern())
			continue
		}
		p.add("NOT (service = ? AND name LIKE ?)", rule.Service, rule.LikePattern())
	}
}

func boundedTransactionLimit(n int) int {
	switch {
	case n <= 0:
		return defaultTransactionLimit
	case n > maxTransactionLimit:
		return maxTransactionLimit
	default:
		return n
	}
}

// transactionBaselines reads what each transaction normally costs.
//
// The median rather than the mean, and rather than a percentile further out:
// the mean of a latency distribution is dragged around by the same slow calls
// this is meant to detect, and a p95 baseline would define "normal" as the
// slowest twentieth of normal.
//
// The window is the week before the one being graded, so a transaction that
// has been slow all afternoon is still graded against what it cost this time
// last week. It is deliberately not scoped by the caller's services: the
// result never leaves the process except as thresholds attached to
// transactions they were already allowed to see.
func (q *Queries) transactionBaselines(ctx context.Context, f model.TransactionFilter) (map[[2]string]uint64, error) {
	sql, args := buildTransactionBaselinesQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query transaction baselines: %w", err)
	}
	defer rows.Close()

	baselines := make(map[[2]string]uint64, 32)
	for rows.Next() {
		var (
			service string
			name    string
			median  float64
		)
		if err := rows.Scan(&service, &name, &median); err != nil {
			return nil, fmt.Errorf("scan transaction baseline: %w", err)
		}
		if median > 0 {
			baselines[[2]string{service, name}] = uint64(median)
		}
	}
	return baselines, rows.Err()
}

func buildTransactionBaselinesQuery(db string, f model.TransactionFilter) (string, []any) {
	p := &predicates{}
	p.add("ts >= ? AND ts < ?", f.Range.From.Add(-transactionBaselineWindow), f.Range.From)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.Service != "", "service = ?", f.Service)
	p.addIf(f.Name != "", "name = ?", f.Name)
	p.addScope("service", f.AllowedServices)
	p.addScope("service", f.Services)

	// A week before the window: the hour tier carries all but its edges.
	src, srcArgs := tieredSource(db, "transactions", model.TimeRange{
		From: f.Range.From.Add(-transactionBaselineWindow), To: f.Range.From,
	}, 0)
	sql := fmt.Sprintf(`SELECT
	service,
	name,
	toFloat64(arrayElement(quantilesTDigestMerge(0.5)(duration_quantiles), 1)) AS median
FROM %s%s
GROUP BY service, name`, src, p.where())

	return sql, append(srcArgs, p.args...)
}

// attachTransactionHealth grades each window against what the transaction
// normally costs.
//
// A transaction with no history is graded against its own window instead, and
// says so: that can still answer "a fifth of these were slow", which is worth
// having on the day something is connected, and it cannot answer "slower than
// it used to be", which is why the answer is marked as an estimate rather than
// quietly presented as one.
func attachTransactionHealth(transactions []model.BusinessTransaction, ladders map[[2]string][]uint64, baselines map[[2]string]uint64, thresholds []model.TransactionThresholds) {
	for i := range transactions {
		key := [2]string{transactions[i].Service, transactions[i].Name}

		baseline, known := baselines[key]
		if !known {
			baseline = transactions[i].Latency.P50
		}
		health := model.ClassifyTransactionWith(
			transactions[i].Calls, transactions[i].Errors, ladders[key],
			slo.LatencyLadder, baseline, !known,
			model.ThresholdsFor(thresholds, transactions[i].Service, transactions[i].Name),
		)
		transactions[i].Health = &health
	}
}

// transactionPath is what a rollup cannot keep: where one transaction went.
type transactionPath struct {
	services     []string
	spansPerCall float64
}

// transactionPaths reads the path of each transaction already measured.
//
// It is restricted to the names that came back from the rollup rather than
// asked for the busiest N of its own, because the two orderings are not the
// same read and a transaction ranked 24th by one and 26th by the other would
// otherwise silently lose its path. The names are bound as two independent
// lists rather than as pairs: a cross-product of twenty-five names is a
// cheaper predicate than a tuple IN, and a pair that does not exist matches
// nothing anyway.
//
// The inner query groups by trace id first because trace_index is an
// AggregatingMergeTree that merges lazily — a trace whose spans arrived in two
// batches, or which crossed a partition boundary, is several rows until it is
// merged, and averaging over those rows would halve its span count.
func (q *Queries) transactionPaths(ctx context.Context, f model.TransactionFilter, of []model.BusinessTransaction) (map[[2]string]transactionPath, error) {
	sql, args := buildTransactionPathsQuery(q.db(), f, of)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query transaction paths: %w", err)
	}
	defer rows.Close()

	paths := make(map[[2]string]transactionPath, len(of))
	for rows.Next() {
		var (
			service  string
			name     string
			services []string
			spans    float64
		)
		if err := rows.Scan(&service, &name, &services, &spans); err != nil {
			return nil, fmt.Errorf("scan transaction path: %w", err)
		}
		paths[[2]string{service, name}] = transactionPath{services: services, spansPerCall: spans}
	}
	return paths, rows.Err()
}

func buildTransactionPathsQuery(db string, f model.TransactionFilter, of []model.BusinessTransaction) (string, []any) {
	services := make([]string, 0, len(of))
	names := make([]string, 0, len(of))
	seenService := make(map[string]struct{}, len(of))
	seenName := make(map[string]struct{}, len(of))
	for _, tx := range of {
		if _, ok := seenService[tx.Service]; !ok {
			seenService[tx.Service] = struct{}{}
			services = append(services, tx.Service)
		}
		if _, ok := seenName[tx.Name]; !ok {
			seenName[tx.Name] = struct{}{}
			names = append(names, tx.Name)
		}
	}

	inner := &predicates{}
	inner.add("start_ts >= ? AND start_ts < ?", f.Range.From, f.Range.To)
	inner.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	outer := &predicates{}
	// Traces whose root span never arrived have no name and no owner; they are
	// a sampling artefact rather than a transaction.
	outer.add("service != ''")
	outer.addIn("service", services)
	outer.addIn("name", names)

	// The name is normalized after the trace has been collapsed, not before:
	// the inner query picks one root operation per trace, and normalizing is
	// then one call per trace rather than one per span row.
	sql := fmt.Sprintf(`SELECT
	service,
	name,
	groupUniqArrayArray(services) AS services,
	avg(spans)                    AS spans_per_call
FROM (
	SELECT
		service,
		%s AS name,
		spans,
		services
	FROM (
		SELECT
			trace_id,
			max(root_service)              AS service,
			max(root_operation)            AS operation,
			sum(span_count)                AS spans,
			groupUniqArrayArray(services)  AS services
		FROM %s.trace_index%s
		GROUP BY trace_id
	)
)%s
GROUP BY service, name`, fmt.Sprintf(transactionNameExpr, "operation"), db, inner.where(), outer.where())

	return sql, append(inner.args, outer.args...)
}

// attachTransactionPaths puts the path onto each transaction it belongs to, and
// leaves the ones trace_index no longer holds without one: a window that runs
// past the trace TTL still has its numbers, and a transaction with no path
// renders as a row rather than as a lie about where it went.
func attachTransactionPaths(transactions []model.BusinessTransaction, paths map[[2]string]transactionPath, allowedServices []string) {
	// Nil stays nil: setOf would turn an unrestricted caller into one scoped to
	// nothing, and every transaction would come back with an empty path.
	var allowed map[string]struct{}
	if allowedServices != nil {
		allowed = setOf(allowedServices)
	}

	for i := range transactions {
		path, ok := paths[[2]string{transactions[i].Service, transactions[i].Name}]
		if !ok {
			continue
		}
		// A trace crosses services; a scoped caller must not learn the names of
		// the ones they were not given. The transaction itself is theirs — its
		// root service is in scope or the query would not have returned it.
		transactions[i].Services = visibleNames(path.services, allowed)
		transactions[i].SpansPerCall = path.spansPerCall
	}
}

// visibleNames drops the services a scoped caller may not see, and sorts what
// is left so two polls of an unchanged transaction render the same list.
func visibleNames(names []string, allowed map[string]struct{}) []string {
	kept := names
	if allowed != nil {
		kept = kept[:0]
		for _, name := range names {
			if _, ok := allowed[name]; ok {
				kept = append(kept, name)
			}
		}
	}
	sort.Strings(kept)
	return kept
}

// attachPreviousTransactions pairs each transaction with itself in the window
// before. A transaction missing from that window is left without a Previous
// rather than compared against zero: something first seen in this window has
// not got slower.
func attachPreviousTransactions(now, before []model.BusinessTransaction) {
	was := make(map[[2]string]model.RED, len(before))
	for _, tx := range before {
		was[[2]string{tx.Service, tx.Name}] = tx.RED
	}
	for i := range now {
		if red, ok := was[[2]string{now[i].Service, now[i].Name}]; ok {
			now[i].Previous = &red
		}
	}
}
