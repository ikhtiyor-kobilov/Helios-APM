package causal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/intelligence/baseline"
	"github.com/helios-io/helios/internal/model"
)

// Anomaly detection, deterministically.
//
// Six detectors, every one of them a closed form over a trailing window. There
// is no model and nothing is trained: each is arithmetic an operator could do
// in a spreadsheet, which is the property that lets them argue with a result
// instead of believing it.
//
// The reason there are six rather than one is that production series are not
// one shape. A steady latency series wants a z-score; a series with a daily
// hump wants the seasonal residual, or every morning is an incident; a spiky
// series wants the median and MAD, because one 30-second outage otherwise
// raises the standard deviation enough to hide the next hour's real problem.
//
// The false-positive control is not a higher threshold. It is confirmation:
// one detector on one series is one opinion, and stays at a severity nobody is
// paged for until an independent signal agrees.

// Detector names, as they appear in an anomaly's Detector field and in the UI.
const (
	DetectorZScore       = "z_score"
	DetectorMAD          = "mad"
	DetectorEWMA         = "ewma"
	DetectorPercentile   = "percentile"
	DetectorRateOfChange = "rate_of_change"
	DetectorSeasonal     = "seasonal"
)

// Units a deviation can be measured in. They are served with the number
// because "3" means something different in each.
const (
	UnitSigma = "sigma"
	UnitRatio = "ratio"
)

// Direction values. Latency and error rate only matter when they rise;
// throughput matters when it falls, which is how a service going silent is
// detected at all.
const (
	DirectionUp   = 1
	DirectionDown = -1
	DirectionBoth = 0
)

// DetectOptions configures a detection pass. The zero value is the default
// configuration, so a caller with no opinion does not have to have one.
type DetectOptions struct {
	// Window is how many trailing buckets form the baseline. Twenty at a
	// minute each is twenty minutes: long enough to have a shape, short enough
	// that this morning's traffic is not judged against last night's.
	Window int
	// MinPoints is the shortest history worth judging against. Below it there
	// is no baseline, only a guess.
	MinPoints int
	// Sigma is how many standard deviations (or MADs) count as a breach.
	Sigma float64
	// Ratio is the multiple of the baseline the level detectors want.
	Ratio float64
	// Jump is the relative step the rate-of-change detector wants.
	Jump float64
	// Floor suppresses breaches on values too small to matter. An error rate
	// moving from 0.0001 to 0.0004 is a 4x jump and is not an incident.
	Floor float64
	// SeasonLength enables the seasonal detector, in buckets. Zero disables
	// it: without knowing the period there is no season to remove.
	SeasonLength int
	Direction    int

	// Metric, Subject, Service and Kind are carried into every anomaly this
	// pass produces, so the caller labels once instead of per result.
	Metric  string
	Subject string
	Service string
	Kind    model.EventType
}

const (
	defaultDetectWindow = 20
	defaultMinPoints    = 8
	defaultSigma        = 3.0
	defaultRatio        = 2.0
	defaultJump         = 0.75
)

func (o DetectOptions) withDefaults() DetectOptions {
	if o.Window <= 0 {
		o.Window = defaultDetectWindow
	}
	if o.MinPoints <= 0 {
		o.MinPoints = defaultMinPoints
	}
	if o.Sigma <= 0 {
		o.Sigma = defaultSigma
	}
	if o.Ratio <= 0 {
		o.Ratio = defaultRatio
	}
	if o.Jump <= 0 {
		o.Jump = defaultJump
	}
	if o.Kind == "" {
		o.Kind = model.EventMetricAnomaly
	}
	return o
}

// Detection is one bucket a detector objected to.
type Detection struct {
	Index     int
	Timestamp time.Time
	Baseline  float64
	Current   float64
	Deviation float64
	Unit      string
	Detector  string
}

// breached reports whether a deviation counts, in the configured direction.
func breached(delta, deviation, threshold float64, direction int) bool {
	if math.Abs(deviation) < threshold {
		return false
	}
	switch direction {
	case DirectionUp:
		return delta > 0
	case DirectionDown:
		return delta < 0
	default:
		return true
	}
}

