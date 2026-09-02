// Package baseline fits what a series normally does, so a value can be called
// abnormal with a number rather than a threshold somebody guessed.
//
// The model is Holt-Winters triple exponential smoothing: a level, a trend and
// a repeating seasonal shape, each updated as the series is walked. It is the
// smallest model that survives the two things that make static thresholds
// useless in production — traffic that grows week over week, and traffic that
// is ten times higher at 14:00 than at 04:00.
//
// The package works on plain []float64. It has no opinion about what a bucket
// is, so the same code fits a minute series and an hour series, and a test can
// hand it a series with a known answer.
package baseline

import (
	"errors"
	"fmt"
	"math"
)

// Params are the smoothing coefficients and the seasonal period, in buckets.
//
// SeasonLength of 1 means the series has no seasonality that is visible at
// this resolution — a window shorter than a day, typically — and the model
// degrades to Holt's linear trend rather than inventing a cycle.
type Params struct {
	Alpha        float64 // level
	Beta         float64 // trend
	Gamma        float64 // seasonal
	SeasonLength int
}

// Model is a fitted baseline: the state at the end of the training series plus
// the spread of what it failed to explain.
type Model struct {
	Params
	Level float64
	Trend float64
	// Seasonals is indexed by bucket modulo SeasonLength.
	Seasonals []float64
	// ResidualStdDev is the root mean square of the one-step-ahead errors,
	// measured after the first season, which is still initialising.
	ResidualStdDev float64
	SampleCount    int
}

// ErrTooShort means the series does not cover two full seasons.
var ErrTooShort = errors.New("baseline: need at least two full seasons to fit")

// z is the 95% normal quantile. The interval is two-sided, so a deviation of
// 1 means "at the edge of where 95% of normal buckets fall".
const z = 1.96

// intervalFloorRatio keeps a perfectly repeatable series from producing an
// infinite deviation. A service whose latency never varies still has a scale —
// one percent of its own level — and a departure is measured against that.
const intervalFloorRatio = 0.01

// searchGrid is the set of coefficients Fit tries. It is a grid rather than an
// optimiser because the surface is flat in most directions for real telemetry,
// and a grid is deterministic: the same series fits to the same model on every
// host, which matters when a stored model is compared with a refit one.
var searchGrid = []float64{0.05, 0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9}

// Fit searches the coefficient grid and returns the model with the smallest
// sum of squared one-step errors.
func Fit(values []float64, seasonLength int) (Model, error) {
	if seasonLength < 1 {
		seasonLength = 1
	}
	if len(values) < 2*seasonLength || len(values) < 2 {
		return Model{}, fmt.Errorf("%w: have %d points, need %d",
			ErrTooShort, len(values), max(2*seasonLength, 2))
	}

	gammas := searchGrid
	if seasonLength == 1 {
		// Nothing to smooth: a single seasonal index is always zero.
		gammas = []float64{0}
	}

	best := Model{}
	bestSSE := math.Inf(1)
	for _, alpha := range searchGrid {
		for _, beta := range searchGrid {
			for _, gamma := range gammas {
				m, sse, err := fit(values, Params{alpha, beta, gamma, seasonLength})
				if err != nil {
					return Model{}, err
				}
				// Strictly less: the first combination in grid order wins a
				// tie, so the search does not depend on map iteration or
				// floating-point noise.
				if sse < bestSSE {
					best, bestSSE = m, sse
				}
			}
		}
	}
	return best, nil
}

// FitWith fits one set of coefficients, for a refit against stored state or a
// test that wants to control the model.
func FitWith(values []float64, p Params) (Model, error) {
	if p.SeasonLength < 1 {
		p.SeasonLength = 1
	}
	if len(values) < 2*p.SeasonLength || len(values) < 2 {
		return Model{}, fmt.Errorf("%w: have %d points, need %d",
			ErrTooShort, len(values), max(2*p.SeasonLength, 2))
	}
	for name, c := range map[string]float64{"alpha": p.Alpha, "beta": p.Beta, "gamma": p.Gamma} {
		if c < 0 || c > 1 || math.IsNaN(c) {
			return Model{}, fmt.Errorf("baseline: %s = %v, want a coefficient in [0, 1]", name, c)
		}
	}
	m, _, err := fit(values, p)
	return m, err
}

