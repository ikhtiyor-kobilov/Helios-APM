package leak_test

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/intelligence/leak"
)

var start = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// floors builds n five-minute buckets from f(i).
func floors(n int, f func(i int) float64) []leak.Point {
	out := make([]leak.Point, n)
	for i := range out {
		out[i] = leak.Point{At: start.Add(time.Duration(i) * 5 * time.Minute), Floor: f(i)}
	}
	return out
}

const mb = 1 << 20

func TestAnalyze_AFloorThatClimbsAndNeverReturnsIsALeak(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	// 200 MB rising 4 MB a bucket, with a few MB of jitter: 48 buckets, 4 hours.
	points := floors(48, func(i int) float64 { return 200*mb + float64(i)*4*mb + r.Float64()*3*mb })
	got := leak.Analyze(points, 0)
	if got.Verdict != leak.Leak {
		t.Fatalf("verdict = %s (growth %.2f, fit %.2f), want leak", got.Verdict, got.Growth, got.Fit)
	}
	// 4 MB every five minutes is 48 MB an hour.
	if math.Abs(got.SlopePerHour-48*mb) > 2*mb {
		t.Errorf("slope = %.1f MB/h, want about 48", got.SlopePerHour/mb)
	}
}

func TestAnalyze_ASawtoothAroundAFlatFloorIsStable(t *testing.T) {
	// The heap's floor stays put while it climbs and collects within buckets.
	points := floors(48, func(i int) float64 { return 300*mb + float64(i%3)*mb })
	if got := leak.Analyze(points, 0); got.Verdict != leak.Stable {
		t.Fatalf("verdict = %s (growth %.3f), want stable", got.Verdict, got.Growth)
	}
}

func TestAnalyze_ACacheThatFilledAndWasEvictedIsNotALeak(t *testing.T) {
	// Up for most of the window, then back down to where it began: it rose,
	// so it is not stable, but it came back, so it is not a leak.
	points := floors(48, func(i int) float64 {
		if i >= 40 {
			return 200 * mb
		}
		return 200*mb + float64(i)*3*mb
	})
	if got := leak.Analyze(points, 0); got.Verdict == leak.Leak {
		t.Fatalf("verdict = leak (growth %.2f, fit %.2f); an evicted cache is not one", got.Growth, got.Fit)
	}
}

func TestAnalyze_TooLittleToTellIsSaidSo(t *testing.T) {
	for name, points := range map[string][]leak.Point{
		"few buckets":  floors(5, func(i int) float64 { return float64(i) * mb }),
		"short window": {{At: start, Floor: mb}, {At: start.Add(time.Minute), Floor: 2 * mb}, {At: start.Add(2 * time.Minute), Floor: 3 * mb}, {At: start.Add(3 * time.Minute), Floor: 4 * mb}, {At: start.Add(4 * time.Minute), Floor: 5 * mb}, {At: start.Add(5 * time.Minute), Floor: 6 * mb}, {At: start.Add(6 * time.Minute), Floor: 7 * mb}, {At: start.Add(7 * time.Minute), Floor: 8 * mb}},
	} {
		if got := leak.Analyze(points, 0); got.Verdict != leak.Insufficient {
			t.Errorf("%s: verdict = %s, want insufficient", name, got.Verdict)
		}
	}
}

func TestAnalyze_SaysWhenALeakReachesTheLimit(t *testing.T) {
	// 100 MB rising 10 MB an hour (5/6 MB a bucket) toward a 200 MB limit.
	points := floors(48, func(i int) float64 { return 100*mb + float64(i)*mb*10/12 })
	got := leak.Analyze(points, 200*mb)
	if got.Verdict != leak.Leak {
		t.Fatalf("verdict = %s, want leak", got.Verdict)
	}
	// It ends near 139 MB at 3h55m; 61 MB more at 10 MB/h is about six hours.
	last := points[len(points)-1].At
	if got.ExhaustedAt.IsZero() || got.ExhaustedAt.Sub(last) < 5*time.Hour || got.ExhaustedAt.Sub(last) > 7*time.Hour {
		t.Errorf("exhausted at %v, want about six hours after %v", got.ExhaustedAt, last)
	}
}

func TestAnalyze_ALimitFarBeyondAWeekIsNotAForecast(t *testing.T) {
	points := floors(48, func(i int) float64 { return 100*mb + float64(i)*mb })
	if got := leak.Analyze(points, 1<<40); !got.ExhaustedAt.IsZero() {
		t.Errorf("exhausted at %v; a terabyte away is not a forecast anybody can act on", got.ExhaustedAt)
	}
}

// A young process raises its floor as it warms up: classes load, the JIT
// compiles, pools and caches fill. The rise is steep at first and flattens,
// where a leak keeps its pace. Seen on a gateway an hour and twenty minutes
// old, whose floor rose 19% in an hour and settled.
func TestAnalyze_AWarmUpThatFlattensIsNotALeak(t *testing.T) {
	points := floors(12, func(i int) float64 {
		return 200*mb + 60*mb*(1-math.Exp(-float64(i)/3))
	})
	got := leak.Analyze(points, 0)
	if got.Verdict == leak.Leak {
		t.Fatalf("a floor that rose and flattened read as a leak: %+v", got)
	}
	if got.Verdict != leak.Growing {
		t.Errorf("verdict = %s, want growing: it did rise", got.Verdict)
	}
}

// A leak that speeds up, as one held per request does under rising traffic,
// is still a leak: only a slowing rise is a warm-up.
func TestAnalyze_ALeakThatSpeedsUpIsStillALeak(t *testing.T) {
	points := floors(48, func(i int) float64 { return 200*mb + float64(i*i)*mb/10 })
	if got := leak.Analyze(points, 0); got.Verdict != leak.Leak {
		t.Fatalf("verdict = %s, want leak: %+v", got.Verdict, got)
	}
}
