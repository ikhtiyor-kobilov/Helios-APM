package causal

import (
	"math"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

var base = time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC)

// seriesOf builds a one-minute-step series, which is the resolution every
// rollup in this codebase uses.
func seriesOf(values ...float64) model.Series {
	s := model.Series{
		Subject:     "payment",
		Metric:      model.MetricLatencyP99,
		StepSeconds: 60,
		Points:      make([]model.SeriesPoint, len(values)),
	}
	for i, v := range values {
		s.Points[i] = model.SeriesPoint{Timestamp: base.Add(time.Duration(i) * time.Minute), Value: v}
	}
	return s
}

func repeat(v float64, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func detectorFired(found []Detection, index int) bool {
	for _, d := range found {
		if d.Index == index {
			return true
		}
	}
	return false
}

func TestZScoreFlagsASpike(t *testing.T) {
	values := append(repeat(100, 20), 900)
	// A little jitter, or the standard deviation is zero and the fallback path
	// is what gets exercised instead of the one under test.
	for i := range values[:20] {
		values[i] += float64(i%3) * 2
	}
	s := seriesOf(values...)

	found := ZScore(s, DetectOptions{Direction: DirectionUp})
	if !detectorFired(found, 20) {
		t.Fatalf("the 9x spike was not flagged: %#v", found)
	}
}

// A flat baseline gives every departure an infinite z-score, which is not a
// number anybody can read. The ratio is the honest statement.
func TestZScoreFallsBackToTheRatioOnAFlatBaseline(t *testing.T) {
	s := seriesOf(append(repeat(100, 20), 900)...)
	found := ZScore(s, DetectOptions{Direction: DirectionUp})
	if !detectorFired(found, 20) {
		t.Fatal("a flat baseline swallowed the spike")
	}
	for _, d := range found {
		if d.Index == 20 && d.Unit != UnitRatio {
			t.Fatalf("unit = %q, want %q on the flat-baseline path", d.Unit, UnitRatio)
		}
	}
}

// The reason MAD exists: one earlier outage inflates the standard deviation
// enough that the next, real problem scores below threshold.
func TestMADSurvivesAnEarlierOutageThatBlindsTheZScore(t *testing.T) {
	values := repeat(100, 30)
	for i := range values {
		values[i] += float64(i%5) * 4 // the jitter every real series has
	}
	for i := 8; i < 12; i++ {
		values[i] = 2000 // the earlier outage, inside every later window
	}
	values[25] = 400 // the real problem: nearly four times normal
	s := seriesOf(values...)

	if !detectorFired(MAD(s, DetectOptions{Direction: DirectionUp}), 25) {
		t.Fatal("MAD missed the second problem")
	}
	if detectorFired(ZScore(s, DetectOptions{Direction: DirectionUp}), 25) {
		t.Skip("the z-score also caught it; this fixture no longer demonstrates the difference")
	}
}

func TestEWMATracksDrift(t *testing.T) {
	// A leak: two milliseconds a minute, for forty minutes.
	values := make([]float64, 40)
	for i := range values {
		values[i] = 100 + float64(i)*2
	}
	// Then a step it should object to.
	values = append(values, 400)
	s := seriesOf(values...)

	if !detectorFired(EWMA(s, DetectOptions{Direction: DirectionUp}), 40) {
		t.Fatal("EWMA missed the step at the end of a drift")
	}
}

func TestRateOfChangeFlagsAStep(t *testing.T) {
	s := seriesOf(append(repeat(40, 10), 78, 83, 89, 94)...)
	found := RateOfChange(s, DetectOptions{Direction: DirectionUp, Jump: 0.5})
	if !detectorFired(found, 10) {
		t.Fatalf("the 40 → 78 step was not flagged: %#v", found)
	}
	// The gentle climb afterwards is not a step.
	if detectorFired(found, 12) {
		t.Fatal("a 7% climb was reported as a step")
	}
}

func TestPercentileFlagsTheWorstBucket(t *testing.T) {
	values := []float64{100, 110, 90, 105, 95, 120, 100, 98, 102, 115, 100, 400}
	if !detectorFired(Percentile(seriesOf(values...), DetectOptions{Direction: DirectionUp}), 11) {
		t.Fatal("the worst bucket by a factor of three was not flagged")
	}
}

// A daily shape is not an incident every morning.
func TestSeasonalIgnoresTheShapeAndCatchesTheSpike(t *testing.T) {
	const season = 12
	shape := []float64{50, 60, 90, 140, 200, 260, 300, 260, 200, 140, 90, 60}
	var values []float64
	for cycle := 0; cycle < 4; cycle++ {
		values = append(values, shape...)
	}
	s := seriesOf(values...)

	opts := DetectOptions{Direction: DirectionUp, SeasonLength: season}
	for _, d := range Seasonal(s, opts) {
		t.Fatalf("a purely seasonal series produced an anomaly at index %d", d.Index)
	}

	// The same series with one bucket four times its seasonal expectation.
	values[40] = shape[4] * 4
	if !detectorFired(Seasonal(seriesOf(values...), opts), 40) {
		t.Fatal("a 4x departure from the seasonal expectation was not flagged")
	}
}

func TestDetectMergesConsecutiveBucketsIntoOneEpisode(t *testing.T) {
	values := repeat(100, 20)
	values = append(values, 900, 950, 920, 880)
	anomalies := Detect(seriesOf(values...), DetectOptions{Direction: DirectionUp, Service: "payment"})

	if len(anomalies) != 1 {
		t.Fatalf("got %d anomalies, want one episode: %#v", len(anomalies), anomalies)
	}
	a := anomalies[0]
	if !a.Timestamp.Equal(base.Add(20 * time.Minute)) {
		t.Fatalf("episode starts at %s, want the first breaching bucket", a.Timestamp)
	}
	// At least the two buckets that breached before the trailing window
	// absorbed the new level. The exact count is a property of the detectors;
	// that it is one episode rather than several is the property under test.
	if a.DurationSeconds < 2*60 {
		t.Fatalf("duration = %v seconds, want the buckets the episode covered", a.DurationSeconds)
	}
	if a.Current < 900 {
		t.Fatalf("the episode reports %v, want its worst bucket", a.Current)
	}
	if a.Summary == "" {
		t.Fatal("an anomaly with no sentence cannot go on a timeline")
	}
	// The same sentence for the console, carried onto the timeline event.
	if a.SummaryPhrase == nil || a.SummaryPhrase.Key != "say.anomaly" {
		t.Fatalf("phrase = %+v, want say.anomaly", a.SummaryPhrase)
	}
	if a.SummaryPhrase.Args["unit"] != "@say.unit."+a.Unit || a.SummaryPhrase.Args["ratio_x"] == nil {
		t.Errorf("args = %v, want the unit as a term and the ratio to the baseline", a.SummaryPhrase.Args)
	}
	if event := a.Event(); event.MessagePhrase != a.SummaryPhrase {
		t.Errorf("event phrase = %+v, want the anomaly's", event.MessagePhrase)
	}
}

func TestAnAnomalyWithNoBaselineSaysNoRatio(t *testing.T) {
	phrase := summarizeAnomalyPhrase(model.Anomaly{Subject: "checkout", Metric: "rate", Current: 4, Unit: "ratio"})
	if phrase.Key != "say.anomaly.noBaseline" {
		t.Fatalf("key = %q, want say.anomaly.noBaseline: a ratio to zero is not a number", phrase.Key)
	}
}

// latency_p99 is an identifier and 42709400 is nanoseconds: the phrase names
// the metric as a term and hands the console the unit in the argument's name,
// so it can say "p99 latency is 42.7 ms".
func TestAnAnomalyOnAHeliosMetricSaysItsNameAndUnit(t *testing.T) {
	cases := []struct {
		metric, current, baseline string
	}{
		{"latency_p99", "current_ns", "baseline_ns"},
		{"latency_p50", "current_ns", "baseline_ns"},
		{"error_rate", "current_ratio", "baseline_ratio"},
		{"rate", "current_rate", "baseline_rate"},
	}
	for _, c := range cases {
		phrase := summarizeAnomalyPhrase(model.Anomaly{
			Subject: "checkout", Metric: c.metric, Current: 42709400, Baseline: 9300000, Deviation: -12.7, Unit: "sigma",
		})
		if phrase.Args["metric"] != model.Term("say.rca.metric."+c.metric) {
			t.Errorf("%s: metric = %v, want the term", c.metric, phrase.Args["metric"])
		}
		if phrase.Args[c.current] != 42709400.0 || phrase.Args[c.baseline] != 9300000.0 {
			t.Errorf("%s: args = %v, want raw values under %s and %s", c.metric, phrase.Args, c.current, c.baseline)
		}
		if _, bare := phrase.Args["current"]; bare {
			t.Errorf("%s: a unitless current beside %s would print the raw number", c.metric, c.current)
		}
		if phrase.Args["deviation"] != 12.7 {
			t.Errorf("%s: deviation = %v, want its size", c.metric, phrase.Args["deviation"])
		}
	}
}

// A ratio detector's deviation repeats the multiple, and is computed two ways
// across the detectors: the phrase says the multiple once.
func TestARatioAnomalySaysTheMultipleOnce(t *testing.T) {
	phrase := summarizeAnomalyPhrase(model.Anomaly{
		Subject: "checkout", Metric: "latency_p99", Current: 46e6, Baseline: 10e6, Deviation: 3.6, Unit: UnitRatio,
	})
	if phrase.Key != "say.anomaly.ratio" {
		t.Fatalf("key = %q, want say.anomaly.ratio", phrase.Key)
	}
	if phrase.Args["ratio_x"] != 4.6 {
		t.Errorf("ratio_x = %v, want 4.6", phrase.Args["ratio_x"])
	}
	if _, ok := phrase.Args["deviation"]; ok {
		t.Errorf("args = %v: a ratio deviation beside the multiple says it twice", phrase.Args)
	}
}

// A metric HELIOS does not define has no known unit: its name and numbers are
// shown as they came.
func TestAnAnomalyOnAnOtherMetricKeepsItsNameAndNumbers(t *testing.T) {
	phrase := summarizeAnomalyPhrase(model.Anomaly{
		Subject: "orders", Metric: "queue_depth", Current: 1500, Baseline: 300, Deviation: 4.2, Unit: "sigma",
	})
	if phrase.Args["metric"] != "queue_depth" {
		t.Errorf("metric = %v, want the series name", phrase.Args["metric"])
	}
	if phrase.Args["current"] != formatValue(1500) || phrase.Args["baseline"] != formatValue(300) {
		t.Errorf("args = %v, want the formatted numbers", phrase.Args)
	}
}

// Two problems eleven minutes apart are two anomalies, not one episode with a
// hole in it.
func TestDetectSplitsSeparatedEpisodes(t *testing.T) {
	values := append(repeat(100, 20), 900)
	values = append(values, repeat(100, 10)...)
	values = append(values, 900)

	anomalies := Detect(seriesOf(values...), DetectOptions{Direction: DirectionUp})
	if len(anomalies) != 2 {
		t.Fatalf("got %d anomalies, want two: %#v", len(anomalies), anomalies)
	}
	if !anomalies[0].Timestamp.Before(anomalies[1].Timestamp) {
		t.Fatal("episodes are out of order")
	}
}

// One detector is one opinion. Nothing reaches a severity anybody is paged for
// without an independent signal, however large the deviation.
func TestDetectNeverExceedsMediumWithoutConfirmation(t *testing.T) {
	values := append(repeat(100, 20), 100000)
	for _, a := range Detect(seriesOf(values...), DetectOptions{Direction: DirectionUp}) {
		if a.Severity.AtLeast(model.SeverityHigh) {
			t.Fatalf("an unconfirmed anomaly reached %s", a.Severity)
		}
	}
}

func TestDetectNeedsHistory(t *testing.T) {
	if got := Detect(seriesOf(1, 2, 3), DetectOptions{}); got != nil {
		t.Fatalf("Detect over three points = %#v, want nothing: there is no baseline", got)
	}
}

func TestConfirmPromotesOnIndependentSignals(t *testing.T) {
	at := base.Add(20 * time.Minute)
	anomaly := model.Anomaly{
		Subject: "payment", Metric: "latency_p99", Timestamp: at,
		Severity: model.SeverityLow,
	}

	// A second latency signal is not a second opinion.
	same := Confirm([]model.Anomaly{anomaly}, []ConfirmationSignal{
		{At: at, Family: FamilyLatency, Description: "another latency detector"},
	}, 0)
	if same[0].Severity != model.SeverityLow {
		t.Fatalf("severity = %s after a same-family signal, want it unchanged", same[0].Severity)
	}

	one := Confirm([]model.Anomaly{anomaly}, []ConfirmationSignal{
		{At: at.Add(30 * time.Second), Family: FamilyErrors, Description: "error rate rose to 7.8%"},
	}, 0)
	if one[0].Severity != model.SeverityHigh {
		t.Fatalf("severity = %s after one independent signal, want high", one[0].Severity)
	}
	if len(one[0].Confirmations) != 1 {
		t.Fatalf("confirmations = %#v", one[0].Confirmations)
	}

	two := Confirm([]model.Anomaly{anomaly}, []ConfirmationSignal{
		{At: at, Family: FamilyErrors, Description: "error rate rose"},
		{At: at, Family: FamilyDeployment, Description: "order@v2.8.1 deployed two minutes earlier"},
	}, 0)
	if two[0].Severity != model.SeverityCritical {
		t.Fatalf("severity = %s after two independent signals, want critical", two[0].Severity)
	}
}

func TestConfirmIgnoresDistantSignals(t *testing.T) {
	at := base.Add(20 * time.Minute)
	anomaly := model.Anomaly{Metric: "latency_p99", Timestamp: at, Severity: model.SeverityLow}
	out := Confirm([]model.Anomaly{anomaly}, []ConfirmationSignal{
		{At: at.Add(10 * time.Minute), Family: FamilyDeployment, Description: "an unrelated deploy"},
	}, 0)
	if out[0].Severity != model.SeverityLow || len(out[0].Confirmations) != 0 {
		t.Fatalf("a signal ten minutes away confirmed something: %#v", out[0])
	}
}

func TestFamilyOf(t *testing.T) {
	cases := map[string]string{
		"latency_p99":                FamilyLatency,
		"error_rate":                 FamilyErrors,
		"db.pool.connections.active": FamilySaturation,
		"kafka.consumer.lag":         FamilySaturation,
		"calls_per_sec":              FamilyTraffic,
	}
	for metric, want := range cases {
		if got := FamilyOf(metric); got != want {
			t.Errorf("FamilyOf(%q) = %q, want %q", metric, got, want)
		}
	}
}

func TestPercentileDoesNotReorderTheCaller(t *testing.T) {
	values := []float64{3, 1, 2}
	percentile(values, 0.5)
	if values[0] != 3 {
		t.Fatalf("percentile sorted the caller's slice: %#v", values)
	}
}

func TestMeanStdDev(t *testing.T) {
	mu, sigma := meanStdDev([]float64{2, 4, 4, 4, 5, 5, 7, 9})
	if math.Abs(mu-5) > 1e-9 {
		t.Fatalf("mean = %v, want 5", mu)
	}
	// The sample standard deviation of that set, not the population's 2.
	if math.Abs(sigma-2.13809) > 1e-4 {
		t.Fatalf("sigma = %v, want the sample standard deviation", sigma)
	}
}
