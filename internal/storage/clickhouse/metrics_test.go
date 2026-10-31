package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestRateOf_DropsTheFirstBucketAndCounterResets(t *testing.T) {
	base := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	step := time.Minute

	points := []model.MetricSample{
		{Timestamp: base, Value: 100},
		{Timestamp: base.Add(step), Value: 160},     // +60 over 60s -> 1/s
		{Timestamp: base.Add(2 * step), Value: 10},  // restart: dropped
		{Timestamp: base.Add(3 * step), Value: 130}, // +120 over 60s -> 2/s
	}

	rates := rateOf(points)

	if len(rates) != 2 {
		t.Fatalf("got %d rates, want 2 (the first bucket and the reset are dropped): %+v", len(rates), rates)
	}
	if rates[0].Value != 1 {
		t.Errorf("first rate = %v, want 1/s", rates[0].Value)
	}
	if rates[1].Value != 2 {
		t.Errorf("second rate = %v, want 2/s", rates[1].Value)
	}
}

func TestRateOf_AGapIsSpreadOverItsLength(t *testing.T) {
	// A Node process's event loop is idle about one second every second. With
	// fifteen buckets missing between two reports, the counter's growth over
	// those fifteen minutes is one second per second, not fifteen.
	base := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	step := time.Minute

	points := []model.MetricSample{
		{Timestamp: base, Value: 1000},
		{Timestamp: base.Add(step), Value: 1060},
		{Timestamp: base.Add(16 * step), Value: 1960},
	}

	rates := rateOf(points)

	if len(rates) != 2 {
		t.Fatalf("got %d rates, want 2: %+v", len(rates), rates)
	}
	for _, r := range rates {
		if r.Value != 1 {
			t.Errorf("rate at %s = %v/s, want 1/s", r.Timestamp.Format(time.TimeOnly), r.Value)
		}
	}
}

func TestRateOf_OneBucketHasNoRate(t *testing.T) {
	// Reporting a lone cumulative sample as its own rate would draw the
	// counter's whole lifetime as a spike.
	rates := rateOf([]model.MetricSample{{Value: 500}})
	if len(rates) != 0 {
		t.Errorf("got %d rates from one point, want none", len(rates))
	}
}

func TestBuildMetricQuery_OrdersBySeriesThenBucket(t *testing.T) {
	// Every row of one line must be contiguous, or the series cap would have
	// to read the whole result before it could stop.
	mq := model.MetricQuery{
		Name:    "system.cpu.utilization",
		Range:   testRange(),
		GroupBy: []string{"host.name", "cpu"},
	}

	sql, _ := buildMetricQuery("`helios`", mq, time.Minute, false, false)

	if !strings.Contains(sql, "ORDER BY g0, g1, bucket") {
		t.Errorf("wrong ordering:\n%s", sql)
	}
	if !strings.Contains(sql, "attrs['host.name'] AS g0") {
		t.Errorf("group key not projected:\n%s", sql)
	}
}

func TestBuildMetricQuery_NarrowsToOneInstance(t *testing.T) {
	// The instance is a column, not an attribute: attrs['service.instance.id']
	// is empty on every row and would chart nothing.
	mq := model.MetricQuery{Name: "jvm.thread.count", Range: testRange(), Instance: "orders-7f9"}

	sql, args := buildMetricQuery("`helios`", mq, time.Minute, false, false)

	if !strings.Contains(sql, "service_instance_id = ?") {
		t.Errorf("instance not filtered:\n%s", sql)
	}
	found := false
	for _, a := range args {
		found = found || a == "orders-7f9"
	}
	if !found {
		t.Errorf("instance not bound: %v", args)
	}
}

func TestBuildMetricQuery_HistogramReadsBucketsNotValues(t *testing.T) {
	mq := model.MetricQuery{Name: "http.server.duration", Range: testRange()}

	sql, _ := buildMetricQuery("`helios`", mq, time.Minute, false, true)

	if !strings.Contains(sql, "sumForEach(bucket_counts)") {
		t.Errorf("histogram did not merge buckets:\n%s", sql)
	}
	if strings.Contains(sql, "avg(value)") {
		t.Errorf("histogram averaged the value column, which is zero for it:\n%s", sql)
	}
	if !strings.Contains(sql, "sum(hist_sum)") {
		t.Errorf("histogram mean has no sum to divide:\n%s", sql)
	}
}

func TestBuildMetricQuery_CumulativeCounterTakesTheHighWaterMark(t *testing.T) {
	mq := model.MetricQuery{Name: "http.server.requests", Range: testRange(), Aggregation: model.AggAvg}

	sql, _ := buildMetricQuery("`helios`", mq, time.Minute, true, false)

	if !strings.Contains(sql, "max(value) AS value") {
		t.Errorf("a rate must difference the bucket maximum, not the average:\n%s", sql)
	}
}

func TestAttributeKey_RefusesWhatWouldReachTheSQL(t *testing.T) {
	// The key is interpolated, not bound, so this pattern is the only guard.
	for _, key := range []string{"host.name", "cpu", "k8s.pod/name", "disk-io"} {
		if !attributeKey.MatchString(key) {
			t.Errorf("%q is a real attribute key and was refused", key)
		}
	}
	for _, key := range []string{"", "a'b", "a] OR 1=1 --", "1cpu", "a\"b", strings.Repeat("x", 200)} {
		if attributeKey.MatchString(key) {
			t.Errorf("%q was accepted as an attribute key", key)
		}
	}
}

func TestLabelKey_DistinguishesSeries(t *testing.T) {
	groupBy := []string{"a", "b"}
	one := labelKey(groupBy, map[string]string{"a": "x", "b": "yz"})
	two := labelKey(groupBy, map[string]string{"a": "xy", "b": "z"})
	if one == two {
		t.Errorf("two label sets collapsed into one key: %q", one)
	}
}

func TestAggregateFunc_UnknownFallsBackToAverage(t *testing.T) {
	if got := aggregateFunc(model.MetricAggregation("nonsense")); got != "avg" {
		t.Errorf("aggregateFunc(unknown) = %q, want avg", got)
	}
	if got := aggregateFunc(model.AggMax); got != "max" {
		t.Errorf("aggregateFunc(max) = %q", got)
	}
}
