package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/analytics"
	"github.com/helios-io/helios/internal/model"
)

// Analytics runs a parsed analytics query over the window's transactions.
//
// The compiler below is the whole of what a query can make ClickHouse do:
// each field is an expression written here, each function one chosen here,
// and every value the query carries is a bound parameter. The window, the
// environment and the caller's scope are added from the request, not the
// query, so no text can widen them. A query is also bounded in time
// (max_execution_time): an analytics question that takes longer than that is
// a report, and a report should not hold a connection the console needs.
func (q *Queries) Analytics(ctx context.Context, query *analytics.Query, f analytics.Filter) (analytics.Result, error) {
	sql, args := buildAnalyticsQuery(q.db(), query, f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return analytics.Result{}, fmt.Errorf("query analytics: %w", err)
	}
	defer rows.Close()

	cols := query.Columns()
	result := analytics.Result{Columns: make([]analytics.Column, len(cols)), Rows: [][]any{}}
	for i, c := range cols {
		result.Columns[i] = analytics.Column{Name: c.String(), Kind: "text"}
		if analytics.KindOf(c) == analytics.Number {
			result.Columns[i].Kind = "number"
		}
	}
	for rows.Next() {
		dest := make([]any, len(cols))
		for i, c := range result.Columns {
			if c.Kind == "number" {
				dest[i] = new(float64)
			} else {
				dest[i] = new(string)
			}
		}
		if err := rows.Scan(dest...); err != nil {
			return analytics.Result{}, fmt.Errorf("scan analytics: %w", err)
		}
		row := make([]any, len(dest))
		for i, d := range dest {
			switch v := d.(type) {
			case *float64:
				row[i] = *v
			case *string:
				row[i] = *v
			}
		}
		// One row past the limit was asked for, so "there is more" is a
		// fact rather than a guess from a full page.
		if len(result.Rows) == query.Limit {
			result.Truncated = true
			break
		}
		result.Rows = append(result.Rows, row)
	}
	return result, rows.Err()
}

// analyticsCompiler builds the query text and its arguments in step: the
// inner projection carries every field the query names, once, and the outer
// query reads them by alias.
type analyticsCompiler struct {
	f       analytics.Filter
	project []string // inner SELECT expressions, each "expr AS alias"
	args    []any    // the inner projection's arguments, in order
	aliases map[string]string
	outer   []any // the outer WHERE's arguments, in order
}

func (c *analyticsCompiler) alias(item analytics.Item) string {
	key := item.Field
	if item.Field == "attributes" {
		key = "attributes\x00" + item.Attr
	}
	if a, ok := c.aliases[key]; ok {
		return a
	}
	a := fmt.Sprintf("f%d", len(c.aliases))
	c.aliases[key] = a
	switch item.Field {
	case "service":
		c.project = append(c.project, "toString(service_name) AS "+a)
	case "transaction":
		c.project = append(c.project, fmt.Sprintf(transactionNameExpr, "toString(span_name)")+" AS "+a)
	case "env":
		c.project = append(c.project, "toString(deployment_env) AS "+a)
	case "status":
		c.project = append(c.project, "toString(status_code) AS "+a)
	case "method":
		c.project = append(c.project, "toString(http_method) AS "+a)
	case "version":
		c.project = append(c.project, "toString(service_version) AS "+a)
	case "instance":
		c.project = append(c.project, "toString(service_instance_id) AS "+a)
	case "trace_id":
		c.project = append(c.project, "lower(hex(trace_id)) AS "+a)
	case "timestamp":
		c.project = append(c.project, "formatDateTime(timestamp, '%Y-%m-%dT%H:%i:%SZ') AS "+a)
	case "duration":
		c.project = append(c.project, "duration_ns / 1e6 AS "+a)
	case "http_status":
		c.project = append(c.project, "toFloat64(http_status_code) AS "+a)
	case "user":
		expr, args := firstAttribute(c.f.UserAttributes)
		c.project = append(c.project, expr+" AS "+a)
		c.args = append(c.args, args...)
	case "attributes":
		c.project = append(c.project, "span_attrs[?] AS "+a)
		c.args = append(c.args, item.Attr)
	}
	return a
}

