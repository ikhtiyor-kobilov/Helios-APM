package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Real-user monitoring reads the raw span table: page views are few beside
// backend spans, they carry their vitals as attributes no rollup keeps, and
// seven days of them is the window a front-end team asks about.

const (
	maxRUMPages    = 100
	maxRUMErrors   = 20
	maxRUMBrowsers = 20
)

// rumViews is the predicate for the agent's page views.
func rumViews(p *predicates, f model.RUMFilter) {
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add("resource_attrs['helios.rum'] = 'true'")
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)
}

// vitalsColumns reads the p75 of each vital and the load percentiles. A vital
// nobody reported is 0 rather than NaN, which JSON cannot carry.
const vitalsColumns = `
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.lcp']), mapContains(span_attrs, 'webvitals.lcp')), 0) AS lcp,
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.inp']), mapContains(span_attrs, 'webvitals.inp')), 0) AS inp,
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.cls']), mapContains(span_attrs, 'webvitals.cls')), 0) AS cls,
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.fcp']), mapContains(span_attrs, 'webvitals.fcp')), 0) AS fcp,
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.ttfb']), mapContains(span_attrs, 'webvitals.ttfb')), 0) AS ttfb,
	ifNotFinite(quantileIf(0.5)(duration_ns / 1e6, span_attrs['rum.navigation'] = 'load'), 0) AS load_p50,
	ifNotFinite(quantileIf(0.75)(duration_ns / 1e6, span_attrs['rum.navigation'] = 'load'), 0) AS load_p75`

func buildRUMAppsQuery(db string, f model.RUMFilter) (string, []any) {
	p := &predicates{}
	rumViews(p, f)
	p.add("span_kind = 'server'")
	return fmt.Sprintf(`SELECT service_name, count() AS views, countIf(status_code = 'error') AS error_views,
	uniqExact(span_attrs['rum.session']) AS sessions
FROM %s.spans%s
GROUP BY service_name
ORDER BY views DESC`, db, p.where()), p.args
}

func buildRUMTotalsQuery(db string, f model.RUMFilter) (string, []any) {
	p := &predicates{}
	rumViews(p, f)
	p.add("span_kind = 'server'")
	return fmt.Sprintf(`SELECT count() AS views, countIf(status_code = 'error') AS error_views,
	uniqExact(span_attrs['rum.session']) AS sessions,%s
FROM %s.spans%s`, vitalsColumns, db, p.where()), p.args
}

func buildRUMPagesQuery(db string, f model.RUMFilter) (string, []any) {
	p := &predicates{}
	rumViews(p, f)
	p.add("span_kind = 'server'")
	return fmt.Sprintf(`SELECT span_attrs['rum.page'] AS page, count() AS views,
	countIf(status_code = 'error') AS error_views, uniqExact(span_attrs['rum.session']) AS sessions,%s
FROM %s.spans%s
GROUP BY page
ORDER BY views DESC
LIMIT %d`, vitalsColumns, db, p.where(), maxRUMPages), p.args
}

// buildRUMErrorsQuery groups script errors by type and message shape.
func buildRUMErrorsQuery(db string, f model.RUMFilter) (string, []any) {
	p := &predicates{}
	rumViews(p, f)
	p.add("span_name = 'script error'")
	const first = "arrayFirstIndex(name -> name = 'exception', event_name)"
	return fmt.Sprintf(`SELECT
	if(%[1]s > 0, event_attrs[%[1]s]['exception.type'], '') AS error_type,
	status_message AS message,
	count() AS occurrences,
	uniqExact(span_attrs['rum.session']) AS sessions,
	topK(1)(span_attrs['rum.page'])[1] AS page,
	max(timestamp) AS last_seen
FROM %[2]s.spans%[3]s
GROUP BY error_type, message
ORDER BY occurrences DESC
LIMIT %[4]d`, first, db, p.where(), maxRUMErrors), p.args
}

