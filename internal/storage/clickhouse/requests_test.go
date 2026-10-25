package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestRequestBuilders_BindEveryPlaceholder(t *testing.T) {
	statics := []model.TransactionThresholds{
		{Service: "gateway", Name: "GET /orders/{id}", SlowMs: 200, VerySlowMs: 500, StalledMs: 2000},
		{Service: "payments", Name: "POST /charge", SlowMs: 300, VerySlowMs: 900, StalledMs: 5000},
	}
	for _, f := range []model.RequestFilter{
		{Range: window},
		{Range: window, Entry: true},
		{Range: window, Environment: "production", Services: []string{"gateway", "orders"}},
		{Range: window, Services: []string{"gateway"}, Operation: "GET /"},
		{Range: window, AllowedServices: []string{"gateway"}},
		{Range: window, AllowedServices: []string{}},
		{Range: window, Thresholds: statics, Category: model.RequestSlow, Limit: 10},
	} {
		for _, step := range []time.Duration{0, time.Minute} {
			sql, args := buildRequestBucketsQuery("helios", f, f.Range, step)
			assertBindable(t, sql, args)
		}
		sql, args := buildRequestProblemsQuery("helios", f)
		assertBindable(t, sql, args)
		for _, category := range model.RequestCategories {
			f.Category = category
			sql, args := buildRequestListQuery("helios", f)
			assertBindable(t, sql, args)
		}
	}
}

func TestBuildGradedRequests_ReadsEntrySpansOnly(t *testing.T) {
	sql, _ := buildGradedRequests("helios", model.RequestFilter{Range: window}, window)
	// A client span is the caller's view of somebody else's request; counting
	// it here would count every hop twice.
	if !strings.Contains(sql, "s.span_kind IN ('server', 'consumer')") {
		t.Errorf("requests are not restricted to server and consumer spans:\n%s", sql)
	}
	if strings.Contains(sql, "empty(s.parent_span_id)") {
		t.Errorf("a tier's requests were limited to trace roots without Entry:\n%s", sql)
	}

	entry, _ := buildGradedRequests("helios", model.RequestFilter{Range: window, Entry: true}, window)
	if !strings.Contains(entry, "empty(s.parent_span_id)") {
		t.Errorf("Entry did not restrict to trace roots:\n%s", entry)
	}
}

func TestBuildGradedRequests_A5xxAnErrorRuleClearedIsNotAFailure(t *testing.T) {
	sql, _ := buildGradedRequests("helios", model.RequestFilter{Range: window}, window)
	// The status is what the collector rewrites; the HTTP code it cannot. A
	// 5xx a rule took out of the errors carries the rule's mark instead.
	if !strings.Contains(sql, "mapContains(s.span_attrs, '"+model.ErrorRuleAttribute+"') AS cleared") ||
		!strings.Contains(sql, "s.http_status_code >= 500 AND NOT cleared") {
		t.Errorf("a 5xx counts as failed whatever the error rules say:\n%s", sql)
	}
}

func TestBuildGradedRequests_GradesAgainstTheWeekBefore(t *testing.T) {
	sql, args := buildGradedRequests("helios", model.RequestFilter{Range: window}, window)
	if !strings.Contains(sql, "service_ops_1m") {
		t.Fatalf("the baseline is not read from the operation rollup:\n%s", sql)
	}
	// The first two arguments bound are the baseline's window, and it ends
	// where the graded window starts.
	from, ok1 := args[0].(time.Time)
	to, ok2 := args[1].(time.Time)
	if !ok1 || !ok2 {
		t.Fatalf("baseline window not bound first: %v", args[:2])
	}
	if !to.Equal(window.From) || !from.Equal(window.From.Add(-requestBaselineWindow)) {
		t.Errorf("baseline window = %s..%s, want the week ending at %s", from, to, window.From)
	}
}

func TestBuildGradedRequests_StaticThresholdsWin(t *testing.T) {
	statics := []model.TransactionThresholds{{Service: "gateway", Name: "GET /x", SlowMs: 200, VerySlowMs: 500, StalledMs: 2000}}
	sql, args := buildGradedRequests("helios", model.RequestFilter{Range: window, Thresholds: statics}, window)
	if strings.Count(sql, "transform(") != 3 {
		t.Errorf("want one lookup per threshold, got:\n%s", sql)
	}
	if !strings.Contains(sql, "200000000") || !strings.Contains(sql, "2000000000") {
		t.Errorf("static thresholds not written in nanoseconds:\n%s", sql)
	}
	if args[0] != "gateway|GET /x" {
		t.Errorf("first bound arg = %v, want the static key", args[0])
	}
}

func TestRequestCategoryPredicate_CoversEveryCategory(t *testing.T) {
	for _, category := range model.RequestCategories {
		if got := requestCategoryPredicate(category); got == "1 = 1" {
			t.Errorf("category %q is not filtered", category)
		}
	}
}

func TestBuildRequestListQuery_CollectsAndFiltersByAttribute(t *testing.T) {
	sql, args := buildRequestListQuery("helios", model.RequestFilter{
		Range:      window,
		Collect:    []string{"user.id", "tenant"},
		Attributes: map[string]string{"tenant": "acme"},
	})
	// Keys are bound, never written into the text: they come from settings.
	if strings.Contains(sql, "'tenant'") || strings.Contains(sql, "'user.id'") {
		t.Errorf("an attribute key reached the SQL text:\n%s", sql)
	}
	if !strings.Contains(sql, "s.span_attrs[?] = ?") {
		t.Errorf("attribute filter missing:\n%s", sql)
	}
	if !strings.Contains(sql, "mapFilter((k, v) -> has(?, k), s.span_attrs) AS collected") {
		t.Errorf("collected values not projected:\n%s", sql)
	}
	var keys, pair bool
	for i, a := range args {
		if l, ok := a.([]string); ok && len(l) == 2 && l[0] == "user.id" {
			keys = true
		}
		if a == "tenant" && i+1 < len(args) && args[i+1] == "acme" {
			pair = true
		}
	}
	if !keys || !pair {
		t.Errorf("args = %v", args)
	}
}

func TestBuildRequestListQuery_OrdersByWhatTheCategoryIsAbout(t *testing.T) {
	slow, _ := buildRequestListQuery("helios", model.RequestFilter{Range: window, Category: model.RequestVerySlow})
	if !strings.Contains(slow, "ORDER BY duration DESC") {
		t.Errorf("slow requests are not longest first:\n%s", slow)
	}
	errs, _ := buildRequestListQuery("helios", model.RequestFilter{Range: window, Category: model.RequestHTTP5xx})
	if !strings.Contains(errs, "ORDER BY ts DESC") {
		t.Errorf("failed requests are not newest first:\n%s", errs)
	}
	if !strings.Contains(errs, "LIMIT 50") {
		t.Errorf("default limit not applied:\n%s", errs)
	}
}