// output is an item as a result column: text as String, everything else as
// Float64, which is what Analytics scans.
func (c *analyticsCompiler) output(item analytics.Item) string {
	if item.Agg == "" {
		a := c.alias(item)
		if analytics.KindOf(item) == analytics.Number {
			return "toFloat64(" + a + ")"
		}
		return a
	}
	if item.Star {
		return "toFloat64(count())"
	}
	a := c.alias(item)
	switch item.Agg {
	case "uniq":
		return "toFloat64(uniq(" + a + "))"
	case "p50", "p90", "p95", "p99":
		return "toFloat64(quantile(0." + item.Agg[1:] + ")(" + a + "))"
	default: // avg, min, max, sum: chosen by the parser from a closed list
		return "toFloat64(" + item.Agg + "(" + a + "))"
	}
}

func (c *analyticsCompiler) condition(e analytics.Expr) string {
	switch e := e.(type) {
	case *analytics.Logical:
		parts := make([]string, len(e.Terms))
		for i, t := range e.Terms {
			parts[i] = c.condition(t)
		}
		return "(" + strings.Join(parts, " "+e.Op+" ") + ")"
	case *analytics.Not:
		return "NOT " + c.condition(e.Term)
	case *analytics.In:
		marks := make([]string, len(e.Values))
		for i, v := range e.Values {
			marks[i] = "?"
			c.outer = append(c.outer, literal(v))
		}
		return fmt.Sprintf("(%s IN (%s))", c.alias(e.Item), strings.Join(marks, ", "))
	case *analytics.Compare:
		a := c.alias(e.Item)
		if e.Op == "LIKE" {
			c.outer = append(c.outer, likePattern(e.Value.Text))
			return "(" + a + " LIKE ?)"
		}
		c.outer = append(c.outer, literal(e.Value))
		return fmt.Sprintf("(%s %s ?)", a, e.Op)
	}
	return "1"
}

func literal(v analytics.Value) any {
	if v.Kind == analytics.Number {
		return v.Number
	}
	return v.Text
}

// likePattern turns `*` into LIKE's `%` and escapes what LIKE treats
// specially, the same reading TransactionRule gives a pattern.
func likePattern(pattern string) string {
	return model.TransactionRule{Pattern: pattern}.LikePattern()
}

func buildAnalyticsQuery(db string, query *analytics.Query, f analytics.Filter) (string, []any) {
	c := &analyticsCompiler{f: f, aliases: map[string]string{}}

	cols := query.Columns()
	selects := make([]string, len(cols))
	for i, item := range cols {
		selects[i] = c.output(item)
	}
	var where string
	if query.Where != nil {
		where = "\nWHERE " + c.condition(query.Where)
	}
	var groupBy string
	if len(query.GroupBy) > 0 {
		keys := make([]string, len(query.GroupBy))
		for i, g := range query.GroupBy {
			keys[i] = c.alias(g)
		}
		groupBy = "\nGROUP BY " + strings.Join(keys, ", ")
	}

	// Ordered by what the query asked, or else by what it most likely
	// meant: newest rows first, the biggest group first.
	var orderBy string
	switch {
	case query.OrderBy != nil:
		orderBy = c.output(query.OrderBy.Item)
		if query.OrderBy.Desc {
			orderBy += " DESC"
		}
	case query.Aggregating():
		for i, item := range cols {
			if item.Agg != "" {
				orderBy = selects[i] + " DESC"
				break
			}
		}
	default:
		orderBy = c.alias(analytics.Item{Field: "timestamp"}) + " DESC"
	}

	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.From, f.To)
	p.add(entryPredicate)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	if len(c.project) == 0 {
		// count(*) alone names no field; the inner query still needs a
		// column to be a query.
		c.project = append(c.project, "1 AS f_")
	}
	sql := fmt.Sprintf(`SELECT %s
FROM (
	SELECT %s
	FROM %s.spans%s
)%s%s
ORDER BY %s
LIMIT %d
SETTINGS max_execution_time = 30`,
		strings.Join(selects, ", "), strings.Join(c.project, ", "), db, p.where(),
		where, groupBy, orderBy, query.Limit+1)

	args := append([]any{}, c.args...)
	args = append(args, p.args...)
	args = append(args, c.outer...)
	return sql, args
}
