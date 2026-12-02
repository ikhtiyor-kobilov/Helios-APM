package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// addErrorTransactions names, on each row with a kept trace, the business
// transaction that trace was: its root span's service and name, named the way
// the transactions list names it. A failing `GET` to a database deep in a
// checkout is that checkout's failure, and the reader looks for it there.
//
// It is the sample trace's root, a fact about one request; a row whose traces
// began in several transactions names the most recent one's. A read that
// fails, or a trace whose root was not kept, leaves the row without one.
func (q *Queries) addErrorTransactions(ctx context.Context, classes []model.ErrorClass, window model.TimeRange) {
	var traces []string
	for i := range classes {
		if !classes[i].SampleTrace.IsZero() {
			traces = append(traces, string(classes[i].SampleTrace[:]))
		}
	}
	if len(traces) == 0 {
		return
	}
	sql, args := buildErrorTransactionsQuery(q.db(), traces, window)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return
	}
	defer rows.Close()

	roots := map[string]model.ErrorTransaction{}
	for rows.Next() {
		var (
			trace []byte
			root  model.ErrorTransaction
		)
		if err := rows.Scan(&trace, &root.Service, &root.Name, &root.Path); err != nil {
			return
		}
		roots[string(trace)] = root
	}
	if rows.Err() != nil {
		return
	}
	for i := range classes {
		if root, ok := roots[string(classes[i].SampleTrace[:])]; ok && root.Name != "" {
			classes[i].Transaction = &model.ErrorTransaction{Service: root.Service, Name: root.Name, Path: root.Path}
		}
	}
}

// buildErrorTransactionsQuery reads the root spans of the given traces. A root
// can start before the window its failure is in, by as long as a request can
// run.
func buildErrorTransactionsQuery(db string, traces []string, window model.TimeRange) (string, []any) {
	sql := fmt.Sprintf(`SELECT trace_id, any(service_name), any(%s), any(%s)
FROM %s.spans
WHERE timestamp >= ? AND timestamp < ?
  AND trace_id IN ?
  AND parent_span_id = toFixedString('', 8)
GROUP BY trace_id`, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), fmt.Sprintf(transactionNameExpr, rootPathExpr), db)
	return sql, []any{window.From.Add(-traceSpanMargin), window.To.Add(traceSpanMargin), unique(traces)}
}

// rootPathExpr is a root span's route, else the path it was asked, without
// query string: what a root named `GET` was a GET of. Ids in it are named
// the way a transaction names them (`/orders/{id}`).
const rootPathExpr = `multiIf(http_route != '', toString(http_route), http_url != '', path(http_url),
	cutFragment(cutQueryString(if(span_attrs['url.path'] != '', span_attrs['url.path'], span_attrs['http.target']))))`
