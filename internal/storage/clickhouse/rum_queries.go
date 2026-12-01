package clickhouse

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/rum"
)

// RUMReader answers the Experience pages from rum_events and, for the
// requests a browser or phone made, from spans.
type RUMReader struct{ client *Client }

func NewRUMReader(c *Client) *RUMReader { return &RUMReader{client: c} }

func (r *RUMReader) db() string { return quoteIdent(r.client.Database) }

// Event sets, as SQL lists.
const (
	viewEvents  = `('browser.page_view', 'browser.route_change')`
	errorEvents = `('exception', 'app.crash', 'device.crash', 'device.anr')`
	crashEvents = `('app.crash', 'device.crash')`
	// mobileScreenSpan is the span OpenTelemetry Android writes each time an
	// activity or fragment comes to the front: one screen view.
	mobileScreenSpan = `'Resumed'`
	// screenExpr names the screen a mobile span is about.
	screenExpr = `coalesce(nullIf(span_attrs['app.screen.name'], ''), nullIf(span_attrs['activity.name'], ''), nullIf(span_attrs['fragment.name'], ''), '')`
	// sessionAttr is where the door put the sender's session.id.
	sessionAttr = `span_attrs['` + rum.SessionAttribute + `']`
)

// eventWhere is the predicate every rum_events read starts from.
func eventWhere(f rum.Filter) (string, []any) {
	where := []string{"app = ?", "timestamp >= ?", "timestamp < ?"}
	args := []any{f.App, f.Range.From, f.Range.To}
	for _, opt := range []struct{ column, value string }{
		{"deployment_env", f.Env}, {"page_route", f.Route}, {"browser", f.Browser}, {"os", f.OS},
		{"device_type", f.DeviceType}, {"app_version", f.AppVersion},
	} {
		if opt.value != "" {
			where = append(where, opt.column+" = ?")
			args = append(args, opt.value)
		}
	}
	return strings.Join(where, " AND "), args
}

// spanWhere is the same for the app's spans. The browser and system slices
// do not apply: a span carries the user agent only in its resource.
func spanWhere(f rum.Filter) (string, []any) {
	where := []string{"service_name = ?", "timestamp >= ?", "timestamp < ?"}
	args := []any{f.App, f.Range.From, f.Range.To}
	if f.Env != "" {
		where = append(where, "deployment_env = ?")
		args = append(args, f.Env)
	}
	if f.AppVersion != "" {
		where = append(where, "service_version = ?")
		args = append(args, f.AppVersion)
	}
	return strings.Join(where, " AND "), args
}

// p75 of one metric's values, NaN when there are none.
func p75(cond string) string {
	return "quantileIf(0.75)(assumeNotNull(value), value IS NOT NULL AND " + cond + ")"
}

func vitalP75(metric string) string {
	return p75("event = 'browser.web_vital' AND metric = '" + metric + "'")
}

var summaryColumns = `uniqExactIf(session_id, session_id != ''),
	countIf(event IN ` + viewEvents + `),
	countIf(event IN ` + errorEvents + `),
	uniqExactIf(session_id, event IN ` + errorEvents + ` AND session_id != ''),
	countIf(event IN ` + crashEvents + `),
	countIf(event = 'device.anr'),
	` + p75("event = 'browser.page_view'") + `,
	` + vitalP75("lcp") + `, ` + vitalP75("inp") + `, ` + vitalP75("cls") + `,
	` + vitalP75("fcp") + `, ` + vitalP75("ttfb") + `,
	max(timestamp)`

func scanSummary(scan func(...any) error, s *rum.Summary) error {
	var (
		load, lcp, inp, cls, fcp, ttfb float64
		last                           time.Time
	)
	if err := scan(&s.Sessions, &s.PageViews, &s.Errors, &s.ErrorSessions, &s.Crashes, &s.ANRs,
		&load, &lcp, &inp, &cls, &fcp, &ttfb, &last); err != nil {
		return err
	}
	s.LoadP75, s.LCPP75, s.INPP75, s.CLSP75, s.FCPP75, s.TTFBP75 =
		rumMeasured(load), rumMeasured(lcp), rumMeasured(inp), rumMeasured(cls), rumMeasured(fcp), rumMeasured(ttfb)
	if !last.IsZero() && last.Unix() > 0 {
		s.LastSeen = &last
	}
	return nil
}

