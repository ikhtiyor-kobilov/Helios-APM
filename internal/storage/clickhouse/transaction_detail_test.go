package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func detailFilter() model.TransactionDetailFilter {
	return model.TransactionDetailFilter{
		Range:       window,
		Service:     "checkout",
		Name:        "POST /checkout/{id}",
		Environment: "production",
	}
}

func TestTransactionSample_IsNamedTheWayTheRollupNames(t *testing.T) {
	sql, args := transactionSampleSQL("helios", detailFilter())
	assertBindable(t, sql, args)

	// The name the caller passed came out of the rollup, which stores the
	// normalized form. Matching it against the raw root operation would match
	// nothing for every transaction that has an id in its path — which is
	// every transaction this normalization exists for.
	if !strings.Contains(sql, "splitByChar('/'") {
		t.Errorf("the sample matches a raw name:\n%s", sql)
	}
	if !strings.Contains(sql, "LIMIT 200") {
		t.Errorf("the sample is not bounded by default:\n%s", sql)
	}
	// Newest first: a sample from the start of the window would describe the
	// hour before the incident somebody opened this to look at.
	if !strings.Contains(sql, "ORDER BY started DESC") {
		t.Errorf("the sample is not the most recent traces:\n%s", sql)
	}
}

func TestTransactionSample_IsAlwaysBounded(t *testing.T) {
	f := detailFilter()
	f.Sample = 1_000_000
	sql, _ := transactionSampleSQL("helios", f)
	if !strings.Contains(sql, "LIMIT 2000") {
		t.Errorf("an absurd sample is not clamped:\n%s", sql)
	}
}

func TestBuildTransactionHotspotsQuery_SubtractsTheChildren(t *testing.T) {
	sql, args := buildTransactionHotspotsQuery("helios", detailFilter())
	assertBindable(t, sql, args)

	// Inclusive time ranks the entry point first every time, because a
	// checkout's root span is by definition as slow as the checkout. It is a
	// true answer nobody needed a query for.
	if !strings.Contains(sql, "toInt64(s.duration_ns) - toInt64(c.child_ns)") {
		t.Errorf("the breakdown is inclusive rather than exclusive:\n%s", sql)
	}
	// Concurrent children can sum past their parent. Unclamped, the subtraction
	// wraps a uint64 into a number larger than the window.
	if !strings.Contains(sql, "greatest(") {
		t.Errorf("a negative self time is not clamped:\n%s", sql)
	}
	if !strings.Contains(sql, "c.parent_span_id = s.span_id") {
		t.Errorf("children are not joined to their parent:\n%s", sql)
	}
}

func TestBuildTransactionHotspotsQuery_WidensTheSpanScanEitherSide(t *testing.T) {
	sql, args := buildTransactionHotspotsQuery("helios", detailFilter())
	assertBindable(t, sql, args)

	// Traces are sampled by when they started. Their spans finish later, and
	// the slowest span of the slowest trace is exactly the one that finishes
	// after the window does.
	var widened bool
	for _, arg := range args {
		if at, ok := arg.(time.Time); ok && at.After(window.To) {
			widened = true
		}
	}
	if !widened {
		t.Errorf("the span scan ends with the window, so it loses the spans worth reading:\n%s", sql)
	}
}

func TestBuildTransactionSnapshotsQuery_AsksTwoDifferentQuestions(t *testing.T) {
	failed, args := buildTransactionSnapshotsQuery("helios", detailFilter(), model.SnapshotFailed)
	assertBindable(t, failed, args)
	slowest, args := buildTransactionSnapshotsQuery("helios", detailFilter(), model.SnapshotSlowest)
	assertBindable(t, slowest, args)

	// "Show me one that broke" is answered by the most recent failure, not by
	// the slowest one — the slowest failure is the least representative trace
	// of either question.
	if !strings.Contains(failed, "sum(error_count) > 0") || !strings.Contains(failed, "ORDER BY started DESC") {
		t.Errorf("the failed snapshots are not the recent failures:\n%s", failed)
	}
	if !strings.Contains(slowest, "ORDER BY duration_ns DESC") || strings.Contains(slowest, "error_count > 0") {
		t.Errorf("the slow snapshots are not the slow traces:\n%s", slowest)
	}
}

func TestScaleHotspots_SharesAreOfTheTimeAccountedFor(t *testing.T) {
	hotspots := []model.TransactionHotspot{
		{Service: "payment", Operation: "POST /charge", Calls: 200, SelfNs: 600},
		{Service: "checkout", Operation: "POST /checkout", Calls: 100, SelfNs: 400},
	}
	scaleHotspots(hotspots, 100)

	if hotspots[0].Share != 0.6 || hotspots[1].Share != 0.4 {
		t.Errorf("shares = %v / %v, want 0.6 / 0.4", hotspots[0].Share, hotspots[1].Share)
	}
	// Two calls per transaction is how a loop shows up, and no total says it.
	if hotspots[0].PerTransaction != 2 {
		t.Errorf("per transaction = %v, want 2", hotspots[0].PerTransaction)
	}
	if hotspots[0].AvgNs != 6 {
		t.Errorf("average = %d, want 6ns per transaction", hotspots[0].AvgNs)
	}
}

func TestScaleHotspots_AnEmptySampleDividesByNothing(t *testing.T) {
	hotspots := []model.TransactionHotspot{{SelfNs: 10, Calls: 1}}
	scaleHotspots(hotspots, 0)
	if hotspots[0].PerTransaction != 0 || hotspots[0].AvgNs != 0 {
		t.Errorf("a sample of nothing produced per-transaction numbers: %+v", hotspots[0])
	}
}
