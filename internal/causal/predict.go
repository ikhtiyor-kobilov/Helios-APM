package causal

import (
	"fmt"
	"math"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Predicting saturation, without predicting anything.
//
// A connection pool at 71, 78, 83, 89, 94 percent is going to hit its ceiling,
// and saying when is a straight line through five points. That is the whole
// technique: least squares, a ceiling the caller supplies, and a division.
//
// The two things that make it honest rather than a horoscope are the fit
// quality, which is served with the answer, and the refusal to answer at all
// below it. A trend fitted through noise produces a confident number, and a
// confident wrong number about an outage eight minutes away is worse than
// silence.

// PredictOptions configures the fit.
type PredictOptions struct {
	// Points is how many trailing buckets to fit. Ten at a minute each is ten
	// minutes: long enough for a trend, short enough that this morning's is
	// not averaged with last night's.
	Points int
	// MinRSquared is the fit quality below which no prediction is emitted.
	MinRSquared float64
	// Horizon is how far ahead a prediction is worth making. A pool that will
	// saturate in nine hours at the current rate is not news.
	Horizon time.Duration
	Metric  string
	Service string
}

const (
	defaultPredictPoints = 10
	// defaultMinRSquared is the request's 0.7: below it the points are not on
	// a line and the extrapolation is arithmetic on noise.
	defaultMinRSquared = 0.7
	defaultHorizon     = 2 * time.Hour
)

func (o PredictOptions) withDefaults() PredictOptions {
	if o.Points <= 0 {
		o.Points = defaultPredictPoints
	}
	if o.MinRSquared <= 0 {
		o.MinRSquared = defaultMinRSquared
	}
	if o.Horizon <= 0 {
		o.Horizon = defaultHorizon
	}
	return o
}

// Predict extrapolates a series to a ceiling.
//
// The second return is false when there is nothing worth saying: too few
// points, a flat or falling trend, a fit that does not hold, already at the
// ceiling, or a crossing beyond the horizon. Every one of those is a different
// silence and none of them is a prediction.
func Predict(series model.Series, ceiling float64, opts PredictOptions) (model.Prediction, bool) {
	opts = opts.withDefaults()
	if ceiling <= 0 || len(series.Points) < 3 {
		return model.Prediction{}, false
	}

	points := series.Points
	if len(points) > opts.Points {
		points = points[len(points)-opts.Points:]
	}

	// Seconds since the first point, so the slope is per second regardless of
	// the step and the numbers stay small enough not to lose precision.
	origin := points[0].Timestamp
	xs := make([]float64, len(points))
	ys := make([]float64, len(points))
	for i, p := range points {
		xs[i] = p.Timestamp.Sub(origin).Seconds()
		ys[i] = p.Value
	}

	slope, intercept, r2, ok := leastSquares(xs, ys)
	if !ok || slope <= 0 || r2 < opts.MinRSquared {
		return model.Prediction{}, false
	}

	current := ys[len(ys)-1]
	if current >= ceiling {
		// Already there: this is an anomaly, not a prediction, and reporting
		// it as one would put "in 0 minutes" on a screen during an outage.
		return model.Prediction{}, false
	}

	now := xs[len(xs)-1]
	crossing := (ceiling - intercept) / slope
	seconds := crossing - now
	if seconds <= 0 || seconds > opts.Horizon.Seconds() {
		return model.Prediction{}, false
	}

	reaches := points[len(points)-1].Timestamp.Add(time.Duration(seconds * float64(time.Second)))
	metric := opts.Metric
	if metric == "" {
		metric = string(series.Metric)
	}
	subject := series.Subject
	if subject == "" {
		subject = opts.Service
	}

	prediction := model.Prediction{
		Subject:          subject,
		Service:          opts.Service,
		Metric:           metric,
		Current:          round4(current),
		Ceiling:          ceiling,
		SlopePerSecond:   round4(slope),
		RSquared:         math.Round(r2*1000) / 1000,
		SecondsToCeiling: math.Round(seconds),
		ReachesAt:        &reaches,
	}
	// The nearer the crossing, the worse it is. Fifteen minutes is roughly how
	// long it takes somebody to be woken up and reach a terminal.
	switch {
	case seconds <= 5*60:
		prediction.Severity = model.SeverityCritical
	case seconds <= 15*60:
		prediction.Severity = model.SeverityHigh
	case seconds <= 60*60:
		prediction.Severity = model.SeverityMedium
	default:
		prediction.Severity = model.SeverityLow
	}
	// The sentence says what was measured: where the series started in the
	// window, where it is, how fast it rose and how straight the line was. The
	// time to the ceiling stays in the numbers above, where it grades the
	// severity, and is not said as a forecast.
	first := ys[0]
	span := time.Duration(now * float64(time.Second))
	since := origin
	prediction.First = round4(first)
	prediction.Since = &since
	prediction.Summary = fmt.Sprintf(
		"%s %s rose from %s to %s in the last %s, %s per hour on a straight line (fit R²=%.2f); its ceiling is %s",
		subject, metric, formatValue(first), formatValue(current), formatGap(span),
		formatValue(slope*3600), r2, formatValue(ceiling))
	firstArg, firstValue := metricValueArg(metric, "first", first)
	currentArg, currentValue := metricValueArg(metric, "current", current)
	riseArg, riseValue := metricValueArg(metric, "rise", slope*3600)
	ceilingArg, ceilingValue := metricValueArg(metric, "ceiling", ceiling)
	prediction.SummaryPhrase = model.Say("say.prediction",
		"subject", subject, "metric", metricName(metric),
		firstArg, firstValue, currentArg, currentValue, riseArg, riseValue, ceilingArg, ceilingValue,
		"span_ns", float64(span.Round(time.Second)), "r2", math.Round(r2*100)/100)
	return prediction, true
}

// leastSquares fits y = slope·x + intercept and reports the coefficient of
// determination.
//
// The third return is false when x does not vary, which is a vertical line and
// has no slope — it happens when every point in a window carries the same
// timestamp, which a broken rollup can produce.
func leastSquares(xs, ys []float64) (slope, intercept, r2 float64, ok bool) {
	n := float64(len(xs))
	if n < 2 {
		return 0, 0, 0, false
	}

	var sumX, sumY float64
	for i := range xs {
		sumX += xs[i]
		sumY += ys[i]
	}
	meanX, meanY := sumX/n, sumY/n

	var sxx, sxy float64
	for i := range xs {
		dx := xs[i] - meanX
		sxx += dx * dx
		sxy += dx * (ys[i] - meanY)
	}
	if sxx == 0 {
		return 0, 0, 0, false
	}
	slope = sxy / sxx
	intercept = meanY - slope*meanX

	var ssTot, ssRes float64
	for i := range xs {
		predicted := slope*xs[i] + intercept
		ssRes += (ys[i] - predicted) * (ys[i] - predicted)
		ssTot += (ys[i] - meanY) * (ys[i] - meanY)
	}
	if ssTot == 0 {
		// A perfectly flat series: the fit is exact and the slope is zero,
		// which the caller rejects anyway. Reporting R²=1 here would be true
		// and misleading, so it is reported as no fit.
		return slope, intercept, 0, true
	}
	return slope, intercept, 1 - ssRes/ssTot, true
}