// rumMeasured turns ClickHouse's NaN for "no values" into nil.
func rumMeasured(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// Summaries reads every app's figures over a window, keyed by app. Apps with
// nothing in the window are absent.
func (r *RUMReader) Summaries(ctx context.Context, apps []string, from, to time.Time) (map[string]rum.Summary, error) {
	out := map[string]rum.Summary{}
	if len(apps) == 0 {
		return out, nil
	}
	rows, err := r.client.Conn.Query(ctx, `SELECT app, `+summaryColumns+`
FROM `+r.db()+`.rum_events WHERE app IN ? AND timestamp >= ? AND timestamp < ? GROUP BY app`, apps, from, to)
	if err != nil {
		return nil, fmt.Errorf("rum summaries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s rum.Summary
		var app string
		scan := func(dest ...any) error { return rows.Scan(append([]any{&app}, dest...)...) }
		if err := scanSummary(scan, &s); err != nil {
			return nil, fmt.Errorf("scan rum summary: %w", err)
		}
		s.App = app
		out[app] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Requests, screen views and sessions seen only in spans (a phone app
	// that never crashed sends no events, but its spans carry the session).
	rows, err = r.client.Conn.Query(ctx, `SELECT service_name,
	countIf(span_kind = 'client'), countIf(span_kind = 'client' AND status_code = 'error'),
	countIf(span_name = `+mobileScreenSpan+`), max(timestamp)
FROM `+r.db()+`.spans WHERE service_name IN ? AND timestamp >= ? AND timestamp < ? GROUP BY service_name`, apps, from, to)
	if err != nil {
		return nil, fmt.Errorf("rum span summaries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			app                    string
			calls, failed, screens uint64
			last                   time.Time
		)
		if err := rows.Scan(&app, &calls, &failed, &screens, &last); err != nil {
			return nil, fmt.Errorf("scan rum span summary: %w", err)
		}
		s := out[app]
		s.App = app
		s.Requests, s.FailedRequests = calls, failed
		s.PageViews += screens
		if s.LastSeen == nil || last.After(*s.LastSeen) {
			last := last
			s.LastSeen = &last
		}
		out[app] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sessions, err := r.sessionCounts(ctx, apps, from, to)
	if err != nil {
		return nil, err
	}
	for app, n := range sessions {
		s := out[app]
		s.Sessions = n
		out[app] = s
	}
	return out, nil
}

// sessionCounts counts distinct sessions across events and spans together.
func (r *RUMReader) sessionCounts(ctx context.Context, apps []string, from, to time.Time) (map[string]uint64, error) {
	rows, err := r.client.Conn.Query(ctx, `SELECT app, uniqExact(sid) FROM (
	SELECT app, session_id AS sid FROM `+r.db()+`.rum_events
	WHERE app IN ? AND timestamp >= ? AND timestamp < ? AND session_id != ''
	UNION ALL
	SELECT service_name AS app, `+sessionAttr+` AS sid FROM `+r.db()+`.spans
	WHERE service_name IN ? AND timestamp >= ? AND timestamp < ? AND `+sessionAttr+` != ''
) GROUP BY app`, apps, from, to, apps, from, to)
	if err != nil {
		return nil, fmt.Errorf("rum sessions: %w", err)
	}
	defer rows.Close()
	out := map[string]uint64{}
	for rows.Next() {
		var app string
		var n uint64
		if err := rows.Scan(&app, &n); err != nil {
			return nil, err
		}
		out[app] = n
	}
	return out, rows.Err()
}

// Step picks a bucket for a window: about a hundred points or fewer.
func Step(d time.Duration) time.Duration {
	switch {
	case d <= time.Hour:
		return time.Minute
	case d <= 6*time.Hour:
		return 5 * time.Minute
	case d <= 24*time.Hour:
		return 15 * time.Minute
	default:
		return time.Hour
	}
}

// Overview reads one app's head: totals, vital ratings and the series.
func (r *RUMReader) Overview(ctx context.Context, f rum.Filter) (rum.Overview, error) {
	var out rum.Overview
	where, args := eventWhere(f)
	row := r.client.Conn.QueryRow(ctx, `SELECT `+summaryColumns+` FROM `+r.db()+`.rum_events WHERE `+where, args...)
	if err := scanSummary(row.Scan, &out.Summary); err != nil {
		return out, fmt.Errorf("rum overview: %w", err)
	}
	out.Summary.App = f.App

	// Spans carry no browser, system or page of their own, so a slice by
	// one of those reads no requests rather than all of them.
	sliced := f.Route != "" || f.Browser != "" || f.OS != "" || f.DeviceType != ""
	sw, sargs := spanWhere(f)
	var screens uint64
	if sliced {
		sw += " AND 0"
	}
	if err := r.client.Conn.QueryRow(ctx, `SELECT countIf(span_kind = 'client'),
	countIf(span_kind = 'client' AND status_code = 'error'), countIf(span_name = `+mobileScreenSpan+`)
FROM `+r.db()+`.spans WHERE `+sw, sargs...).Scan(&out.Summary.Requests, &out.Summary.FailedRequests, &screens); err != nil {
		return out, fmt.Errorf("rum overview spans: %w", err)
	}
	out.Summary.PageViews += screens

	ratings, err := r.client.Conn.Query(ctx, `SELECT metric, countIf(rating = 'good'),
	countIf(rating = 'needs-improvement'), countIf(rating = 'poor')
FROM `+r.db()+`.rum_events WHERE `+where+` AND event = 'browser.web_vital' GROUP BY metric ORDER BY metric`, args...)
	if err != nil {
		return out, fmt.Errorf("rum ratings: %w", err)
	}
	defer ratings.Close()
	out.Ratings = []rum.VitalRatings{}
	for ratings.Next() {
		var v rum.VitalRatings
		if err := ratings.Scan(&v.Metric, &v.Good, &v.NeedsImprovement, &v.Poor); err != nil {
			return out, err
		}
		out.Ratings = append(out.Ratings, v)
	}
	if err := ratings.Err(); err != nil {
		return out, err
	}

	step := Step(f.Range.Duration())
	out.Step = step.String()
	series, err := r.client.Conn.Query(ctx, `SELECT toStartOfInterval(timestamp, INTERVAL `+
		strconv.Itoa(int(step.Seconds()))+` SECOND) AS at,
	uniqExactIf(session_id, session_id != ''), countIf(event IN `+viewEvents+`), countIf(event IN `+errorEvents+`),
	`+p75("event = 'browser.page_view'")+`, `+vitalP75("lcp")+`, `+vitalP75("inp")+`, `+vitalP75("cls")+`
FROM `+r.db()+`.rum_events WHERE `+where+` GROUP BY at ORDER BY at`, args...)
	if err != nil {
		return out, fmt.Errorf("rum series: %w", err)
	}
	defer series.Close()
	out.Series = []rum.SeriesPoint{}
	for series.Next() {
		var (
			p                   rum.SeriesPoint
			load, lcp, inp, cls float64
		)
		if err := series.Scan(&p.At, &p.Sessions, &p.PageViews, &p.Errors, &load, &lcp, &inp, &cls); err != nil {
			return out, err
		}
		p.At = p.At.UTC()
		p.LoadP75, p.LCPP75, p.INPP75, p.CLSP75 = rumMeasured(load), rumMeasured(lcp), rumMeasured(inp), rumMeasured(cls)
		out.Series = append(out.Series, p)
	}
	if err := series.Err(); err != nil {
		return out, err
	}

	sessions, err := r.sessionCounts(ctx, []string{f.App}, f.Range.From, f.Range.To)
	if err != nil {
		return out, err
	}
	if n := sessions[f.App]; n > out.Summary.Sessions && f.Route == "" && f.Browser == "" && f.OS == "" {
		out.Summary.Sessions = n
	}
	return out, nil
}

// Pages lists the app's pages by route (web) or screens (phone), most viewed
// first.
func (r *RUMReader) Pages(ctx context.Context, f rum.Filter, mobile bool, limit int) ([]rum.PageRow, error) {
	where, args := eventWhere(f)
	rows, err := r.client.Conn.Query(ctx, `SELECT page_route, countIf(event IN `+viewEvents+`),
	uniqExactIf(session_id, session_id != ''), countIf(event IN `+errorEvents+`),
	`+p75("event = 'browser.page_view'")+`, `+vitalP75("lcp")+`, `+vitalP75("inp")+`, `+vitalP75("cls")+`,
	anyIf(page_url, page_url != '')
FROM `+r.db()+`.rum_events WHERE `+where+` AND page_route != '' GROUP BY page_route`, args...)
	if err != nil {
		return nil, fmt.Errorf("rum pages: %w", err)
	}
	defer rows.Close()
	byRoute := map[string]*rum.PageRow{}
	for rows.Next() {
		var (
			p                   rum.PageRow
			load, lcp, inp, cls float64
		)
		if err := rows.Scan(&p.Route, &p.Views, &p.Sessions, &p.Errors, &load, &lcp, &inp, &cls, &p.SampleURL); err != nil {
			return nil, err
		}
		p.LoadP75, p.LCPP75, p.INPP75, p.CLSP75 = rumMeasured(load), rumMeasured(lcp), rumMeasured(inp), rumMeasured(cls)
		byRoute[p.Route] = &p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if mobile {
		sw, sargs := spanWhere(f)
		screens, err := r.client.Conn.Query(ctx, `SELECT `+screenExpr+` AS screen, count(),
	uniqExactIf(`+sessionAttr+`, `+sessionAttr+` != '')
FROM `+r.db()+`.spans WHERE `+sw+` AND span_name = `+mobileScreenSpan+` GROUP BY screen HAVING screen != ''`, sargs...)
		if err != nil {
			return nil, fmt.Errorf("rum screens: %w", err)
		}
		defer screens.Close()
		for screens.Next() {
			var (
				name           string
				views, session uint64
			)
			if err := screens.Scan(&name, &views, &session); err != nil {
				return nil, err
			}
			p, ok := byRoute[name]
			if !ok {
				p = &rum.PageRow{Route: name, SampleURL: name}
				byRoute[name] = p
			}
			p.Views += views
			if session > p.Sessions {
				p.Sessions = session
			}
		}
		if err := screens.Err(); err != nil {
			return nil, err
		}
	}

	out := make([]rum.PageRow, 0, len(byRoute))
	for _, p := range byRoute {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		return out[i].Route < out[j].Route
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

const errorGroupColumns = `toString(fingerprint), any(event), any(error_type), any(message), any(source), count(),
	uniqExactIf(session_id, session_id != ''), min(timestamp), max(timestamp),
	groupUniqArrayIf(5)(page_route, page_route != ''), groupUniqArrayIf(5)(app_version, app_version != '')`

func scanErrorGroup(scan func(...any) error) (rum.ErrorGroup, error) {
	var g rum.ErrorGroup
	err := scan(&g.Fingerprint, &g.Event, &g.Type, &g.Message, &g.Source, &g.Count, &g.Sessions,
		&g.FirstSeen, &g.LastSeen, &g.Pages, &g.Versions)
	g.FirstSeen, g.LastSeen = g.FirstSeen.UTC(), g.LastSeen.UTC()
	sort.Strings(g.Pages)
	sort.Strings(g.Versions)
	return g, err
}

// Errors groups the app's errors, crashes and ANRs, most frequent first.
func (r *RUMReader) Errors(ctx context.Context, f rum.Filter, limit int) ([]rum.ErrorGroup, error) {
	where, args := eventWhere(f)
	rows, err := r.client.Conn.Query(ctx, `SELECT `+errorGroupColumns+`
FROM `+r.db()+`.rum_events WHERE `+where+` AND event IN `+errorEvents+`
GROUP BY fingerprint ORDER BY count() DESC, max(timestamp) DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("rum errors: %w", err)
	}
	defer rows.Close()
	out := []rum.ErrorGroup{}
	for rows.Next() {
		g, err := scanErrorGroup(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan rum error: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ErrorDetail opens one group. found is false when the fingerprint has no
// occurrence in the window.
func (r *RUMReader) ErrorDetail(ctx context.Context, f rum.Filter, fingerprint uint64) (rum.ErrorDetail, bool, error) {
	var out rum.ErrorDetail
	where, args := eventWhere(f)
	where += " AND event IN " + errorEvents + " AND fingerprint = ?"
	args = append(args, fingerprint)

	row := r.client.Conn.QueryRow(ctx, `SELECT `+errorGroupColumns+`, argMax(stack, timestamp)
FROM `+r.db()+`.rum_events WHERE `+where+` GROUP BY fingerprint`, args...)
	var stack string
	g, err := scanErrorGroup(func(dest ...any) error { return row.Scan(append(dest, &stack)...) })
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, false, nil
		}
		return out, false, fmt.Errorf("rum error detail: %w", err)
	}
	out.Group, out.Stack = g, stack

	breakdown := func(expr string) ([]rum.Count, error) {
		rows, err := r.client.Conn.Query(ctx, `SELECT `+expr+` AS v, count() AS n FROM `+r.db()+`.rum_events
WHERE `+where+` GROUP BY v ORDER BY n DESC, v LIMIT 10`, args...)
		if err != nil {
			return nil, fmt.Errorf("rum error breakdown: %w", err)
		}
		defer rows.Close()
		counts := []rum.Count{}
		for rows.Next() {
			var c rum.Count
			if err := rows.Scan(&c.Value, &c.Count); err != nil {
				return nil, err
			}
			counts = append(counts, c)
		}
		return counts, rows.Err()
	}
	if out.Browsers, err = breakdown(`trim(concat(browser, ' ', browser_version))`); err != nil {
		return out, true, err
	}
	if out.OSes, err = breakdown(`trim(concat(os, ' ', os_version))`); err != nil {
		return out, true, err
	}
	if out.Versions, err = breakdown(`app_version`); err != nil {
		return out, true, err
	}
	if out.Pages, err = breakdown(`page_route`); err != nil {
		return out, true, err
	}

	rows, err := r.client.Conn.Query(ctx, `SELECT timestamp, session_id, page_url, trim(concat(browser, ' ', browser_version)),
	trim(concat(os, ' ', os_version)), app_version, if(device_model != '', device_model, device_type), trace_id, message
FROM `+r.db()+`.rum_events WHERE `+where+` ORDER BY timestamp DESC LIMIT 50`, args...)
	if err != nil {
		return out, true, fmt.Errorf("rum occurrences: %w", err)
	}
	defer rows.Close()
	out.Occurrences = []rum.Occurrence{}
	for rows.Next() {
		var (
			o     rum.Occurrence
			trace []byte
		)
		if err := rows.Scan(&o.At, &o.SessionID, &o.Page, &o.Browser, &o.OS, &o.AppVersion, &o.Device, &trace, &o.Message); err != nil {
			return out, true, err
		}
		o.At = o.At.UTC()
		o.TraceID = traceHex(trace)
		out.Occurrences = append(out.Occurrences, o)
	}
	return out, true, rows.Err()
}

// maskedPathSQL masks numeric and long hex/uuid path segments, as
// rum.MaskRoute does, applied twice so neighbouring segments are both caught.
// No "?" may appear in it: the driver reads every one as a parameter.
const maskedPathSQL = `replaceRegexpOne(replaceRegexpAll(replaceRegexpAll(concat(path(http_url), '/'),
	'/([0-9][^/]*|[0-9a-fA-F-]{12,})/', '/{id}/'), '/([0-9][^/]*|[0-9a-fA-F-]{12,})/', '/{id}/'), '/$', '')`

// Requests groups the app's own outgoing calls: method, host, masked path.
func (r *RUMReader) Requests(ctx context.Context, f rum.Filter, limit int) ([]rum.RequestRow, error) {
	where, args := spanWhere(f)
	rows, err := r.client.Conn.Query(ctx, `SELECT http_method, domain(http_url) AS host, `+maskedPathSQL+` AS p,
	count(), countIf(status_code = 'error'),
	quantile(0.5)(duration_ns) / 1e6, quantile(0.95)(duration_ns) / 1e6,
	topKIf(5)(http_status_code, http_status_code != 0), any(trace_id), argMax(trace_id, duration_ns)
FROM `+r.db()+`.spans WHERE `+where+` AND span_kind = 'client'
GROUP BY http_method, host, p ORDER BY count() DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("rum requests: %w", err)
	}
	defer rows.Close()
	out := []rum.RequestRow{}
	for rows.Next() {
		var (
			row          rum.RequestRow
			sample, slow []byte
		)
		if err := rows.Scan(&row.Method, &row.Host, &row.Path, &row.Calls, &row.Failed, &row.P50Ms, &row.P95Ms,
			&row.Statuses, &sample, &slow); err != nil {
			return nil, fmt.Errorf("scan rum request: %w", err)
		}
		if row.Path == "" {
			row.Path = "/"
		}
		row.SampleTrace, row.SlowTrace = traceHex(sample), traceHex(slow)
		out = append(out, row)
	}
	return out, rows.Err()
}

const sessionColumns = `session_id, min(timestamp), max(timestamp), countIf(event IN ` + viewEvents + `),
	countIf(event IN ` + errorEvents + `), anyIf(trim(concat(browser, ' ', browser_version)), browser != ''),
	anyIf(trim(concat(os, ' ', os_version)), os != ''), anyIf(if(device_model != '', device_model, device_type), device_type != ''),
	anyIf(app_version, app_version != ''), argMinIf(page_route, timestamp, page_route != ''),
	argMaxIf(page_route, timestamp, page_route != ''), anyIf(attrs['enduser.id'], attrs['enduser.id'] != '')`

func scanSession(scan func(...any) error) (rum.SessionRow, error) {
	var s rum.SessionRow
	err := scan(&s.ID, &s.Start, &s.End, &s.Views, &s.Errors, &s.Browser, &s.OS, &s.Device, &s.AppVersion,
		&s.EntryPage, &s.LastPage, &s.User)
	s.Start, s.End = s.Start.UTC(), s.End.UTC()
	return s, err
}

// Sessions lists the window's sessions, the most recent first. withErrors
// keeps only those that met an error.
func (r *RUMReader) Sessions(ctx context.Context, f rum.Filter, withErrors bool, limit int) ([]rum.SessionRow, error) {
	where, args := eventWhere(f)
	having := ""
	if withErrors {
		having = " HAVING countIf(event IN " + errorEvents + ") > 0"
	}
	rows, err := r.client.Conn.Query(ctx, `SELECT `+sessionColumns+`
FROM `+r.db()+`.rum_events WHERE `+where+` AND session_id != '' GROUP BY session_id`+having+`
ORDER BY max(timestamp) DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("rum sessions: %w", err)
	}
	defer rows.Close()
	out := []rum.SessionRow{}
	for rows.Next() {
		s, err := scanSession(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan rum session: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// maxTimeline bounds one session's steps.
const maxTimeline = 500

// Session opens one session: its row and every event and span in order.
func (r *RUMReader) Session(ctx context.Context, f rum.Filter, id string) (rum.Session, bool, error) {
	var out rum.Session
	row := r.client.Conn.QueryRow(ctx, `SELECT `+sessionColumns+` FROM `+r.db()+`.rum_events
WHERE app = ? AND timestamp >= ? AND timestamp < ? AND session_id = ? GROUP BY session_id`,
		f.App, f.Range.From, f.Range.To, id)
	s, err := scanSession(row.Scan)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, false, fmt.Errorf("rum session: %w", err)
	}
	if found {
		out.Session = s
	} else {
		out.Session = rum.SessionRow{ID: id}
	}

	events, err := r.client.Conn.Query(ctx, `SELECT timestamp, event, page_route, metric, value, rating,
	if(error_type != '', concat(error_type, ': ', message), message), if(fingerprint = 0, '', toString(fingerprint)), trace_id
FROM `+r.db()+`.rum_events WHERE app = ? AND timestamp >= ? AND timestamp < ? AND session_id = ?
ORDER BY timestamp LIMIT ?`, f.App, f.Range.From, f.Range.To, id, maxTimeline+1)
	if err != nil {
		return out, false, fmt.Errorf("rum session events: %w", err)
	}
	defer events.Close()
	for events.Next() {
		var (
			item  rum.TimelineItem
			trace []byte
		)
		if err := events.Scan(&item.At, &item.Name, &item.Page, &item.Metric, &item.Value, &item.Rating,
			&item.Detail, &item.Fingerprint, &trace); err != nil {
			return out, false, err
		}
		item.At, item.Kind, item.TraceID = item.At.UTC(), "event", traceHex(trace)
		out.Timeline = append(out.Timeline, item)
	}
	if err := events.Err(); err != nil {
		return out, false, err
	}

	spans, err := r.client.Conn.Query(ctx, `SELECT timestamp, span_name, trim(concat(http_method, ' ', http_url)),
	duration_ns / 1e6, http_status_code, status_code = 'error', trace_id
FROM `+r.db()+`.spans WHERE service_name = ? AND timestamp >= ? AND timestamp < ? AND `+sessionAttr+` = ?
ORDER BY timestamp LIMIT ?`, f.App, f.Range.From, f.Range.To, id, maxTimeline+1)
	if err != nil {
		return out, false, fmt.Errorf("rum session spans: %w", err)
	}
	defer spans.Close()
	for spans.Next() {
		var (
			item  rum.TimelineItem
			ms    float64
			trace []byte
		)
		if err := spans.Scan(&item.At, &item.Name, &item.Detail, &ms, &item.Status, &item.Failed, &trace); err != nil {
			return out, false, err
		}
		item.At, item.Kind, item.TraceID, item.DurationMs = item.At.UTC(), "span", traceHex(trace), &ms
		item.Detail = rum.StripQuery(item.Detail)
		out.Timeline = append(out.Timeline, item)
	}
	if err := spans.Err(); err != nil {
		return out, false, err
	}
	found = found || len(out.Timeline) > 0

	sort.SliceStable(out.Timeline, func(i, j int) bool { return out.Timeline[i].At.Before(out.Timeline[j].At) })
	if len(out.Timeline) > maxTimeline {
		out.Timeline, out.Truncated = out.Timeline[:maxTimeline], true
	}
	if out.Timeline == nil {
		out.Timeline = []rum.TimelineItem{}
	}
	return out, found, nil
}

// Environments reads the app's users by browser, system, device and version.
func (r *RUMReader) Environments(ctx context.Context, f rum.Filter) (rum.Environments, error) {
	where, args := eventWhere(f)
	read := func(expr string) ([]rum.BreakdownRow, error) {
		rows, err := r.client.Conn.Query(ctx, `SELECT `+expr+` AS v, uniqExactIf(session_id, session_id != '') AS s,
	countIf(event IN `+viewEvents+`), countIf(event IN `+errorEvents+`), `+vitalP75("lcp")+`, `+p75("event = 'browser.page_view'")+`
FROM `+r.db()+`.rum_events WHERE `+where+` GROUP BY v HAVING v != '' ORDER BY s DESC, v LIMIT 20`, args...)
		if err != nil {
			return nil, fmt.Errorf("rum environments: %w", err)
		}
		defer rows.Close()
		out := []rum.BreakdownRow{}
		for rows.Next() {
			var (
				b         rum.BreakdownRow
				lcp, load float64
			)
			if err := rows.Scan(&b.Value, &b.Sessions, &b.PageViews, &b.Errors, &lcp, &load); err != nil {
				return nil, err
			}
			b.LCPP75, b.LoadP75 = rumMeasured(lcp), rumMeasured(load)
			out = append(out, b)
		}
		return out, rows.Err()
	}
	var (
		out rum.Environments
		err error
	)
	if out.Browsers, err = read(`trim(concat(browser, ' ', browser_version))`); err != nil {
		return out, err
	}
	if out.OSes, err = read(`trim(concat(os, ' ', os_version))`); err != nil {
		return out, err
	}
	if out.Devices, err = read(`device_type`); err != nil {
		return out, err
	}
	if out.Versions, err = read(`app_version`); err != nil {
		return out, err
	}
	out.Models, err = read(`device_model`)
	return out, err
}

// AppStarts reads a phone app's start spans by start type.
func (r *RUMReader) AppStarts(ctx context.Context, f rum.Filter) ([]rum.AppStartRow, error) {
	where, args := spanWhere(f)
	rows, err := r.client.Conn.Query(ctx, `SELECT coalesce(nullIf(span_attrs['start.type'], ''), nullIf(span_attrs['app.start.type'], ''), '') AS t,
	count(), quantile(0.5)(duration_ns) / 1e6, quantile(0.9)(duration_ns) / 1e6, argMax(trace_id, duration_ns)
FROM `+r.db()+`.spans WHERE `+where+` AND span_name IN ('AppStart', 'app.start') GROUP BY t ORDER BY count() DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("rum app starts: %w", err)
	}
	defer rows.Close()
	out := []rum.AppStartRow{}
	for rows.Next() {
		var (
			s    rum.AppStartRow
			slow []byte
		)
		if err := rows.Scan(&s.Type, &s.Count, &s.P50Ms, &s.P90Ms, &slow); err != nil {
			return nil, err
		}
		s.SlowTrace = traceHex(slow)
		out = append(out, s)
	}
	return out, rows.Err()
}

// traceHex prints a stored trace id, or "" for none.
func traceHex(b []byte) string {
	for _, c := range b {
		if c != 0 {
			return hex.EncodeToString(b)
		}
	}
	return ""
}
