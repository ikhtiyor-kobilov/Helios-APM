// Package correlate measures how closely two series moved together.
//
// It is deliberately small: Pearson's r over buckets that both series actually
// have. The alignment is the part that matters in practice — two services are
// never scraped on the same schedule, one of them has minutes with no traffic
// at all, and correlating a gap against a zero is how a quiet dependency ends
// up blamed for an outage.
package correlate

import (
	"math"

	"github.com/helios-io/helios/internal/model"
)

// minPairs is the fewest aligned buckets that make a correlation meaningful.
// Two points correlate perfectly by construction, and three barely less so.
const minPairs = 5

// Pearson returns the linear correlation of two equal-length samples, in
// [-1, 1].
//
// It returns zero — not NaN — when the answer is undefined: unequal lengths,
// too few points, or a series that never varies. A service with a flat latency
// is not evidence for or against anything, and NaN would travel through a
// score into a JSON response that a browser cannot parse.
func Pearson(x, y []float64) float64 {
	if len(x) != len(y) || len(x) < minPairs {
		return 0
	}

	n := float64(len(x))
	var sumX, sumY float64
	for i := range x {
		sumX += x[i]
		sumY += y[i]
	}
	meanX, meanY := sumX/n, sumY/n

	var cov, varX, varY float64
	for i := range x {
		dx, dy := x[i]-meanX, y[i]-meanY
		cov += dx * dy
		varX += dx * dx
		varY += dy * dy
	}
	if varX == 0 || varY == 0 {
		return 0
	}

	r := cov / math.Sqrt(varX*varY)
	// Rounding can push a perfect correlation a hair outside the range, and a
	// score built on r should never see 1.0000000000000002.
	return math.Max(-1, math.Min(1, r))
}

// Align pairs two series by timestamp, keeping only the buckets both have.
//
// The series are assumed to share a step, which they do here: every series in
// the intelligence plane comes from the same rollup at the same resolution.
func Align(a, b model.Series) (x, y []float64) {
	if len(a.Points) == 0 || len(b.Points) == 0 {
		return nil, nil
	}

	index := make(map[int64]float64, len(b.Points))
	for _, p := range b.Points {
		index[p.Timestamp.UnixNano()] = p.Value
	}

	x = make([]float64, 0, min(len(a.Points), len(b.Points)))
	y = make([]float64, 0, cap(x))
	for _, p := range a.Points {
		v, ok := index[p.Timestamp.UnixNano()]
		if !ok {
			continue
		}
		x = append(x, p.Value)
		y = append(y, v)
	}
	return x, y
}

// Series correlates two timestamped series and reports how many buckets the
// answer rests on, so a caller can tell a strong correlation over six points
// from one over six hundred.
func Series(a, b model.Series) (r float64, pairs int) {
	x, y := Align(a, b)
	return Pearson(x, y), len(x)
}