// ZScore flags buckets far from the trailing mean.
//
// The classic, and the right choice when the series is stationary. It is the
// first detector because most RED series are.
func ZScore(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	values := series.Values()
	out := []Detection{}
	for i := opts.MinPoints; i < len(values); i++ {
		window := trailing(values, i, opts.Window)
		mu, sigma := meanStdDev(window)
		if sigma == 0 {
			// A perfectly flat baseline gives every departure an infinite
			// z-score. Fall back to the ratio, which is the honest statement
			// of what actually happened.
			if mu != 0 && math.Abs(values[i]-mu)/math.Abs(mu) >= opts.Ratio-1 && values[i] > opts.Floor {
				out = append(out, detection(series, i, mu, values[i], (values[i]-mu)/math.Abs(mu), UnitRatio, DetectorZScore))
			}
			continue
		}
		z := (values[i] - mu) / sigma
		if values[i] <= opts.Floor {
			continue
		}
		if breached(values[i]-mu, z, opts.Sigma, opts.Direction) {
			out = append(out, detection(series, i, mu, values[i], z, UnitSigma, DetectorZScore))
		}
	}
	return out
}

// MAD flags buckets far from the trailing median, scaled by the median
// absolute deviation.
//
// It exists because the standard deviation is not robust: one five-minute
// outage inside the window inflates sigma enough that the next, real problem
// scores below threshold. The median does not move.
func MAD(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	values := series.Values()
	out := []Detection{}
	for i := opts.MinPoints; i < len(values); i++ {
		window := trailing(values, i, opts.Window)
		med := median(window)
		mad := medianAbsoluteDeviation(window, med)
		if values[i] <= opts.Floor {
			continue
		}
		// 1.4826 makes the MAD a consistent estimator of sigma for normal
		// data, so this detector's threshold means the same thing as ZScore's.
		scale := 1.4826 * mad
		if mad == 0 {
			// More than half the window is one value, which happens on a
			// series that is genuinely flat and on one where a long outage
			// pinned it. The mean absolute deviation still has a scale; when
			// that is zero too there is nothing to measure against and
			// ZScore's ratio path is the detector that covers it.
			scale = meanAbsDeviation(window, med)
		}
		if scale == 0 {
			continue
		}
		score := (values[i] - med) / scale
		if breached(values[i]-med, score, opts.Sigma, opts.Direction) {
			out = append(out, detection(series, i, med, values[i], score, UnitSigma, DetectorMAD))
		}
	}
	return out
}

// ewmaAlpha weights the most recent bucket. 0.3 gives a half-life of about two
// buckets, which tracks a drift without chasing a single spike.
const ewmaAlpha = 0.3

// EWMA flags departures from an exponentially weighted level, scaled by an
// exponentially weighted absolute residual.
//
// This is the detector for slow drift: a leak that adds two milliseconds a
// minute never breaches a z-score against its own creeping mean, but it does
// pull steadily away from a level that weights the recent past.
func EWMA(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	values := series.Values()
	if len(values) <= opts.MinPoints {
		return []Detection{}
	}

	level := mean(values[:opts.MinPoints])
	scale := meanAbsDeviation(values[:opts.MinPoints], level)
	out := []Detection{}
	for i := opts.MinPoints; i < len(values); i++ {
		residual := values[i] - level
		if scale > 0 && values[i] > opts.Floor {
			if score := residual / scale; breached(residual, score, opts.Sigma, opts.Direction) {
				out = append(out, detection(series, i, level, values[i], score, UnitSigma, DetectorEWMA))
			}
		}
		// The update happens after the judgement, so a bucket is never judged
		// against a level that already absorbed it.
		level += ewmaAlpha * residual
		scale += ewmaAlpha * (math.Abs(residual) - scale)
	}
	return out
}

// Percentile flags buckets above a multiple of the trailing 95th percentile.
//
// It answers "is this the worst minute of the recent past", which is a
// different question from "is this far from the mean" — and the one an
// operator asks when a series is naturally skewed.
func Percentile(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	values := series.Values()
	out := []Detection{}
	for i := opts.MinPoints; i < len(values); i++ {
		window := trailing(values, i, opts.Window)
		p95 := percentile(window, 0.95)
		if p95 <= 0 || values[i] <= opts.Floor {
			continue
		}
		ratio := values[i] / p95
		if breached(values[i]-p95, ratio, opts.Ratio, opts.Direction) {
			out = append(out, detection(series, i, p95, values[i], ratio, UnitRatio, DetectorPercentile))
		}
	}
	return out
}

// RateOfChange flags a step between two adjacent buckets.
//
// Saturation and queue depth move in steps rather than drifting, and the step
// is visible one bucket before the level detectors have enough history to call
// the new level abnormal.
func RateOfChange(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	values := series.Values()
	out := []Detection{}
	for i := 1; i < len(values); i++ {
		prev := values[i-1]
		if prev <= 0 || values[i] <= opts.Floor {
			continue
		}
		change := (values[i] - prev) / math.Abs(prev)
		if breached(values[i]-prev, change, opts.Jump, opts.Direction) {
			out = append(out, detection(series, i, prev, values[i], change, UnitRatio, DetectorRateOfChange))
		}
	}
	return out
}

