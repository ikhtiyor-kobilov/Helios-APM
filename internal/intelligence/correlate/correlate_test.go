package correlate_test

import (
	"math"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/intelligence/correlate"
	"github.com/helios-io/helios/internal/model"
)

var start = time.Date(2026, 9, 2, 14, 0, 0, 0, time.UTC)

// seriesAt builds a series whose first bucket is offset minutes after start and
// whose buckets are one minute apart. A NaN value means the bucket is missing,
// which is what a minute with no traffic looks like.
func seriesAt(offset int, values ...float64) model.Series {
	s := model.Series{Metric: model.MetricLatencyP99, StepSeconds: 60}
	for i, v := range values {
		if math.IsNaN(v) {
			continue
		}
		s.Points = append(s.Points, model.SeriesPoint{
			Timestamp: start.Add(time.Duration(offset+i) * time.Minute),
			Value:     v,
		})
	}
	return s
}

func TestPearson(t *testing.T) {
	cases := []struct {
		name string
		x, y []float64
		want float64
	}{
		{"identical", []float64{1, 2, 3, 4, 5, 6}, []float64{1, 2, 3, 4, 5, 6}, 1},
		{"scaled", []float64{1, 2, 3, 4, 5, 6}, []float64{10, 20, 30, 40, 50, 60}, 1},
		{"inverted", []float64{1, 2, 3, 4, 5, 6}, []float64{6, 5, 4, 3, 2, 1}, -1},
		{"flat y", []float64{1, 2, 3, 4, 5, 6}, []float64{7, 7, 7, 7, 7, 7}, 0},
		{"too few points", []float64{1, 2, 3}, []float64{1, 2, 3}, 0},
		{"length mismatch", []float64{1, 2, 3, 4, 5, 6}, []float64{1, 2, 3, 4, 5}, 0},
		{"empty", nil, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := correlate.Pearson(c.x, c.y); math.Abs(got-c.want) > 1e-9 {
				t.Errorf("Pearson = %v, want %v", got, c.want)
			}
		})
	}
}

func TestPearson_StaysInRange(t *testing.T) {
	// A score multiplies r by a weight, so a value a hair outside [-1, 1] from
	// floating-point rounding would leak into the total.
	x := []float64{1e9, 2e9, 3e9, 4e9, 5e9, 6e9, 7e9}
	if got := correlate.Pearson(x, x); got > 1 {
		t.Errorf("Pearson of a series with itself = %.20f, want at most 1", got)
	}
}

func TestAlign_KeepsOnlyTheBucketsBothSeriesHave(t *testing.T) {
	// The candidate went quiet for two minutes in the middle. Those buckets
	// are not zeroes; they are minutes nobody measured.
	a := seriesAt(0, 1, 2, 3, 4, 5, 6, 7, 8)
	b := seriesAt(0, 10, 20, math.NaN(), math.NaN(), 50, 60, 70, 80)

	x, y := correlate.Align(a, b)
	if len(x) != 6 || len(y) != 6 {
		t.Fatalf("aligned %d and %d points, want 6 each", len(x), len(y))
	}
	wantX := []float64{1, 2, 5, 6, 7, 8}
	for i := range wantX {
		if x[i] != wantX[i] || y[i] != wantX[i]*10 {
			t.Fatalf("pair %d = (%v, %v), want (%v, %v)", i, x[i], y[i], wantX[i], wantX[i]*10)
		}
	}
}

func TestAlign_HandlesSeriesThatStartAtDifferentTimes(t *testing.T) {
	// A service deployed halfway through the window has a shorter series, and
	// pairing by position rather than by time would compare 14:05 with 14:00.
	a := seriesAt(0, 1, 2, 3, 4, 5, 6, 7, 8)
	b := seriesAt(4, 50, 60, 70, 80)

	x, y := correlate.Align(a, b)
	if len(x) != 4 {
		t.Fatalf("aligned %d points, want 4", len(x))
	}
	if x[0] != 5 || y[0] != 50 {
		t.Errorf("first pair = (%v, %v), want (5, 50)", x[0], y[0])
	}
}

func TestAlign_OnAnEmptySeries(t *testing.T) {
	x, y := correlate.Align(seriesAt(0, 1, 2, 3), model.Series{})
	if len(x) != 0 || len(y) != 0 {
		t.Errorf("aligned %d and %d points against an empty series, want none", len(x), len(y))
	}
}

func TestSeries_ReportsHowMuchDataTheAnswerRestsOn(t *testing.T) {
	a := seriesAt(0, 1, 2, 3, 4, 5, 6, 7, 8)
	b := seriesAt(0, 2, 4, 6, 8, 10, 12, 14, 16)

	r, pairs := correlate.Series(a, b)
	if math.Abs(r-1) > 1e-9 {
		t.Errorf("r = %v, want 1", r)
	}
	if pairs != 8 {
		t.Errorf("pairs = %d, want 8", pairs)
	}
}
