package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	defaultTransactionSample = 200
	maxTransactionSample     = 2000

	// maxHotspots bounds the breakdown. Past twenty rows nobody is reading a
	// ranked list any more, and the tail of a breakdown is by construction the
	// part that does not matter.
	maxHotspots = 20

	// maxSnapshots is how many traces are kept per reason.
	maxSnapshots = 5

	// traceSpanMargin widens the span scan either side of the window.
	//
	// The sample is chosen by when a trace started; its spans can finish after
	// the window ends, and a long trace can contain spans that started before
	// its own index row was written. Without the margin the breakdown would
	// quietly lose the slowest part of exactly the traces worth looking at.
	traceSpanMargin = 15 * time.Minute
)

// TransactionDetail takes one transaction apart: where its time goes, and
// which of its traces are worth opening.
//
// Both answers come from a sample rather than from the window, and that is a
// deliberate limit rather than an approximation nobody noticed. The alternative
// is reading every span of every checkout in the window, which for a busy
// transaction is tens of millions of rows for a panel somebody opened by
// clicking a table row. The sample size is reported alongside the answer.
func (q *Queries) TransactionDetail(ctx context.Context, f model.TransactionDetailFilter) (model.TransactionDetail, error) {
	detail := model.TransactionDetail{Service: f.Service, Name: f.Name, Range: f.Range}

	sampled, err := q.transactionSampleSize(ctx, f)
	if err != nil {
		return model.TransactionDetail{}, err
	}
	detail.Sampled = sampled
	if sampled == 0 {
		// Nothing was traced in this window. The hotspot and snapshot queries
		// would both be reads of an empty set, and the caller needs to be able
		// to tell "no traces" from "no answer".
		return detail, nil
	}

	hotspots, err := q.transactionHotspots(ctx, f, sampled)
	if err != nil {
		return model.TransactionDetail{}, err
	}
	detail.Hotspots = hotspots

	snapshots, err := q.transactionSnapshots(ctx, f)
	if err != nil {
		return model.TransactionDetail{}, err
	}
	detail.Snapshots = snapshots
	return detail, nil
}

func boundedSample(n int) int {
	switch {
	case n <= 0:
		return defaultTransactionSample
	case n > maxTransactionSample:
		return maxTransactionSample
	default:
		return n
	}
}

// transactionSampleSQL is the set of traces everything else here reads.
//
// It is a CTE rather than a list of ids fetched first, so the trace ids never
// travel to this process and back. The name is normalized exactly as the
// rollup normalizes it, because the name the caller was given came from there.
func transactionSampleSQL(db string, f model.TransactionDetailFilter) (string, []any) {
	p := &predicates{}
	p.add("start_ts >= ? AND start_ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	having := &predicates{}
	having.add("max(root_service) = ?", f.Service)
	having.add(fmt.Sprintf(transactionNameExpr, "max(root_operation)")+" = ?", f.Name)

	// Newest first: a breakdown of what this transaction is doing now is more
	// use than a breakdown of an average over the window, and a sample taken
	// from the start of the window would describe the hour before the incident.
	sql := fmt.Sprintf(`SELECT trace_id, min(start_ts) AS started, max(duration_ns) AS duration_ns,
	sum(span_count) AS spans, sum(error_count) AS errors, groupUniqArrayArray(services) AS services
FROM %s.trace_index%s
GROUP BY trace_id
%s
ORDER BY started DESC
LIMIT %d`, db, p.where(), having.join("HAVING"), boundedSample(f.Sample))

	return sql, append(p.args, having.args...)
}

func buildTransactionSampleSizeQuery(db string, f model.TransactionDetailFilter) (string, []any) {
	sample, args := transactionSampleSQL(db, f)
	return fmt.Sprintf("SELECT count() FROM (%s)", sample), args
}

func (q *Queries) transactionSampleSize(ctx context.Context, f model.TransactionDetailFilter) (uint64, error) {
	sql, args := buildTransactionSampleSizeQuery(q.db(), f)

	var sampled uint64
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&sampled); err != nil {
		return 0, fmt.Errorf("query transaction sample: %w", err)
	}
	return sampled, nil
}

// buildTransactionHotspotsQuery is the exclusive-time breakdown.
//
// The subtraction is what makes it useful. A span's own duration includes
// everything it waited for, so inclusive time always ranks the entry point
// first — a checkout's root span is as slow as the checkout, which nobody
// needed a query to learn. Subtracting the children leaves the time that was
// actually spent in that span, and the row at the top of that list is a row
// somebody can go and fix.
//
// Children are summed per parent and joined back on the span id. Concurrent
// children can sum to more than their parent took, so the difference is
// clamped at zero rather than allowed to wrap a uint64 into a number bigger
// than the window.
func buildTransactionHotspotsQuery(db string, f model.TransactionDetailFilter) (string, []any) {
	sample, sampleArgs := transactionSampleSQL(db, f)

	from := f.Range.From.Add(-traceSpanMargin)
	to := f.Range.To.Add(traceSpanMargin)

	sql := fmt.Sprintf(`WITH sample AS (%s)
SELECT
	s.service_name AS service,
	s.span_name    AS operation,
	toString(s.span_kind) AS kind,
	max(if(s.peer_service != '', toString(s.peer_service),
	    if(s.db_system != '', toString(s.db_system),
	    if(s.messaging_system != '', toString(s.messaging_system), '')))) AS backend,
	count()                        AS calls,
	countIf(s.status_code = 'error') AS errors,
	sum(greatest(toInt64(s.duration_ns) - toInt64(c.child_ns), 0)) AS self_ns
FROM %s.spans AS s
LEFT JOIN (
	SELECT trace_id, parent_span_id, sum(duration_ns) AS child_ns
	FROM %s.spans
	WHERE trace_id IN (SELECT trace_id FROM sample)
	  AND timestamp >= ? AND timestamp < ?
	GROUP BY trace_id, parent_span_id
) AS c ON c.trace_id = s.trace_id AND c.parent_span_id = s.span_id
WHERE s.trace_id IN (SELECT trace_id FROM sample)
  AND s.timestamp >= ? AND s.timestamp < ?
GROUP BY service, operation, kind
ORDER BY self_ns DESC
LIMIT %d`, sample, db, db, maxHotspots)

	// The sample's arguments are bound once although it is referenced twice:
	// the CTE is written once, and placeholders are positional in the text.
	args := append([]any{}, sampleArgs...)
	args = append(args, from, to, from, to)
	return sql, args
}