func buildRUMBrowsersQuery(db string, f model.RUMFilter) (string, []any) {
	p := &predicates{}
	rumViews(p, f)
	p.add("span_kind = 'server'")
	return fmt.Sprintf(`SELECT span_attrs['browser.name'] AS name, CAST(span_attrs['browser.mobile'] = 'true', 'Bool') AS mobile,
	count() AS views,
	ifNotFinite(quantileIf(0.75)(toFloat64OrZero(span_attrs['webvitals.lcp']), mapContains(span_attrs, 'webvitals.lcp')), 0) AS lcp
FROM %s.spans%s
GROUP BY name, mobile
ORDER BY views DESC
LIMIT %d`, db, p.where(), maxRUMBrowsers), p.args
}

// RUMApps lists the sites running the agent.
func (q *Queries) RUMApps(ctx context.Context, f model.RUMFilter) ([]model.RUMApp, error) {
	sql, args := buildRUMAppsQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query rum apps: %w", err)
	}
	defer rows.Close()
	apps := []model.RUMApp{}
	for rows.Next() {
		var a model.RUMApp
		if err := rows.Scan(&a.Service, &a.Views, &a.ErrorViews, &a.Sessions); err != nil {
			return nil, fmt.Errorf("scan rum app: %w", err)
		}
		a.ErrorRate = model.ErrorRatio(a.ErrorViews, a.Views)
		apps = append(apps, a)
	}
	return apps, rows.Err()
}

// RUMOverview reads one site's window.
func (q *Queries) RUMOverview(ctx context.Context, f model.RUMFilter) (model.RUMOverview, error) {
	out := model.RUMOverview{Service: f.Service, Pages: []model.RUMPage{}, Errors: []model.RUMError{}, Browsers: []model.RUMBrowser{}}

	sql, args := buildRUMTotalsQuery(q.db(), f)
	row := q.client.Conn.QueryRow(ctx, sql, args...)
	if err := row.Scan(&out.Views, &out.ErrorViews, &out.Sessions,
		&out.Vitals.LCP, &out.Vitals.INP, &out.Vitals.CLS, &out.Vitals.FCP, &out.Vitals.TTFB,
		&out.Vitals.LoadP50, &out.Vitals.LoadP75); err != nil {
		return out, fmt.Errorf("query rum totals: %w", err)
	}
	out.ErrorRate = model.ErrorRatio(out.ErrorViews, out.Views)
	out.Vitals.Rate()

	sql, args = buildRUMPagesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query rum pages: %w", err)
	}
	for rows.Next() {
		var p model.RUMPage
		if err := rows.Scan(&p.Page, &p.Views, &p.ErrorViews, &p.Sessions,
			&p.Vitals.LCP, &p.Vitals.INP, &p.Vitals.CLS, &p.Vitals.FCP, &p.Vitals.TTFB,
			&p.Vitals.LoadP50, &p.Vitals.LoadP75); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan rum page: %w", err)
		}
		p.ErrorRate = model.ErrorRatio(p.ErrorViews, p.Views)
		p.Vitals.Rate()
		out.Pages = append(out.Pages, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	sql, args = buildRUMErrorsQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query rum errors: %w", err)
	}
	for rows.Next() {
		var (
			e    model.RUMError
			last time.Time
		)
		if err := rows.Scan(&e.Type, &e.Message, &e.Count, &e.Sessions, &e.Page, &last); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan rum error: %w", err)
		}
		e.LastSeen = last.UTC().Format(time.RFC3339)
		out.Errors = append(out.Errors, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	sql, args = buildRUMBrowsersQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query rum browsers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b model.RUMBrowser
		if err := rows.Scan(&b.Name, &b.Mobile, &b.Views, &b.LCP); err != nil {
			return out, fmt.Errorf("scan rum browser: %w", err)
		}
		out.Browsers = append(out.Browsers, b)
	}
	return out, rows.Err()
}
