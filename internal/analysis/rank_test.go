package analysis

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestRankPutsTheValueThatCoversTheSelectionFirst(t *testing.T) {
	// tenant=acme is 80% of the slow requests and 4% of the fast ones: the
	// sentence an operator is trying to write. build=canary has a bigger lift
	// and explains three requests.
	selection := []Count{
		{Key: "tenant", Value: "acme", Count: 800},
		{Key: "build", Value: "canary", Count: 3},
		{Key: "http.method", Value: "GET", Count: 900},
	}
	baseline := []Count{
		{Key: "tenant", Value: "acme", Count: 400},
		{Key: "http.method", Value: "GET", Count: 9000},
	}

	got := Rank(selection, baseline, 1000, 10000, 0, 0)
	if len(got) == 0 {
		t.Fatal("no rows ranked")
	}
	if got[0].Key != "tenant" || got[0].Value != "acme" {
		t.Fatalf("first row = %s=%s, want tenant=acme", got[0].Key, got[0].Value)
	}
	if got[0].SelectionShare != 0.8 {
		t.Errorf("selection share = %v, want 0.8", got[0].SelectionShare)
	}
	if got[0].BaselineShare != 0.04 {
		t.Errorf("baseline share = %v, want 0.04", got[0].BaselineShare)
	}
	if got[0].Lift < 19 || got[0].Lift > 21 {
		t.Errorf("lift = %v, want about 20", got[0].Lift)
	}
	if !strings.Contains(got[0].Summary, "tenant=acme") {
		t.Errorf("summary = %q, want it to name the value", got[0].Summary)
	}

	// http.method=GET is the background: present in both, explains nothing.
	for _, row := range got {
		if row.Key == "http.method" && row.Score > got[0].Score {
			t.Errorf("the background attribute outranked the explanation: %+v", row)
		}
	}
}

// A value absent from the baseline has infinite lift on the arithmetic. The
// response is JSON, and an infinity is both unencodable and a lie about how
// much three requests prove.
func TestRankKeepsLiftFiniteForUnseenValues(t *testing.T) {
	got := Rank(
		[]Count{{Key: "pod", Value: "worker-7", Count: 50}},
		nil, 100, 5000, 0, 0,
	)
	if len(got) != 1 {
		t.Fatalf("rows = %d, want 1", len(got))
	}
	if math.IsInf(got[0].Lift, 0) || math.IsNaN(got[0].Lift) {
		t.Fatalf("lift = %v, want a finite number", got[0].Lift)
	}
	if got[0].BaselineCount != 0 {
		t.Errorf("baseline count = %d, want 0", got[0].BaselineCount)
	}
}

// A value that is no more common in the selection than in the baseline is not
// an explanation, and returning it buries the ones that are.
func TestRankDropsUnenrichedValues(t *testing.T) {
	got := Rank(
		[]Count{{Key: "region", Value: "eu", Count: 100}},
		[]Count{{Key: "region", Value: "eu", Count: 1000}},
		1000, 10000, 0, 0,
	)
	if len(got) != 0 {
		t.Fatalf("rows = %+v, want none", got)
	}
}

func TestRankCapsValuesPerKeyAndTotalRows(t *testing.T) {
	var selection []Count
	for i := range 40 {
		selection = append(selection, Count{Key: "url", Value: string(rune('a'+i%26)) + string(rune('a'+i/26)), Count: uint64(100 - i)})
	}
	selection = append(selection, Count{Key: "tenant", Value: "acme", Count: 500})

	got := Rank(selection, nil, 5000, 5000, 3, 0)

	var urls int
	for _, row := range got {
		if row.Key == "url" {
			urls++
		}
	}
	if urls != 3 {
		t.Errorf("url rows = %d, want the per-key cap of 3", urls)
	}

	if limited := Rank(selection, nil, 5000, 5000, 3, 2); len(limited) != 2 {
		t.Errorf("rows = %d, want the limit of 2", len(limited))
	}
}

// Ranking must not depend on map iteration order: the same input twice must
// produce the same table, or a refresh reshuffles the rows under the reader.
func TestRankIsDeterministic(t *testing.T) {
	selection := []Count{
		{Key: "a", Value: "1", Count: 100},
		{Key: "b", Value: "2", Count: 100},
		{Key: "c", Value: "3", Count: 100},
	}
	first := Rank(selection, nil, 1000, 1000, 0, 0)
	for range 5 {
		again := Rank(selection, nil, 1000, 1000, 0, 0)
		for i := range first {
			if first[i].Key != again[i].Key {
				t.Fatalf("row %d moved: %s then %s", i, first[i].Key, again[i].Key)
			}
		}
	}
}

func TestRankHandlesEmptyPopulations(t *testing.T) {
	if got := Rank(nil, nil, 0, 0, 0, 0); len(got) != 0 {
		t.Fatalf("rows = %+v, want none", got)
	}
	// A selection with rows but a zero total is a bug upstream, not a divide
	// by zero here.
	if got := Rank([]Count{{Key: "a", Value: "1", Count: 5}}, nil, 0, 100, 0, 0); len(got) != 0 {
		t.Fatalf("rows = %+v, want none", got)
	}
}

func TestBucketBoundsAreTwoPerDecade(t *testing.T) {
	// Bucket index 18 is 10^9 ns — one second — and the next band ends a
	// decade later two buckets on.
	low, high := BucketBounds(18)
	if low != 1_000_000_000 {
		t.Errorf("low = %d, want 1e9", low)
	}
	if high <= low || high >= 10_000_000_000 {
		t.Errorf("high = %d, want between 1e9 and 1e10", high)
	}

	nextLow, _ := BucketBounds(20)
	if nextLow != 10_000_000_000 {
		t.Errorf("bucket 20 starts at %d, want 1e10", nextLow)
	}

	// The bounds must be exactly what the SQL bucket expression produces, or
	// a cell would be labelled with a band it does not hold.
	for _, ns := range []int64{1, 999, 1_500_000, 3_200_000_000} {
		b := BucketOf(ns)
		low, high := BucketBounds(b)
		if ns < low || ns >= high {
			t.Errorf("%d ns fell in bucket %d = [%d, %d)", ns, b, low, high)
		}
	}
}

func TestHeatmapStepKeepsTheColumnCountWorkable(t *testing.T) {
	hour := model.TimeRange{
		From: time.Date(2026, 9, 6, 11, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC),
	}

	step := HeatmapStep(hour, 0)
	columns := int(hour.To.Sub(hour.From) / step)
	if columns < 20 || columns > 200 {
		t.Errorf("an hour became %d columns of %s", columns, step)
	}

	// A caller's own step is honoured, but not one that would draw a hundred
	// thousand columns.
	if got := HeatmapStep(hour, 5*time.Minute); got != 5*time.Minute {
		t.Errorf("step = %s, want the requested 5m", got)
	}
	if got := HeatmapStep(hour, time.Millisecond); got < time.Second {
		t.Errorf("step = %s, want it floored to something drawable", got)
	}
}