// Seasonal flags departures from a Holt-Winters forecast.
//
// It is the existing baseline package used as a detector: a series with a
// daily shape is not anomalous at 09:00 for being higher than at 04:00, and
// every other detector here would say it was.
func Seasonal(series model.Series, opts DetectOptions) []Detection {
	opts = opts.withDefaults()
	if opts.SeasonLength <= 1 {
		return []Detection{}
	}
	values := series.Values()
	// Two full seasons to fit and at least one bucket to judge.
	if len(values) < 2*opts.SeasonLength+1 {
		return []Detection{}
	}

	out := []Detection{}
	for i := 2 * opts.SeasonLength; i < len(values); i++ {
		model_, err := baseline.Fit(values[:i], opts.SeasonLength)
		if err != nil {
			// Not enough shape to fit: the other five detectors still ran.
			return out
		}
		forecast := model_.Forecast(1)
		if len(forecast) == 0 {
			continue
		}
		expected := forecast[0]
		deviation := model_.Deviation(values[i], 1)
		if values[i] <= opts.Floor {
			continue
		}
		if breached(values[i]-expected, deviation, opts.Sigma, opts.Direction) {
			out = append(out, detection(series, i, expected, values[i], deviation, UnitSigma, DetectorSeasonal))
		}
	}
	return out
}

func detection(series model.Series, i int, base, current, deviation float64, unit, detector string) Detection {
	return Detection{
		Index:     i,
		Timestamp: series.Points[i].Timestamp,
		Baseline:  base,
		Current:   current,
		Deviation: deviation,
		Unit:      unit,
		Detector:  detector,
	}
}

// Detect runs every applicable detector and merges what they found into
// episodes.
//
// Merging is the difference between "the pool was saturated for six minutes"
// and six anomalies, and only the first of those is something a timeline can
// show.
func Detect(series model.Series, opts DetectOptions) []model.Anomaly {
	opts = opts.withDefaults()
	if len(series.Points) <= opts.MinPoints {
		return nil
	}

	found := make([]Detection, 0, 32)
	for _, run := range []func(model.Series, DetectOptions) []Detection{
		ZScore, MAD, EWMA, Percentile, RateOfChange, Seasonal,
	} {
		found = append(found, run(series, opts)...)
	}
	if len(found) == 0 {
		return nil
	}

	byIndex := map[int][]Detection{}
	indices := make([]int, 0, len(found))
	for _, d := range found {
		if _, seen := byIndex[d.Index]; !seen {
			indices = append(indices, d.Index)
		}
		byIndex[d.Index] = append(byIndex[d.Index], d)
	}
	sort.Ints(indices)

	step := time.Duration(series.StepSeconds) * time.Second
	if step <= 0 {
		step = time.Minute
	}

	anomalies := []model.Anomaly{}
	start := 0
	for i := 0; i <= len(indices); i++ {
		// One bucket of gap is tolerated: a series that dips back inside the
		// band for a single minute has not recovered, and splitting the
		// episode there would report two incidents.
		if i < len(indices) && (i == start || indices[i]-indices[i-1] <= 2) {
			continue
		}
		anomalies = append(anomalies, episode(series, opts, indices[start:i], byIndex, step))
		start = i
	}
	return anomalies
}

// episode folds one run of breaching buckets into a single anomaly, reported
// at its worst point.
func episode(series model.Series, opts DetectOptions, run []int, byIndex map[int][]Detection, step time.Duration) model.Anomaly {
	var worst Detection
	detectors := map[string]struct{}{}
	for _, idx := range run {
		for _, d := range byIndex[idx] {
			detectors[d.Detector] = struct{}{}
			if math.Abs(d.Deviation) > math.Abs(worst.Deviation) {
				worst = d
			}
		}
	}

	names := make([]string, 0, len(detectors))
	for name := range detectors {
		names = append(names, name)
	}
	sort.Strings(names)

	subject := opts.Subject
	if subject == "" {
		subject = series.Subject
	}
	metric := opts.Metric
	if metric == "" {
		metric = string(series.Metric)
	}

	anomaly := model.Anomaly{
		Subject:   subject,
		Service:   opts.Service,
		Metric:    metric,
		Kind:      opts.Kind,
		Timestamp: series.Points[run[0]].Timestamp,
		// The episode covers its buckets inclusively, so a single breaching
		// bucket is one step long rather than zero.
		DurationSeconds: (float64(run[len(run)-1]-run[0]) + 1) * step.Seconds(),
		Baseline:        worst.Baseline,
		Current:         worst.Current,
		Deviation:       worst.Deviation,
		Unit:            worst.Unit,
		Detector:        strings.Join(names, "+"),
	}
	// One detector is one opinion. Confirmation, not magnitude, is what
	// promotes an anomaly past the level nobody is paged for.
	anomaly.Severity = model.SeverityLow
	if len(names) >= 2 {
		anomaly.Severity = model.SeverityMedium
	}
	anomaly.Summary = summarizeAnomaly(anomaly)
	anomaly.SummaryPhrase = summarizeAnomalyPhrase(anomaly)
	return anomaly
}

