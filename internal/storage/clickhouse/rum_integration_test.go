//go:build integration

package clickhouse_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/rum"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// One web app's two sessions — page views, vitals, a script error twice, and
// fetch spans of which one failed — read back through every Experience query.
func TestRUM_WriteAndReadEveryView(t *testing.T) {
	client := connect(t)
	app := fmt.Sprintf("itest-rum-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Cleanup(func() {
		c, done := context.WithTimeout(context.Background(), 60*time.Second)
		defer done()
		_ = client.Conn.Exec(c, "ALTER TABLE "+client.Database+".rum_events DELETE WHERE app = ?", app)
		_ = client.Conn.Exec(c, "ALTER TABLE "+client.Database+".spans DELETE WHERE service_name = ?", app)
	})

	at := bucketStart()
	f := func(v float64) *float64 { return &v }
	trace := model.TraceID{0x0a, 0xf7, 0x65, 0x19, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	base := rum.Event{App: app, Platform: rum.PlatformWeb, Env: "itest", AppVersion: "2.4.1",
		Browser: "Chrome", BrowserVersion: "131", OS: "Windows", OSVersion: "10.0", DeviceType: "desktop"}
	ev := func(offset time.Duration, session, name, route string, mod func(*rum.Event)) rum.Event {
		e := base
		e.Timestamp, e.SessionID, e.Name, e.PageRoute, e.PageURL = at.Add(offset), session, name, route, route
		if mod != nil {
			mod(&e)
		}
		return e
	}
	stack := "TypeError: x\n    at render (https://shop.example/assets/index-D7zvQ9LB.js:1:2345)"
	fp := rum.Fingerprint("TypeError", "Cannot read properties of undefined (reading 'id')", stack)
	failure := func(e *rum.Event) {
		e.ErrorType, e.Message, e.Stack, e.Source, e.Fingerprint, e.TraceID =
			"TypeError", "Cannot read properties of undefined (reading 'id')", stack, rum.FirstFrame(stack), fp, trace
	}
	events := []rum.Event{
		ev(0, "s-1", rum.EventPageView, "/orders/{id}", func(e *rum.Event) { e.Metric, e.Value = "load", f(1200) }),
		ev(time.Second, "s-1", rum.EventWebVital, "/orders/{id}", func(e *rum.Event) {
			e.Metric, e.Value, e.Rating = "lcp", f(2600), "needs-improvement"
		}),
		ev(2*time.Second, "s-1", rum.EventException, "/orders/{id}", failure),
		ev(3*time.Second, "s-1", rum.EventRouteChange, "/cart", nil),
		ev(10*time.Second, "s-2", rum.EventPageView, "/", func(e *rum.Event) {
			e.Metric, e.Value, e.Browser, e.BrowserVersion = "load", f(800), "Firefox", "133"
		}),
		ev(11*time.Second, "s-2", rum.EventWebVital, "/", func(e *rum.Event) { e.Metric, e.Value, e.Rating = "lcp", f(1500), "good" }),
		ev(12*time.Second, "s-2", rum.EventException, "/", failure),
		// Closed before it loaded: a page view with no load time.
		ev(13*time.Second, "s-2", rum.EventPageView, "/", func(e *rum.Event) { e.Metric = "load" }),
	}
	if err := chstore.NewRUMWriter(client).WriteRUM(ctx, events); err != nil {
		t.Fatalf("WriteRUM: %v", err)
	}
	span := func(offset time.Duration, id byte, url string, status uint16, ms int, failed bool) model.Span {
		s := model.Span{Timestamp: at.Add(offset), TraceID: model.TraceID{id, 1}, SpanID: model.SpanID{id},
			ServiceName: app, DeploymentEnv: "itest", ServiceVersion: "2.4.1", Name: "HTTP GET", Kind: model.KindClient,
			DurationNS: uint64(ms) * uint64(time.Millisecond), HTTPMethod: "GET", HTTPURL: url, HTTPStatusCode: status,
			Attributes:         map[string]string{rum.SessionAttribute: "s-1"},
			ResourceAttributes: map[string]string{rum.PlatformAttribute: "web"}}
		if failed {
			s.StatusCode = model.StatusError
		}
		return s
	}
	if err := chstore.NewSpanWriter(client).WriteSpans(ctx, []model.Span{
		span(500*time.Millisecond, 1, "https://api.shop.example/orders/1842?x=1", 200, 120, false),
		span(600*time.Millisecond, 2, "https://api.shop.example/orders/77", 502, 900, true),
	}); err != nil {
		t.Fatalf("WriteSpans: %v", err)
	}

	reader := chstore.NewRUMReader(client)
	filter := rum.Filter{App: app, Range: testRange(at)}

	sums, err := reader.Summaries(ctx, []string{app}, filter.Range.From, filter.Range.To)
	if err != nil {
		t.Fatalf("Summaries: %v", err)
	}
	s := sums[app]
	if s.Sessions != 2 || s.PageViews != 4 || s.Errors != 2 || s.ErrorSessions != 2 || s.Requests != 2 ||
		s.FailedRequests != 1 || s.LoadP75 == nil || s.LCPP75 == nil || s.INPP75 != nil || s.LastSeen == nil {
		t.Fatalf("summary = %+v", s)
	}

	ov, err := reader.Overview(ctx, filter)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.Summary.PageViews != 4 || len(ov.Series) == 0 || len(ov.Ratings) != 1 || ov.Ratings[0].Good != 1 ||
		ov.Ratings[0].NeedsImprovement != 1 {
		t.Fatalf("overview = %+v", ov)
	}

	pages, err := reader.Pages(ctx, filter, false, 50)
	if err != nil {
		t.Fatalf("Pages: %v", err)
	}
	if len(pages) != 3 || pages[0].Route != "/" || pages[0].Views != 2 || pages[0].Errors != 1 {
		t.Fatalf("pages = %+v", pages)
	}

	groups, err := reader.Errors(ctx, filter, 50)
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if len(groups) != 1 || groups[0].Count != 2 || groups[0].Sessions != 2 || groups[0].Fingerprint != strconv.FormatUint(fp, 10) ||
		groups[0].Source != "https://shop.example/assets/index-D7zvQ9LB.js:1" || len(groups[0].Pages) != 2 {
		t.Fatalf("errors = %+v", groups)
	}

	detail, found, err := reader.ErrorDetail(ctx, filter, fp)
	if err != nil || !found {
		t.Fatalf("ErrorDetail = %v, %v", found, err)
	}
	if detail.Stack != stack || len(detail.Browsers) != 1 || len(detail.Pages) != 2 || len(detail.Occurrences) != 2 ||
		detail.Occurrences[0].TraceID == "" {
		t.Fatalf("detail = %+v", detail)
	}
	if _, found, err := reader.ErrorDetail(ctx, filter, 42); err != nil || found {
		t.Fatalf("an unknown fingerprint = %v, %v", found, err)
	}

	requests, err := reader.Requests(ctx, filter, 50)
	if err != nil {
		t.Fatalf("Requests: %v", err)
	}
	if len(requests) != 1 || requests[0].Path != "/orders/{id}" || requests[0].Host != "api.shop.example" ||
		requests[0].Calls != 2 || requests[0].Failed != 1 || requests[0].SlowTrace == "" || len(requests[0].Statuses) != 2 {
		t.Fatalf("requests = %+v", requests)
	}

	sessions, err := reader.Sessions(ctx, filter, false, 50)
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if len(sessions) != 2 || sessions[0].ID != "s-2" || sessions[1].EntryPage != "/orders/{id}" || sessions[1].LastPage != "/cart" {
		t.Fatalf("sessions = %+v", sessions)
	}

	one, found, err := reader.Session(ctx, filter, "s-1")
	if err != nil || !found {
		t.Fatalf("Session = %v, %v", found, err)
	}
	if len(one.Timeline) != 6 || one.Timeline[0].Name != rum.EventPageView || one.Timeline[1].Kind != "span" ||
		one.Timeline[1].Detail != "GET https://api.shop.example/orders/1842" {
		t.Fatalf("timeline = %+v", one.Timeline)
	}

	envs, err := reader.Environments(ctx, filter)
	if err != nil {
		t.Fatalf("Environments: %v", err)
	}
	if len(envs.Browsers) != 2 || len(envs.Devices) != 1 || envs.Devices[0].Sessions != 2 {
		t.Fatalf("environments = %+v", envs)
	}

	slice := filter
	slice.Browser = "Firefox"
	if fx, err := reader.Overview(ctx, slice); err != nil || fx.Summary.PageViews != 1 || fx.Summary.Requests != 0 {
		t.Fatalf("a browser slice = %+v, %v", fx.Summary, err)
	}
}