func (q *Queries) transactionHotspots(ctx context.Context, f model.TransactionDetailFilter, sampled uint64) ([]model.TransactionHotspot, error) {
	sql, args := buildTransactionHotspotsQuery(q.db(), f)

	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query transaction hotspots: %w", err)
	}
	defer rows.Close()

	hotspots := make([]model.TransactionHotspot, 0, maxHotspots)
	for rows.Next() {
		var (
			hotspot model.TransactionHotspot
			selfNS  int64
		)
		if err := rows.Scan(&hotspot.Service, &hotspot.Operation, &hotspot.Kind,
			&hotspot.Backend, &hotspot.Calls, &hotspot.Errors, &selfNS); err != nil {
			return nil, fmt.Errorf("scan transaction hotspot: %w", err)
		}
		if selfNS > 0 {
			hotspot.SelfNs = uint64(selfNS)
		}
		hotspots = append(hotspots, hotspot)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	scaleHotspots(hotspots, sampled)
	return hotspots, nil
}

// scaleHotspots turns the sample's totals into per-transaction numbers.
//
// The share is of the time the breakdown accounts for, not of the
// transaction's wall clock: a transaction that waits on two services at once
// takes less time than the sum of its parts, and a share of wall clock would
// add up to more than one and read as an error.
func scaleHotspots(hotspots []model.TransactionHotspot, sampled uint64) {
	if sampled == 0 {
		return
	}

	var total uint64
	for _, hotspot := range hotspots {
		total += hotspot.SelfNs
	}
	for i := range hotspots {
		hotspots[i].PerTransaction = float64(hotspots[i].Calls) / float64(sampled)
		hotspots[i].AvgNs = hotspots[i].SelfNs / sampled
		if total > 0 {
			hotspots[i].Share = float64(hotspots[i].SelfNs) / float64(total)
		}
	}
}

// buildTransactionSnapshotsQuery reads the traces worth opening.
//
// Failed first and slowest second, each in its own read, because they are two
// questions: "show me one that broke" and "show me one that crawled". Ranking
// them together would answer the first with the slowest failure, which is the
// least representative trace of either.
func buildTransactionSnapshotsQuery(db string, f model.TransactionDetailFilter, reason string) (string, []any) {
	p := &predicates{}
	p.add("start_ts >= ? AND start_ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	having := &predicates{}
	having.add("max(root_service) = ?", f.Service)
	having.add(fmt.Sprintf(transactionNameExpr, "max(root_operation)")+" = ?", f.Name)

	order := "duration_ns DESC"
	if reason == model.SnapshotFailed {
		having.add("sum(error_count) > 0")
		// The most recent failure, not the slowest one: somebody looking for a
		// broken checkout wants the one that just broke.
		order = "started DESC"
	}

	sql := fmt.Sprintf(`SELECT
	trace_id,
	min(start_ts)                 AS started,
	max(duration_ns)              AS duration_ns,
	sum(span_count)               AS spans,
	sum(error_count)              AS errors,
	groupUniqArrayArray(services) AS services
FROM %s.trace_index%s
GROUP BY trace_id
%s
ORDER BY %s
LIMIT %d`, db, p.where(), having.join("HAVING"), order, maxSnapshots)

	return sql, append(p.args, having.args...)
}

func (q *Queries) transactionSnapshots(ctx context.Context, f model.TransactionDetailFilter) ([]model.TransactionSnapshot, error) {
	snapshots := make([]model.TransactionSnapshot, 0, 2*maxSnapshots)
	seen := make(map[model.TraceID]struct{}, 2*maxSnapshots)

	// Failures first, and a trace already listed as a failure is not listed
	// again as the slowest: a broken trace is worth opening for the reason it
	// broke.
	for _, reason := range []string{model.SnapshotFailed, model.SnapshotSlowest} {
		sql, args := buildTransactionSnapshotsQuery(q.db(), f, reason)

		rows, err := q.client.Conn.Query(ctx, sql, args...)
		if err != nil {
			return nil, fmt.Errorf("query transaction snapshots: %w", err)
		}
		for rows.Next() {
			var (
				snapshot model.TransactionSnapshot
				id       []byte
			)
			if err := rows.Scan(&id, &snapshot.Start, &snapshot.DurationNS,
				&snapshot.SpanCount, &snapshot.ErrorCount, &snapshot.Services); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan transaction snapshot: %w", err)
			}
			copy(snapshot.TraceID[:], id)
			if _, ok := seen[snapshot.TraceID]; ok {
				continue
			}
			seen[snapshot.TraceID] = struct{}{}
			snapshot.Reason = reason
			snapshots = append(snapshots, snapshot)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return snapshots, nil
}
