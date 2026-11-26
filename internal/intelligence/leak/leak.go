// Package leak says whether a process's heap is leaking.
//
// A heap that grows is not a leak: it grows with every request and falls at
// every collection. What a leak does is raise the floor — the lowest the heap
// gets between collections — because what it holds on to survives them. So the
// input is the heap's minimum per bucket, and the question is whether that
// floor climbs steadily across the window.
//
// Deterministic and explainable, like the rest of the intelligence plane: a
// least-squares line through the floors, how well the line fits, how far it
// rose, whether the last third of the window never came back down to the
// first, and whether the rise kept its pace rather than settling. Each is in the result, so the console can show the arithmetic rather
// than ask for trust.
package leak

import (
	"math"
	"time"
)

// Verdict is what the floors say.
type Verdict string

const (
	// Insufficient: too few buckets, or too short a window, to tell a leak
	// from a slow afternoon.
	Insufficient Verdict = "insufficient"
	// Stable: the floor did not rise enough to matter.
	Stable Verdict = "stable"
	// Growing: the floor rose, but not steadily enough to call it a leak — a
	// cache warming up, a burst of sessions.
	Growing Verdict = "growing"
	// Leak: the floor rose steadily, by a tenth or more, and never came back.
	Leak Verdict = "leak"
)

// The thresholds. A tenth over the window is the smallest rise worth a
// person's attention; a fit of 0.6 separates a climb from noise around a flat
// line in a window of a few dozen buckets.
const (
	minPoints      = 8
	minSpan        = 30 * time.Minute
	stableGrowth   = 0.05
	leakGrowth     = 0.10
	leakFit        = 0.6
	exhaustHorizon = 7 * 24 * time.Hour
	// settleRatio is how far the rise must slow, last third against first,
	// before it reads as a warm-up. A quarter: a leak's pace wanders with
	// traffic, but not to a quarter of itself within one window.
	settleRatio = 0.25
)

// Point is the heap's floor over one bucket.
type Point struct {
	At    time.Time
	Floor float64
}

// Result is the verdict and the numbers behind it.
type Result struct {
	Verdict Verdict
	// SlopePerHour is the fitted line's rise, in the heap's unit an hour.
	SlopePerHour float64
	// Growth is the fitted line's rise over the window, as a share of where
	// it started.
	Growth float64
	// Fit is the line's R²: 1 is every floor on the line, 0 a line that
	// explains nothing.
	Fit float64
	// Last is the newest floor and Limit the heap's ceiling (zero for none):
	// what a reader is told, the floor's share of the limit as measured.
	Last  float64
	Limit float64
	// ExhaustedAt is when the fitted line reaches the heap's limit, set only
	// for a leak with a known limit that it reaches within a week. It ranks a
	// finding's severity and is not shown: a date the line would get there is
	// a forecast, and what is shown is what was measured.
	ExhaustedAt time.Time
}

// Analyze fits a line through the floors and judges it. points must be in
// time order; limit is the heap's ceiling, or zero when the runtime has none.
func Analyze(points []Point, limit float64) Result {
	if len(points) < minPoints || points[len(points)-1].At.Sub(points[0].At) < minSpan {
		return Result{Verdict: Insufficient}
	}

	origin := points[0].At
	hours := make([]float64, len(points))
	for i, p := range points {
		hours[i] = p.At.Sub(origin).Hours()
	}

	slope, intercept, fit := line(hours, points)
	start := intercept
	end := intercept + slope*hours[len(hours)-1]
	result := Result{SlopePerHour: slope, Fit: fit, Last: points[len(points)-1].Floor, Limit: limit}
	if start > 0 {
		result.Growth = (end - start) / start
	}

	switch {
	case slope <= 0 || result.Growth < stableGrowth:
		result.Verdict = Stable
	case result.Growth >= leakGrowth && fit >= leakFit && neverCameBack(points) && !settling(hours, points):
		result.Verdict = Leak
	default:
		result.Verdict = Growing
	}

	if result.Verdict == Leak && limit > end {
		left := time.Duration((limit - end) / slope * float64(time.Hour))
		if left <= exhaustHorizon {
			result.ExhaustedAt = points[len(points)-1].At.Add(left)
		}
	}
	return result
}

// line is the least-squares fit of the floors against hours, and its R².
func line(x []float64, points []Point) (slope, intercept, fit float64) {
	n := float64(len(x))
	var sx, sy float64
	for i, p := range points {
		sx += x[i]
		sy += p.Floor
	}
	mx, my := sx/n, sy/n

	var sxy, sxx, syy float64
	for i, p := range points {
		dx, dy := x[i]-mx, p.Floor-my
		sxy += dx * dy
		sxx += dx * dx
		syy += dy * dy
	}
	if sxx == 0 {
		return 0, my, 0
	}
	slope = sxy / sxx
	intercept = my - slope*mx
	if syy == 0 {
		// A perfectly flat floor is perfectly fitted by a flat line.
		return slope, intercept, 1
	}
	fit = (sxy * sxy) / (sxx * syy)
	return slope, intercept, math.Min(1, fit)
}

// settling reports whether the rise slowed to a fraction of its first pace by
// the window's end: the shape of a process warming up — classes loaded, code
// compiled, pools and caches filled — rather than one holding on to what it
// should free, whose floor keeps its pace. A slowing leak is called growing
// for a window, and the next one, flat at its new pace, calls it a leak.
func settling(hours []float64, points []Point) bool {
	third := len(points) / 3
	first, _, _ := line(hours[:third], points[:third])
	last, _, _ := line(hours[len(hours)-third:], points[len(points)-third:])
	return first > 0 && last < settleRatio*first
}

// neverCameBack reports whether the lowest floor of the window's last third
// is above the highest of its first: a leak's floor does not return, while a
// cache that filled and was evicted does.
func neverCameBack(points []Point) bool {
	third := len(points) / 3
	firstMax := math.Inf(-1)
	for _, p := range points[:third] {
		firstMax = math.Max(firstMax, p.Floor)
	}
	lastMin := math.Inf(1)
	for _, p := range points[len(points)-third:] {
		lastMin = math.Min(lastMin, p.Floor)
	}
	return lastMin > firstMax
}
