//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func TestQueries_RUMReadsWhatTheAgentSends(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	rum := map[string]string{"helios.rum": "true", "service.name": service}
	view := func(i int, page string, lcp string, failed bool) model.Span {
		s := serverSpanAt(service, at.Add(time.Duration(i)*time.Second), uniqueTraceID(t), byte(i), 1_500_000_000, model.StatusOK)
		s.Name = page
		s.ResourceAttributes = rum
		s.Attributes = map[string]string{
			"rum.page": page, "rum.session": "s" + string(rune('a'+i%3)), "rum.navigation": "load",
			"webvitals.lcp": lcp, "browser.name": "Chrome", "browser.mobile": "false",
		}
		if failed {
			s.StatusCode = model.StatusError
		}
		return s
	}
	spans := []model.Span{
		view(1, "/", "1200", false),
		view(2, "/", "1800", false),
		view(3, "/orders/:id", "5200", true),
	}
	errSpan := serverSpanAt(service, at, uniqueTraceID(t), 9, 0, model.StatusError)
	errSpan.Name, errSpan.Kind, errSpan.StatusMessage = "script error", model.KindInternal, "x is undefined"
	errSpan.ResourceAttributes = rum
	errSpan.Attributes = map[string]string{"rum.page": "/orders/:id", "rum.session": "sa"}
	errSpan.Events = []model.Event{{Timestamp: at, Name: "exception", Attributes: map[string]string{"exception.type": "TypeError"}}}
	spans = append(spans, errSpan)
	writeSpans(t, client, spans)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q := chstore.NewQueries(client)
	f := model.RUMFilter{Range: testRange(at), Service: service}

	apps, err := q.RUMApps(ctx, model.RUMFilter{Range: f.Range})
	if err != nil {
		t.Fatalf("RUMApps: %v", err)
	}
	found := false
	for _, a := range apps {
		if a.Service == service && a.Views == 3 && a.ErrorViews == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("apps = %+v, want %s with three views and one failed", apps, service)
	}

	o, err := q.RUMOverview(ctx, f)
	if err != nil {
		t.Fatalf("RUMOverview: %v", err)
	}
	if o.Views != 3 || len(o.Pages) != 2 || o.Vitals.LCP <= 0 || o.Vitals.LoadP75 <= 0 {
		t.Fatalf("overview = %+v", o)
	}
	if len(o.Errors) != 1 || o.Errors[0].Type != "TypeError" || o.Errors[0].Page != "/orders/:id" {
		t.Fatalf("errors = %+v", o.Errors)
	}
	if len(o.Browsers) != 1 || o.Browsers[0].Name != "Chrome" || o.Browsers[0].Mobile {
		t.Fatalf("browsers = %+v", o.Browsers)
	}
}
