package clickhouse

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func seriesFilter() model.TransactionSeriesFilter {
	return model.TransactionSeriesFilter{
		Range: window, Service: "checkout", Name: "POST /checkout/{id}",
		Environment: "production", Step: 5 * time.Minute,
	}
}

func TestBuildTransactionSeriesQuery_ReadsOneTransactionFromTheRollup(t *testing.T) {
	sql, args := buildTransactionSeriesQuery("helios", seriesFilter())
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "FROM helios.transactions_1m") {
		t.Errorf("the series is not read from the rollup:\n%s", sql)
	}
	// Both halves of the name: two services can each have a GET /health.
	if !strings.Contains(sql, "service = ?") || !strings.Contains(sql, "name = ?") {
		t.Errorf("the series is not narrowed to one transaction:\n%s", sql)
	}
	// The ladder is what grades each bucket; without it there is no scorecard.
	if !strings.Contains(sql, "sumForEachMerge(fast)") {
		t.Errorf("the series does not read the ladder:\n%s", sql)
	}
	if args[0] != int64(300) || args[1] != int64(300) {
		t.Errorf("step args = %v, want 300s", args[:2])
	}
}

func TestGradeTransactionPoints_UsesOneBaselineForEveryBucket(t *testing.T) {
	// Ten calls per bucket, baseline 50ms: slow is past 150ms, very slow past
	// 250ms, stalled past 500ms. Ladder counts are cumulative successes.
	ladder := func(underSlow, underVerySlow, underStalled uint64) []uint64 {
		counts := make([]uint64, 19)
		for i, rung := range []int{5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000} {
			switch {
			case rung >= 500:
				counts[i] = underStalled
			case rung >= 250:
				counts[i] = underVerySlow
			case rung >= 150:
				counts[i] = underSlow
			}
		}
		return counts
	}
	points := []model.TransactionPoint{
		{RED: model.RED{Calls: 10}},
		{RED: model.RED{Calls: 10, Errors: 2}},
	}
	ladders := [][]uint64{ladder(10, 10, 10), ladder(4, 6, 7)}

	gradeTransactionPoints(points, ladders, 50_000_000, false, nil)

	if points[0].Normal != 10 || points[0].Slow+points[0].VerySlow+points[0].Stalled != 0 {
		t.Errorf("a quiet bucket = %+v", points[0])
	}
	got := points[1]
	if got.Failed != 2 || got.Normal != 4 || got.Slow != 2 || got.VerySlow != 1 || got.Stalled != 1 {
		t.Errorf("a bad bucket = normal %d slow %d very %d stalled %d failed %d",
			got.Normal, got.Slow, got.VerySlow, got.Stalled, got.Failed)
	}
}

func TestBuildTransactionsQuery_NarrowsToOneName(t *testing.T) {
	sql, args := buildTransactionsQuery("helios", model.TransactionFilter{
		Range: window, Service: "checkout", Name: "POST /checkout",
	})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "name = ?") {
		t.Errorf("the name is not a predicate:\n%s", sql)
	}
}

func TestBuildTransactionFlowQuery_DrawsServiceAndBackendHops(t *testing.T) {
	sql, args := buildTransactionFlowQuery("helios", detailFilter())
	assertBindable(t, sql, args)

	// A hop between services is a span whose parent is in another service.
	if !strings.Contains(sql, "p.span_id = c.parent_span_id") ||
		!strings.Contains(sql, "c.service_name != p.service_name") {
		t.Errorf("service hops are not read from parent and child:\n%s", sql)
	}
	// A backend is named the way the Backends page names it, or a hop on this
	// map and a row there are two different things.
	if !strings.Contains(sql, peerNameExpr) {
		t.Errorf("backends are not named by peerNameExpr:\n%s", sql)
	}
	if !strings.Contains(sql, "trace_id IN (SELECT trace_id FROM sample)") {
		t.Errorf("the flow is not bounded by the sample:\n%s", sql)
	}
	if !strings.Contains(sql, "LIMIT 60") {
		t.Errorf("the flow is not bounded:\n%s", sql)
	}
}

func TestScaleEdge(t *testing.T) {
	edge := model.TransactionEdge{Calls: 400}
	scaleEdge(&edge, 800_000_000, 10)
	if edge.AvgNs != 2_000_000 || edge.PerTransaction != 40 {
		t.Errorf("edge = %+v, want 2ms per call and 40 per transaction", edge)
	}
	empty := model.TransactionEdge{}
	scaleEdge(&empty, 0, 0)
	if empty.AvgNs != 0 || empty.PerTransaction != 0 {
		t.Errorf("an empty edge divided by zero: %+v", empty)
	}
}

func TestBuildTransactionErrorsQuery_IsTheSampleNotTheWindow(t *testing.T) {
	sql, args := buildTransactionErrorsQuery("helios", detailFilter())
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "status_code = 'error'") ||
		!strings.Contains(sql, "trace_id IN (SELECT trace_id FROM sample)") {
		t.Errorf("errors are not the sample's failures:\n%s", sql)
	}
	// The same columns as the window-wide list, so one scanner reads both.
	if !strings.Contains(sql, errorClassColumns(detailFilter().Range)) {
		t.Errorf("the select list differs from the error list's:\n%s", sql)
	}
}

// A failure in `POST /checkout/8412` and the same failure in `/8413` are one
// kind of failure, and a hotspot is one place whatever the order id was.
func TestOperationsAreNamedTheWayTransactionsAre(t *testing.T) {
	normalized := fmt.Sprintf(transactionNameExpr, "toString(span_name)")
	if !strings.Contains(errorClassColumns(model.TimeRange{}), normalized+" AS operation") {
		t.Errorf("error classes group by the raw span name:\n%s", errorClassColumns(model.TimeRange{}))
	}
	sql, args := buildTransactionHotspotsQuery("helios", detailFilter())
	assertBindable(t, sql, args)
	if !strings.Contains(sql, fmt.Sprintf(transactionNameExpr, "toString(s.span_name)")+" AS operation") {
		t.Errorf("hotspots group by the raw span name:\n%s", sql)
	}
}
