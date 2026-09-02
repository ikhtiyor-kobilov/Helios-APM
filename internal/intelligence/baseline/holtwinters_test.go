package baseline_test

import (
	"math"
	"math/rand"
	"testing"

	"github.com/helios-io/helios/internal/intelligence/baseline"
)

// season builds a series with a level, a trend per bucket and a repeating
// shape, which is what a request rate looks like: a daily curve on top of a
// slowly growing base.
func season(n, length int, level, trend, amplitude, noise float64, seed int64) []float64 {
	rng := rand.New(rand.NewSource(seed))
	out := make([]float64, n)
	for i := range out {
		phase := 2 * math.Pi * float64(i%length) / float64(length)
		out[i] = level + trend*float64(i) + amplitude*math.Sin(phase)
		if noise > 0 {
			out[i] += rng.NormFloat64() * noise
		}
	}
	return out
}

func TestFit_RejectsASeriesShorterThanTwoSeasons(t *testing.T) {
	// One season cannot separate the shape from the level: the first season is
	// the only estimate of the shape, and there is nothing left to check it
	// against.
	if _, err := baseline.Fit(season(20, 12, 100, 0, 10, 0, 1), 12); err == nil {
		t.Fatal("Fit accepted 20 points for a 12-bucket season, want an error")
	}
}

func TestFit_ForecastsASeasonalSeriesItHasSeen(t *testing.T) {
	const length = 12
	full := season(96, length, 100, 0.5, 20, 0, 7)
	train, want := full[:84], full[84:]

	model, err := baseline.Fit(train, length)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}

	got := model.Forecast(len(want))
	if len(got) != len(want) {
		t.Fatalf("Forecast returned %d points, want %d", len(got), len(want))
	}
	for i := range want {
		// The series has no noise, so a fitted model should be close. Five
		// percent of the amplitude is loose enough for the initialisation to
		// still be settling and tight enough to catch a broken update.
		if math.Abs(got[i]-want[i]) > 0.05*want[i] {
			t.Errorf("Forecast[%d] = %.2f, want ~%.2f", i, got[i], want[i])
		}
	}
}

func TestFit_TracksALevelShiftInTheSeasonalShape(t *testing.T) {
	const length = 12
	values := season(72, length, 100, 0, 15, 0, 3)

	model, err := baseline.Fit(values, length)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	// The next bucket after the end of the series is bucket 72, phase 0, so
	// the forecast is the level with no seasonal offset.
	if got := model.Forecast(1)[0]; math.Abs(got-100) > 5 {
		t.Errorf("Forecast(1) = %.2f, want ~100 at the zero phase", got)
	}
}

func TestDeviation_IsSmallInPatternAndLargeOnASpike(t *testing.T) {
	const length = 12
	values := season(96, length, 200, 0, 30, 4, 11)

	model, err := baseline.Fit(values, length)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}

	next := model.Forecast(1)[0]
	if d := model.Deviation(next, 1); math.Abs(d) > 0.5 {
		t.Errorf("Deviation of the forecast itself = %.2f, want ~0", d)
	}
	// A spike ten times the residual scale must not be reported as normal.
	if d := model.Deviation(next+10*model.ResidualStdDev, 1); d < 3 {
		t.Errorf("Deviation of a 10-sigma spike = %.2f, want at least 3", d)
	}
	// Direction is kept: a collapse deviates negatively.
	if d := model.Deviation(next-10*model.ResidualStdDev, 1); d > -3 {
		t.Errorf("Deviation of a 10-sigma drop = %.2f, want at most -3", d)
	}
}

func TestDeviation_OnAPerfectlyFlatSeriesDoesNotDivideByZero(t *testing.T) {
	// A service called once a minute with a constant latency has zero residual
	// spread. The interval is floored rather than left at zero, so a deviation
	// stays a finite number a JSON response can carry.
	flat := make([]float64, 60)
	for i := range flat {
		flat[i] = 40
	}

	model, err := baseline.Fit(flat, 12)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	d := model.Deviation(40, 1)
	if math.IsNaN(d) || math.IsInf(d, 0) {
		t.Fatalf("Deviation on a flat series = %v, want a finite number", d)
	}
	if math.Abs(d) > 0.5 {
		t.Errorf("Deviation of the same value = %.2f, want ~0", d)
	}
	if d := model.Deviation(400, 1); math.IsInf(d, 0) || d < 3 {
		t.Errorf("Deviation of a tenfold jump = %v, want a finite number above 3", d)
	}
}

func TestFit_WithoutSeasonalityStillTracksATrend(t *testing.T) {
	// A season length of one means "no seasonality", which is the honest
	// answer for a series shorter than a day.
	values := make([]float64, 40)
	for i := range values {
		values[i] = 10 + 2*float64(i)
	}

	model, err := baseline.Fit(values, 1)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	if got, want := model.Forecast(1)[0], 10+2*40.0; math.Abs(got-want) > 2 {
		t.Errorf("Forecast(1) = %.2f, want ~%.2f", got, want)
	}
}

func TestFitWith_IsDeterministic(t *testing.T) {
	values := season(96, 12, 150, 0.2, 25, 3, 5)
	p := baseline.Params{Alpha: 0.3, Beta: 0.1, Gamma: 0.2, SeasonLength: 12}

	first, err := baseline.FitWith(values, p)
	if err != nil {
		t.Fatalf("FitWith: %v", err)
	}
	second, err := baseline.FitWith(values, p)
	if err != nil {
		t.Fatalf("FitWith: %v", err)
	}
	if first.Level != second.Level || first.Trend != second.Trend ||
		first.ResidualStdDev != second.ResidualStdDev {
		t.Errorf("two fits of one series differ: %+v vs %+v", first, second)
	}
}

func TestFit_ChoosesParametersThatBeatAFixedGuess(t *testing.T) {
	// The grid search exists to avoid one hard-coded smoothing constant being
	// wrong for every series in the system.
	values := season(120, 12, 80, 0, 40, 2, 17)

	searched, err := baseline.Fit(values, 12)
	if err != nil {
		t.Fatalf("Fit: %v", err)
	}
	guess, err := baseline.FitWith(values, baseline.Params{
		Alpha: 0.9, Beta: 0.9, Gamma: 0.9, SeasonLength: 12,
	})
	if err != nil {
		t.Fatalf("FitWith: %v", err)
	}
	if searched.ResidualStdDev > guess.ResidualStdDev {
		t.Errorf("searched fit residual %.3f is worse than the fixed guess %.3f",
			searched.ResidualStdDev, guess.ResidualStdDev)
	}
}

func TestFitWith_RejectsParametersOutsideTheUnitInterval(t *testing.T) {
	values := season(48, 12, 100, 0, 10, 0, 1)
	for _, p := range []baseline.Params{
		{Alpha: 1.5, Beta: 0.1, Gamma: 0.1, SeasonLength: 12},
		{Alpha: 0.3, Beta: -0.1, Gamma: 0.1, SeasonLength: 12},
		{Alpha: 0.3, Beta: 0.1, Gamma: 2, SeasonLength: 12},
	} {
		if _, err := baseline.FitWith(values, p); err == nil {
			t.Errorf("FitWith(%+v) accepted an out-of-range coefficient", p)
		}
	}
}
