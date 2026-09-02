package changepoint_test

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/intelligence/changepoint"
	"github.com/helios-io/helios/internal/model"
)

// noisy builds a series that sits at base and then, from at, sits at base+step.
// A step of zero is pure noise.
func noisy(n, at int, base, step, sigma float64, seed int64) []float64 {
	rng := rand.New(rand.NewSource(seed))
	out := make([]float64, n)
	for i := range out {
		out[i] = base + rng.NormFloat64()*sigma
		if i >= at {
			out[i] += step
		}
	}
	return out
}

func TestDetect_FindsWhereAStepBegan(t *testing.T) {
	// A deploy at 14:22 raises p99 from 40ms to 300ms. What matters is not
	// that the series is high now — a threshold knows that — but the second it
	// started, because that is what a deploy time is compared against.
	const at = 60
	values := noisy(120, at, 40, 260, 4, 21)

	changes := changepoint.Detect(values, changepoint.Options{})
	if len(changes) == 0 {
		t.Fatal("Detect found no change in a 65-sigma step")
	}

	c := changes[0]
	if c.Index < at-2 || c.Index > at+2 {
		t.Errorf("change at index %d, want the onset near %d", c.Index, at)
	}
	if c.Direction != 1 {
		t.Errorf("Direction = %d, want +1 for a rise", c.Direction)
	}
	if math.Abs(c.Before-40) > 5 || math.Abs(c.After-300) > 15 {
		t.Errorf("regimes %.1f -> %.1f, want ~40 -> ~300", c.Before, c.After)
	}
	if c.Magnitude < 5 {
		t.Errorf("Magnitude = %.1f sigma, want a large shift", c.Magnitude)
	}
}

func TestDetect_ReportsTheDirectionOfAFall(t *testing.T) {
	// Throughput collapsing is a regime shift too, and RCA has to be able to
	// ask about a service that stopped being called.
	values := noisy(120, 60, 500, -300, 10, 5)

	changes := changepoint.Detect(values, changepoint.Options{})
	if len(changes) == 0 {
		t.Fatal("Detect found no change in a collapse")
	}
	if changes[0].Direction != -1 {
		t.Errorf("Direction = %d, want -1 for a fall", changes[0].Direction)
	}
	if changes[0].Magnitude >= 0 {
		t.Errorf("Magnitude = %.1f, want it negative for a fall", changes[0].Magnitude)
	}
}

func TestDetect_IgnoresNoise(t *testing.T) {
	// The whole value of change-point detection is that it does not fire on a
	// series that is merely jittery; a detector that does is a pager that
	// nobody reads.
	for seed := int64(1); seed <= 20; seed++ {
		values := noisy(180, 180, 100, 0, 6, seed)
		if got := changepoint.Detect(values, changepoint.Options{}); len(got) != 0 {
			t.Errorf("seed %d: found %d changes in pure noise, first %+v", seed, len(got), got[0])
		}
	}
}

func TestDetect_IgnoresAFlatSeries(t *testing.T) {
	// Zero variance is the common case for a low-traffic operation, and a
	// standardisation that divides by it would produce infinities.
	flat := make([]float64, 60)
	for i := range flat {
		flat[i] = 12
	}
	if got := changepoint.Detect(flat, changepoint.Options{}); len(got) != 0 {
		t.Errorf("found %d changes in a constant series", len(got))
	}
}

func TestDetect_FindsAStepOutOfAFlatSeries(t *testing.T) {
	// A series that was perfectly flat and then jumps is a real shift, and the
	// floor that protects against dividing by zero must not swallow it.
	values := make([]float64, 90)
	for i := range values {
		values[i] = 12
		if i >= 45 {
			values[i] = 120
		}
	}
	changes := changepoint.Detect(values, changepoint.Options{})
	if len(changes) != 1 {
		t.Fatalf("found %d changes, want 1", len(changes))
	}
	if changes[0].Index < 43 || changes[0].Index > 47 {
		t.Errorf("change at index %d, want ~45", changes[0].Index)
	}
}

func TestDetect_FindsBothRegimeShifts(t *testing.T) {
	// An incident and its mitigation are two shifts. Stopping at the first
	// would report the outage and miss that it ended.
	values := make([]float64, 180)
	rng := rand.New(rand.NewSource(9))
	for i := range values {
		values[i] = 100 + rng.NormFloat64()*5
		if i >= 60 && i < 120 {
			values[i] += 200
		}
	}

	changes := changepoint.Detect(values, changepoint.Options{})
	if len(changes) != 2 {
		t.Fatalf("found %d changes, want 2: %+v", len(changes), changes)
	}
	if changes[0].Direction != 1 || changes[1].Direction != -1 {
		t.Errorf("directions %d, %d; want +1 then -1", changes[0].Direction, changes[1].Direction)
	}
	if changes[0].Index > 65 || changes[1].Index < 115 || changes[1].Index > 126 {
		t.Errorf("changes at %d and %d, want ~60 and ~120", changes[0].Index, changes[1].Index)
	}
}

func TestDetect_NeedsEnoughHistoryToHaveAnOpinion(t *testing.T) {
	if got := changepoint.Detect([]float64{1, 9, 1, 9}, changepoint.Options{}); len(got) != 0 {
		t.Errorf("found %d changes in four points, want none", len(got))
	}
}

func TestFirstInSeries_CarriesTheTimestampOfTheOnset(t *testing.T) {
	start := time.Date(2026, 9, 2, 14, 0, 0, 0, time.UTC)
	values := noisy(120, 60, 40, 260, 4, 21)

	series := model.Series{
		Metric:      model.MetricLatencyP99,
		StepSeconds: 60,
		Points:      make([]model.SeriesPoint, len(values)),
	}
	for i, v := range values {
		series.Points[i] = model.SeriesPoint{
			Timestamp: start.Add(time.Duration(i) * time.Minute),
			Value:     v,
		}
	}

	cp, ok := changepoint.FirstInSeries(series, changepoint.Options{})
	if !ok {
		t.Fatal("FirstInSeries found nothing in a 65-sigma step")
	}
	want := start.Add(60 * time.Minute)
	if cp.Timestamp.Sub(want).Abs() > 2*time.Minute {
		t.Errorf("Timestamp = %s, want ~%s", cp.Timestamp, want)
	}
	if cp.Index != 0 && series.Points[cp.Index].Timestamp != cp.Timestamp {
		t.Errorf("Index %d does not point at Timestamp %s", cp.Index, cp.Timestamp)
	}
}

func TestFirstInSeries_OnATooShortSeries(t *testing.T) {
	if _, ok := changepoint.FirstInSeries(model.Series{}, changepoint.Options{}); ok {
		t.Error("FirstInSeries reported a change in an empty series")
	}
}