// summarizeAnomalyPhrase is summarizeAnomaly in catalogue form. A metric
// HELIOS defines is named in the reader's words and its values carry their
// unit; any other metric keeps its name and bare numbers.
func summarizeAnomalyPhrase(a model.Anomaly) *model.Phrase {
	current, currentValue := metricValueArg(a.Metric, "current", a.Current)
	if a.Baseline == 0 {
		return model.Say("say.anomaly.noBaseline",
			"subject", a.Subject, "metric", metricName(a.Metric), current, currentValue,
			"deviation", math.Abs(a.Deviation), "unit", "@say.unit."+a.Unit)
	}
	baseline, baselineValue := metricValueArg(a.Metric, "baseline", a.Baseline)
	if a.Unit == UnitRatio {
		// A ratio detector's deviation is the departure measured against the
		// baseline, which ratio_x already says; the three ratio detectors do
		// not even agree whether it is a multiple or a change, so printing it
		// beside the multiple read "deviation 1 times" next to "4.6×".
		return model.Say("say.anomaly.ratio",
			"subject", a.Subject, "metric", metricName(a.Metric), current, currentValue,
			"ratio_x", a.Current/a.Baseline, baseline, baselineValue)
	}
	return model.Say("say.anomaly",
		"subject", a.Subject, "metric", metricName(a.Metric), current, currentValue,
		"ratio_x", a.Current/a.Baseline,
		"deviation", math.Abs(a.Deviation), "unit", "@say.unit."+a.Unit,
		baseline, baselineValue)
}

// metricName names a metric HELIOS defines in the reader's words. The raw
// series name (latency_p99) is an identifier, not a word in any language.
func metricName(metric string) string {
	switch model.MetricKind(metric) {
	case model.MetricLatencyP99, model.MetricLatencyP95, model.MetricLatencyP50,
		model.MetricErrorRate, model.MetricRate:
		return model.Term("say.rca.metric." + metric)
	default:
		return metric
	}
}

// metricValueArg is a phrase argument for one of a metric's values. The
// suffix tells the console the unit: latencies are nanoseconds, the error
// rate a share, the rate calls per second. Without it 42.7 ms reads as
// 42709400.
func metricValueArg(metric, name string, v float64) (string, any) {
	switch model.MetricKind(metric) {
	case model.MetricLatencyP99, model.MetricLatencyP95, model.MetricLatencyP50:
		return name + "_ns", v
	case model.MetricErrorRate:
		return name + "_ratio", v
	case model.MetricRate:
		return name + "_rate", v
	default:
		return name, formatValue(v)
	}
}

func summarizeAnomaly(a model.Anomaly) string {
	change := ""
	if a.Baseline != 0 {
		change = fmt.Sprintf(" (%.1f× its baseline)", a.Current/a.Baseline)
	}
	return fmt.Sprintf("%s %s is %s%s, %.1f %s from a baseline of %s",
		a.Subject, a.Metric, formatValue(a.Current), change,
		math.Abs(a.Deviation), a.Unit, formatValue(a.Baseline))
}

