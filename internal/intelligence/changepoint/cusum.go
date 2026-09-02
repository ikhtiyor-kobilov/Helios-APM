// Package changepoint finds the bucket at which a series changed regime.
//
// This is the mechanism that makes root cause analysis work. Knowing that a
// service is slow now is a threshold's job; knowing the second it started is
// what lets a cause be separated from an effect, because a cause moves first.
//
// The detector is CUSUM: the running sum of standardised departures from the
// current regime, in both directions. It reports the bucket at which that sum
// began to accumulate rather than the bucket at which it crossed the alarm,
// which is the difference between "the deploy landed 23 seconds before" and
// "the deploy landed two minutes after".
package changepoint

import (
	"math"

	"github.com/helios-io/helios/internal/model"
)

// Options tunes the detector. The zero value is the tuning the console uses.
type Options struct {
	// Warmup is how many buckets establish the first regime. It defaults to a
	// sixth of the series, bounded to [8, 60] buckets.
	Warmup int
	// Drift is the slack, in standard deviations, a bucket gets before it adds
	// to the sum. It is what keeps ordinary jitter from accumulating.
	Drift float64
	// Threshold is the sum at which a shift is declared, in standard
	// deviations.
	Threshold float64
	// MinShift is the smallest regime difference worth reporting, in standard
	// deviations of the old regime. CUSUM alone will eventually cross any
	// threshold on pure noise; requiring the regimes to actually differ is
	// what makes the detector quiet on a jittery series.
	MinShift float64
	// MinRun is how many buckets must follow the warmup before the detector
	// has any opinion at all.
	MinRun int
}

const (
	defaultDrift     = 0.5
	defaultThreshold = 5
	defaultMinShift  = 1.5
	defaultMinRun    = 4
	minWarmup        = 8
	maxWarmup        = 60
	// sigmaFloorRatio keeps a series with no variance from standardising to
	// infinity. A latency that never moves still has a scale: its own level.
	sigmaFloorRatio = 0.01
)

func (o Options) withDefaults(n int) Options {
	if o.Warmup <= 0 {
		o.Warmup = min(max(n/6, minWarmup), maxWarmup)
	}
	if o.Drift <= 0 {
		o.Drift = defaultDrift
	}
	if o.Threshold <= 0 {
		o.Threshold = defaultThreshold
	}
	if o.MinShift <= 0 {
		o.MinShift = defaultMinShift
	}
	if o.MinRun <= 0 {
		o.MinRun = defaultMinRun
	}
	return o
}

// Change is one regime shift.
type Change struct {
	// Index is the first bucket of the new regime, not the bucket at which the
	// detector became sure of it.
	Index     int
	Direction int
	Before    float64
	After     float64
	// Magnitude is signed: how far the new regime sits from the old one, in
	// standard deviations of the old one.
	Magnitude float64
}

// regime is the mean and spread the detector is currently comparing against.
type regime struct {
	mean  float64
	sigma float64
}

// Detect returns every regime shift in the series, earliest first.
func Detect(values []float64, opt Options) []Change {
	opt = opt.withDefaults(len(values))
	if len(values) < opt.Warmup+opt.MinRun {
		return nil
	}

	base := describe(values[:opt.Warmup])

	var (
		changes             []Change
		high, low           float64
		onsetHigh, onsetLow int
	)
	for i := opt.Warmup; i < len(values); i++ {
		// A sum sitting at zero has not started accumulating, so this bucket
		// is the earliest one that could belong to a new regime.
		if high == 0 {
			onsetHigh = i
		}
		if low == 0 {
			onsetLow = i
		}

		z := (values[i] - base.mean) / base.sigma
		high = math.Max(0, high+z-opt.Drift)
		low = math.Max(0, low-z-opt.Drift)

		var (
			onset     int
			direction int
		)
		switch {
		case high > opt.Threshold:
			onset, direction = onsetHigh, 1
		case low > opt.Threshold:
			onset, direction = onsetLow, -1
		default:
			continue
		}

		// Measure the new regime over at least the warmup, so a single outlier
		// bucket cannot define it, but never past the end of the series.
		end := min(max(i+1, onset+opt.Warmup), len(values))
		// The sum can start climbing a bucket or two before the shift, on a
		// bucket that happened to sit high. Refining the onset is what keeps
		// the reported second honest enough to compare with a deploy time.
		onset = refine(values, onset, i, end, opt.Warmup)
		next := describe(values[onset:end])
		magnitude := (next.mean - base.mean) / base.sigma

		if math.Abs(magnitude) >= opt.MinShift {
			changes = append(changes, Change{
				Index:     onset,
				Direction: direction,
				Before:    base.mean,
				After:     next.mean,
				Magnitude: magnitude,
			})
			// Compare against the new normal from here. A short segment cannot
			// estimate its own spread, so it inherits the previous one.
			if end-onset < opt.Warmup {
				next.sigma = base.sigma
			}
			base = next
		}

		high, low = 0, 0
	}
	return changes
}

// First returns the earliest regime shift, if there is one.
func First(values []float64, opt Options) (Change, bool) {
	changes := Detect(values, opt)
	if len(changes) == 0 {
		return Change{}, false
	}
	return changes[0], true
}

// InSeries runs the detector over a timestamped series, carrying the timestamp
// of each onset back with it.
func InSeries(s model.Series, opt Options) []model.ChangePoint {
	changes := Detect(s.Values(), opt)
	out := make([]model.ChangePoint, 0, len(changes))
	for _, c := range changes {
		out = append(out, model.ChangePoint{
			Index:     c.Index,
			Timestamp: s.Points[c.Index].Timestamp,
			Direction: c.Direction,
			Before:    c.Before,
			After:     c.After,
			Magnitude: c.Magnitude,
		})
	}
	return out
}

// FirstInSeries is the earliest shift in a timestamped series.
func FirstInSeries(s model.Series, opt Options) (model.ChangePoint, bool) {
	points := InSeries(s, opt)
	if len(points) == 0 {
		return model.ChangePoint{}, false
	}
	return points[0], true
}

// refine picks the bucket in [from, upto] that best splits the series into two
// regimes, weighting the separation by how much data sits on either side so a
// split one bucket from the edge cannot win on a single value.
func refine(values []float64, from, upto, end, warmup int) int {
	leftStart := max(0, from-warmup)
	if upto >= end {
		upto = end - 1
	}

	best, bestScore := from, math.Inf(-1)
	for c := from; c <= upto; c++ {
		left, right := values[leftStart:c], values[c:end]
		if len(left) == 0 || len(right) == 0 {
			continue
		}
		nl, nr := float64(len(left)), float64(len(right))
		separation := math.Abs(describe(right).mean - describe(left).mean)
		score := separation * math.Sqrt(nl*nr/(nl+nr))
		if score > bestScore {
			best, bestScore = c, score
		}
	}
	return best
}

// describe is the mean and the standard deviation of a segment, with the
// spread floored so standardising by it stays finite.
func describe(values []float64) regime {
	if len(values) == 0 {
		return regime{sigma: 1}
	}

	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))

	var sq float64
	for _, v := range values {
		sq += (v - mean) * (v - mean)
	}
	sigma := math.Sqrt(sq / float64(len(values)))

	floor := math.Max(sigmaFloorRatio*math.Abs(mean), 1e-9)
	return regime{mean: mean, sigma: math.Max(sigma, floor)}
}
