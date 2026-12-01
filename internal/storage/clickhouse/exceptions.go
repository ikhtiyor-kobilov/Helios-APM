package clickhouse

import (
	"context"
	"fmt"
	"sort"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

// Exceptions is the errors page's second view, as a classic APM's Exceptions
// tab: one row per kind of exception and the service it was thrown in,
// summed over every endpoint and message, with its count and its rate.
//
// The errors list answers "what is failing where"; this answers "which
// exception is the noisiest", which the list splits across one row per
// endpoint and message shape. A failure with no exception is counted by its
// HTTP status (`HTTP 503`); an ERROR line no failed span accounts for by the
// exception type its logger recorded, else by the logger itself.
//
// A failure an error rule took out of the error count is still listed, and
// counted in Ignored: a classic APM keeps an ignored exception in its Exceptions
// view and only stops it marking the transaction as an error, so whoever wrote
// the rule can still see how often it fires.
func (q *Queries) Exceptions(ctx context.Context, f model.ErrorFilter) ([]model.ExceptionGroup, error) {
	limit := errorClassLimit(f.Limit)
	spans, err := q.readExceptionGroups(ctx, buildSpanExceptionsQuery(q.db(), f, limit), "")
	if err != nil {
		return nil, err
	}
	// The log's part improves a list that is already right.
	if logged, err := q.readExceptionGroups(ctx, buildLogExceptionsQuery(q.db(), f, limit), SourceLog); err == nil {
		spans = append(spans, logged...)
	}
	return rankExceptionGroups(spans, f.Range, limit), nil
}

type query struct {
	sql  string
	args []any
}

func (q *Queries) readExceptionGroups(ctx context.Context, read query, source string) ([]model.ExceptionGroup, error) {
	rows, err := q.client.Conn.Query(ctx, read.sql, read.args...)
	if err != nil {
		return nil, fmt.Errorf("query exceptions: %w", err)
	}
	defer rows.Close()
	var groups []model.ExceptionGroup
	for rows.Next() {
		var (
			group         model.ExceptionGroup
			sample, stack string
		)
		if err := rows.Scan(&group.Service, &group.Type, &group.Logger, &group.Occurrences, &group.Ignored, &group.Operations,
			&group.FirstSeen, &group.LastSeen, &sample, &stack); err != nil {
			return nil, fmt.Errorf("scan exception: %w", err)
		}
		group.Source = source
		group.Type = causal.ExceptionType(group.Type, sample, stack)
		group.SampleMessage = errorLogText(causal.RedactText(sample))
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func buildSpanExceptionsQuery(db string, f model.ErrorFilter, limit int) query {
	p := &predicates{}
	// The failures, and those a rule said are not errors (they keep its id).
	p.add(fmt.Sprintf("(status_code = 'error' OR span_attrs['%s'] != '')", model.ErrorRuleAttribute))
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	// The exception type, else the HTTP status the failure answered or got.
	kind := fmt.Sprintf("if(%[1]s != '', %[1]s, if(http_status_code > 0, concat('HTTP ', toString(http_status_code)), ''))", errorTypeExpr())
	sql := fmt.Sprintf(`SELECT
	service_name AS service,
	%s AS type,
	'' AS logger,
	count() AS occurrences,
	countIf(status_code != 'error') AS ignored,
	uniqExact(%s) AS operations,
	min(timestamp) AS first_seen,
	max(timestamp) AS last_seen,
	argMax(trimBoth(%s), timestamp) AS sample_message,
	argMax(if(%s > 0, event_attrs[greatest(%s, 1)]['exception.stacktrace'], ''), timestamp) AS stack
FROM %s.spans%s
GROUP BY service, type
ORDER BY occurrences DESC
LIMIT %d`, kind, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), errorMessageExpr(), exceptionEventIndex, exceptionEventIndex, db, p.where(), limit)
	return query{sql, p.args}
}

func buildLogExceptionsQuery(db string, f model.ErrorFilter, limit int) query {
	// The same lines the errors list reads, grouped coarser.
	where, args := loggedErrorsWhere(db, f)
	sql := fmt.Sprintf(`SELECT
	service_name AS service,
	log_attrs['exception.type'] AS type,
	if(type = '', toString(scope_name), '') AS logger,
	count() AS occurrences,
	toUInt64(0) AS ignored,
	uniqExact(toString(scope_name)) AS operations,
	min(timestamp) AS first_seen,
	max(timestamp) AS last_seen,
	argMax(trimBoth(substringUTF8(body, 1, %d)), timestamp) AS sample_message,
	argMax(log_attrs['exception.stacktrace'], timestamp) AS stack
FROM %s.logs%s
GROUP BY service, type, logger
ORDER BY occurrences DESC
LIMIT %d`, maxErrorLogRunes, db, where, limit)
	return query{sql, args}
}

// rankExceptionGroups merges the span and log groups of one exception in one
// service, gives each its rate over the window, most frequent first.
func rankExceptionGroups(groups []model.ExceptionGroup, window model.TimeRange, limit int) []model.ExceptionGroup {
	type key struct{ service, typ, logger string }
	index := map[key]int{}
	out := make([]model.ExceptionGroup, 0, len(groups))
	for _, group := range groups {
		k := key{group.Service, group.Type, group.Logger}
		i, seen := index[k]
		if !seen {
			index[k] = len(out)
			out = append(out, group)
			continue
		}
		into := &out[i]
		into.Occurrences += group.Occurrences
		into.Ignored += group.Ignored
		into.Operations += group.Operations
		if group.FirstSeen.Before(into.FirstSeen) {
			into.FirstSeen = group.FirstSeen
		}
		if group.LastSeen.After(into.LastSeen) {
			into.LastSeen, into.SampleMessage = group.LastSeen, group.SampleMessage
		}
		if into.Source != group.Source {
			into.Source = "" // thrown in spans and logged as well
		}
	}
	minutes := window.To.Sub(window.From).Minutes()
	for i := range out {
		if minutes > 0 {
			out[i].PerMinute = float64(out[i].Occurrences) / minutes
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Occurrences > out[j].Occurrences })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
