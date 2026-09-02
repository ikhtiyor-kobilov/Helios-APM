package intelligence_test

import (
	"math"
	"testing"

	"github.com/helios-io/helios/internal/intelligence/baseline"
	"github.com/helios-io/helios/internal/intelligence/changepoint"
	"github.com/helios-io/helios/internal/intelligence/correlate"
)

/*
 * The analysis plane, measured.
 *
 * These run per question rather than per span, so the bar is a page load
 * rather than an ingest rate: an operator asking "why" during an incident
 * should get an answer while they are still looking at the screen. The fit is
 * the expensive one — it is a grid search — and it is the reason RCA does not
 * re-fit on a poll.
 */

// dailySeries is a day of one-minute buckets with a daily shape, a slow trend
// and noise that repeats: 1440 points, the same series the console asks for
// when somebody picks "last 24 hours".
func dailySeries(points int) []float64 {
	values := make([]float64, points)
	for i := range values {
		daily := math.Sin(float64(i) / float64(points) * 2 * math.Pi)
		jitter := math.Sin(float64(i) * 1.7)
		values[i] = 100 + 30*daily + float64(i)*0.01 + jitter
	}
	return values
}

// shifted is the same series with a regime change two thirds of the way in,
// which is what a deploy looks like to the detector.
func shifted(points int) []float64 {
	values := dailySeries(points)
	for i := points * 2 / 3; i < points; i++ {
		values[i] += 45
	}
	return values
}

func BenchmarkBaselineFit(b *testing.B) {
	values := dailySeries(1440)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := baseline.Fit(values, 60); err != nil {
			b.Fatalf("Fit: %v", err)
		}
	}
}

func BenchmarkChangePointDetect(b *testing.B) {
	values := shifted(1440)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := changepoint.Detect(values, changepoint.Options{}); len(got) == 0 {
			b.Fatal("the detector found nothing in a series with a shift in it")
		}
	}
}

func BenchmarkCorrelate(b *testing.B) {
	first, second := dailySeries(1440), shifted(1440)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		correlate.Pearson(first, second)
	}
}