// fit runs the recursion once and reports the model and its training error.
func fit(values []float64, p Params) (Model, float64, error) {
	l := p.SeasonLength
	level, trend, seasonals := initialState(values, l)

	var (
		sse       float64
		residuals int
	)
	for i, y := range values {
		seasonal := seasonals[i%l]
		forecast := level + trend + seasonal
		// The first season is the initialisation settling in, and counting its
		// error would make every model look worse than it is.
		if i >= l {
			residual := y - forecast
			sse += residual * residual
			residuals++
		}

		newLevel := p.Alpha*(y-seasonal) + (1-p.Alpha)*(level+trend)
		newTrend := p.Beta*(newLevel-level) + (1-p.Beta)*trend
		seasonals[i%l] = p.Gamma*(y-newLevel) + (1-p.Gamma)*seasonal
		level, trend = newLevel, newTrend

		if math.IsNaN(level) || math.IsInf(level, 0) {
			return Model{}, 0, fmt.Errorf("baseline: the fit diverged at point %d", i)
		}
	}

	m := Model{
		Params:      p,
		Level:       level,
		Trend:       trend,
		Seasonals:   seasonals,
		SampleCount: len(values),
	}
	if residuals > 0 {
		m.ResidualStdDev = math.Sqrt(sse / float64(residuals))
	}
	return m, sse, nil
}

// initialState seeds the recursion from the first two seasons: the level is
// the first season's mean, the trend is how much the second season rose above
// the first, and each seasonal index is its average departure from its own
// season's mean.
func initialState(values []float64, l int) (level, trend float64, seasonals []float64) {
	seasons := len(values) / l

	level = mean(values[:l])

	if l > 1 || seasons > 1 {
		var sum float64
		for j := 0; j < l; j++ {
			sum += (values[l+j] - values[j]) / float64(l)
		}
		trend = sum / float64(l)
	}

	seasonals = make([]float64, l)
	if l == 1 {
		return level, trend, seasonals
	}

	counts := make([]int, l)
	for p := 0; p < seasons; p++ {
		seasonMean := mean(values[p*l : (p+1)*l])
		for j := 0; j < l; j++ {
			seasonals[j] += values[p*l+j] - seasonMean
			counts[j]++
		}
	}
	for j := range seasonals {
		if counts[j] > 0 {
			seasonals[j] /= float64(counts[j])
		}
	}
	return level, trend, seasonals
}

// Forecast returns the next steps values after the training series.
func (m Model) Forecast(steps int) []float64 {
	if steps < 1 {
		return nil
	}
	out := make([]float64, steps)
	for h := 1; h <= steps; h++ {
		out[h-1] = m.forecastAt(h)
	}
	return out
}

// forecastAt is the value predicted h buckets past the end of the series.
func (m Model) forecastAt(h int) float64 {
	l := m.SeasonLength
	if l < 1 || len(m.Seasonals) == 0 {
		return m.Level + float64(h)*m.Trend
	}
	// The bucket being predicted is SampleCount+h-1 counting from the start of
	// the series, and its phase is that index modulo the season.
	idx := (m.SampleCount + h - 1) % l
	if idx < 0 {
		idx += l
	}
	return m.Level + float64(h)*m.Trend + m.Seasonals[idx]
}

// PredictionInterval is the half-width of the band a normal value falls in,
// widening with the horizon because an error compounds the further ahead the
// model is asked to see.
func (m Model) PredictionInterval(steps int) float64 {
	if steps < 1 {
		steps = 1
	}
	interval := z * m.ResidualStdDev * math.Sqrt(float64(steps))
	floor := intervalFloorRatio * math.Abs(m.Level)
	if floor < 1e-9 {
		floor = 1e-9
	}
	return math.Max(interval, floor)
}

// Deviation is how far an observation sits outside normal, in prediction
// intervals, keeping its sign: positive is above the forecast.
//
// This is the number the rest of the intelligence plane consumes. A ratio
// against the model's own spread is comparable across services, which a raw
// difference in milliseconds is not.
func (m Model) Deviation(actual float64, steps int) float64 {
	return (actual - m.forecastAt(max(steps, 1))) / m.PredictionInterval(steps)
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}
