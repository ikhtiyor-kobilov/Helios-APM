package clickhouse

import (
	"context"
	"fmt"
	"sort"

	"github.com/helios-io/helios/internal/model"
)

const (
	defaultTransactionLimit = 25
	maxTransactionLimit     = 200
)

// transactionQuantiles merges the t-digest states transactions_1m keeps, the
// same way every other rollup here reports percentiles.
const transactionQuantiles = "quantilesTDigestMerge(0.5, 0.95, 0.99)(duration_quantiles)"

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
// It takes two reads, because the answer comes from two places:
//
//   - the numbers, from the transactions_1m rollup, which is kept for
//     forty-five days and so can answer for any window an objective is made
//     over;
//   - the path — the services each transaction crossed, and how many spans it
//     took — from trace_index, which knows it per trace and keeps it for
//     seven days.
//
// That split is why a window running past the trace TTL loses the paths and
// keeps the measurements, instead of going blank at the seven-day mark.
func (q *Queries) Transactions(ctx context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error) {
	transactions, err := q.transactions(ctx, f, f.Range)
	if err != nil {
		return nil, err
	}

	// The window before, read exactly the same way, so "20% slower than it was"
	// is a comparison against a stretch of equal length rather than against a
	// remembered number.
	before := f
	before.Range = f.Range.Previous()
	if before.Range.Duration() > 0 {
		was, err := q.transactions(ctx, before, before.Range)
		if err != nil {
			return nil, err
		}
		attachPreviousTransactions(transactions, was)
	}

	if len(transactions) > 0 {
		paths, err := q.transactionPaths(ctx, f, transactions)
		if err != nil {
			return nil, err
		}
		attachTransactionPaths(transactions, paths, f.AllowedServices)
	}
	return transactions, nil
}

func (q *Queries) transactions(ctx context.Context, f model.TransactionFilter, window model.TimeRange) ([]model.BusinessTransaction, error) {
	f.Range = window
	sql, args := buildTransactionsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query transactions: %w", err)
	}
	defer rows.Close()

	out := make([]model.BusinessTransaction, 0, 32)
	for rows.Next() {
		var (
			tx      model.BusinessTransaction
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&tx.Service, &tx.Name, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan transaction: %w", err)
		}
		tx.RED = model.NewRED(calls, errs, quantilesFrom(latency), window.Duration())
		out = append(out, tx)
	}
	return out, rows.Err()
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
	p.addScope("service", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	service,
	name,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s.transactions_1m%s
GROUP BY service, name
ORDER BY calls DESC
LIMIT %d`, transactionQuantiles, db, p.where(), boundedTransactionLimit(f.Limit))

	return sql, p.args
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

	sql := fmt.Sprintf(`SELECT
	service,
	name,
	groupUniqArrayArray(services) AS services,
	avg(spans)                    AS spans_per_call
FROM (
	SELECT
		trace_id,
		max(root_service)              AS service,
		max(root_operation)            AS name,
		sum(span_count)                AS spans,
		groupUniqArrayArray(services)  AS services
	FROM %s.trace_index%s
	GROUP BY trace_id
)%s
GROUP BY service, name`, db, inner.where(), outer.where())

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
