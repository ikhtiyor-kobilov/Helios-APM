package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

const maxBusinessOperations = 50

// firstAttribute is the first non-empty of several span attributes, with each
// name bound as a parameter rather than written into the SQL: the names come
// from configuration, and configuration is not a place SQL should come from.
func firstAttribute(names []string) (string, []any) {
	if len(names) == 0 {
		return "''", nil
	}
	parts := make([]string, len(names))
	args := make([]any, len(names))
	for i, n := range names {
		parts[i] = "span_attrs[?]"
		args[i] = n
	}
	return "arrayFirst(x -> x != '', [" + strings.Join(parts, ", ") + "])", args
}

const businessAggregates = `
	count() AS calls,
	countIf(failed) AS failed_calls,
	uniqExactIf(who, who != '') AS users,
	uniqExactIf(who, who != '' AND failed) AS users_failed,
	sumIf(amount, NOT failed) AS value_ok,
	sumIf(amount, failed) AS value_failed,
	anyIf(currency, currency != '') AS currency_code`

// businessSource is the per-span projection both queries aggregate. Its
// parameters come first in the text, so they come first in the arguments.
func businessSource(db string, f model.BusinessFilter) (string, []any) {
	who, whoArgs := firstAttribute(f.UserAttributes)
	amount, amountArgs := firstAttribute(f.ValueAttributes)

	p := &predicates{}
	if len(f.Services) > 0 {
		p.addIn("service_name", f.Services)
	} else {
		p.add("service_name = ?", f.Service)
	}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("span_kind IN ('server', 'consumer')")
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	args := append([]any{}, whoArgs...)
	args = append(args, amountArgs...)
	args = append(args, model.CurrencyAttribute)
	args = append(args, p.args...)

	return fmt.Sprintf(`(
	SELECT
		toString(span_name) AS operation,
		status_code = 'error' AS failed,
		%s AS who,
		toFloat64OrZero(%s) AS amount,
		span_attrs[?] AS currency
	FROM %s.spans%s
)`, who, amount, db, p.where()), args
}

// buildBusinessQuery is one row per operation that carried a user or a value.
func buildBusinessQuery(db string, f model.BusinessFilter) (string, []any) {
	source, args := businessSource(db, f)
	return fmt.Sprintf(`SELECT operation,%s
FROM %s
GROUP BY operation
HAVING users > 0 OR value_ok != 0 OR value_failed != 0
ORDER BY value_failed DESC, users_failed DESC, calls DESC
LIMIT %d`, businessAggregates, source, maxBusinessOperations), args
}

// buildBusinessTotalQuery is the whole window, every call counted: a service
// whose requests carry nothing still has its calls.
func buildBusinessTotalQuery(db string, f model.BusinessFilter) (string, []any) {
	source, args := businessSource(db, f)
	return fmt.Sprintf(`SELECT%s
FROM %s`, businessAggregates, source), args
}

// Business reads one service's window as customers and money.
func (q *Queries) Business(ctx context.Context, f model.BusinessFilter) (model.BusinessReport, error) {
	report := model.BusinessReport{
		Service: f.Service, Operations: []model.OperationImpact{},
		ValueAttributes: f.ValueAttributes, UserAttributes: f.UserAttributes,
	}

	sql, args := buildBusinessTotalQuery(q.db(), f)
	t := &report.Total
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&t.Calls, &t.Failed, &t.Users, &t.UsersFailed,
		&t.ValueOK, &t.ValueFailed, &t.Currency); err != nil {
		return report, fmt.Errorf("query business total: %w", err)
	}
	if !t.HasData() {
		return report, nil
	}

	sql, args = buildBusinessQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return report, fmt.Errorf("query business impact: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var op model.OperationImpact
		if err := rows.Scan(&op.Name, &op.Calls, &op.Failed, &op.Users, &op.UsersFailed,
			&op.ValueOK, &op.ValueFailed, &op.Currency); err != nil {
			return report, fmt.Errorf("scan business impact: %w", err)
		}
		report.Operations = append(report.Operations, op)
	}
	return report, rows.Err()
}