// formatValue renders a metric value without pretending to know its unit. The
// unit belongs to the metric and is carried beside it.
func formatValue(v float64) string {
	switch {
	case v == math.Trunc(v) && math.Abs(v) < 1e15:
		return fmt.Sprintf("%.0f", v)
	case math.Abs(v) < 1:
		return fmt.Sprintf("%.4g", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

// ConfirmationSignal is an independent observation that can corroborate an
// anomaly.
//
// Independent is the operative word: a second detector on the same series is
// not a second signal, and treating it as one is how a noisy metric pages
// somebody every night.
type ConfirmationSignal struct {
	At time.Time
	// Family names what kind of signal this is — errors, dependency,
	// saturation, deployment. An anomaly is only confirmed by a family other
	// than its own.
	Family      string
	Subject     string
	Description string
}

// Signal families.
const (
	FamilyLatency    = "latency"
	FamilyErrors     = "errors"
	FamilyDependency = "dependency"
	FamilySaturation = "saturation"
	FamilyDeployment = "deployment"
	FamilyTraffic    = "traffic"
)

// DefaultConfirmationWindow is how close an independent signal has to be.
//
// Ninety seconds is a bucket and a half at the default resolution: wide enough
// that two systems rounding to different minute boundaries still agree, narrow
// enough that an unrelated deploy four minutes later does not confirm anything.
const DefaultConfirmationWindow = 90 * time.Second

// Confirm promotes anomalies that an independent signal agrees with.
//
// Nothing is ever demoted here and nothing is dropped: an unconfirmed anomaly
// is still reported, it is simply reported at a severity that says one
// detector saw it. Filtering it out would mean the first symptom of a real
// incident is invisible until the second one arrives.
func Confirm(anomalies []model.Anomaly, signals []ConfirmationSignal, within time.Duration) []model.Anomaly {
	if within <= 0 {
		within = DefaultConfirmationWindow
	}
	out := make([]model.Anomaly, len(anomalies))
	copy(out, anomalies)

	for i := range out {
		own := FamilyOf(out[i].Metric)
		seen := map[string]struct{}{}
		for _, sig := range signals {
			if sig.Family == own || sig.Family == "" {
				continue
			}
			if sig.At.Sub(out[i].Timestamp).Abs() > within {
				continue
			}
			if _, dup := seen[sig.Family]; dup {
				continue
			}
			seen[sig.Family] = struct{}{}
			out[i].Confirmations = append(out[i].Confirmations, sig.Description)
		}

		switch len(out[i].Confirmations) {
		case 0:
			// Left where the detector count put it: low, or medium when
			// several detectors on the same series agreed.
		case 1:
			out[i].Severity = model.SeverityHigh
		default:
			out[i].Severity = model.SeverityCritical
		}
	}
	return out
}

// FamilyOf maps a metric name onto the signal family it belongs to, so that
// "two latency detectors" cannot be mistaken for two independent signals.
func FamilyOf(metric string) string {
	name := strings.ToLower(metric)
	switch {
	case strings.Contains(name, "error"), strings.Contains(name, "5xx"), strings.Contains(name, "fail"):
		return FamilyErrors
	case strings.Contains(name, "latency"), strings.Contains(name, "duration"), strings.Contains(name, "p95"), strings.Contains(name, "p99"):
		return FamilyLatency
	case strings.Contains(name, "pool"), strings.Contains(name, "cpu"), strings.Contains(name, "memory"),
		strings.Contains(name, "disk"), strings.Contains(name, "saturation"), strings.Contains(name, "connection"):
		return FamilySaturation
	case strings.Contains(name, "lag"), strings.Contains(name, "queue"), strings.Contains(name, "backlog"):
		return FamilySaturation
	case strings.Contains(name, "rate"), strings.Contains(name, "throughput"), strings.Contains(name, "calls"):
		return FamilyTraffic
	case strings.Contains(name, "dependency"), strings.Contains(name, "upstream"), strings.Contains(name, "downstream"):
		return FamilyDependency
	default:
		return metric
	}
}

// --- the arithmetic ---------------------------------------------------------

func trailing(values []float64, i, window int) []float64 {
	from := i - window
	if from < 0 {
		from = 0
	}
	return values[from:i]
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

func meanStdDev(values []float64) (float64, float64) {
	if len(values) < 2 {
		return mean(values), 0
	}
	mu := mean(values)
	var sum float64
	for _, v := range values {
		sum += (v - mu) * (v - mu)
	}
	// The sample variance: the window is a sample of the service's behaviour,
	// not the whole of it.
	return mu, math.Sqrt(sum / float64(len(values)-1))
}

func meanAbsDeviation(values []float64, centre float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += math.Abs(v - centre)
	}
	return sum / float64(len(values))
}

func median(values []float64) float64 { return percentile(values, 0.5) }

func medianAbsoluteDeviation(values []float64, med float64) float64 {
	if len(values) == 0 {
		return 0
	}
	deviations := make([]float64, len(values))
	for i, v := range values {
		deviations[i] = math.Abs(v - med)
	}
	return percentile(deviations, 0.5)
}

// percentile is the nearest-rank percentile over a copy of the values, so a
// caller's slice is never reordered underneath it.
func percentile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
