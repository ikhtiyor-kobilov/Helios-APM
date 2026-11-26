package causal

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestBlastRadiusCountsAndLists(t *testing.T) {
	events := []model.SignalEvent{
		{Service: "gateway", Endpoint: "/checkout", TraceID: "t1", Type: model.EventError},
		{Service: "order", Endpoint: "/orders", TraceID: "t1", Type: model.EventTimeout},
		{Service: "payment", Dependency: "postgres", TraceID: "t2", Type: model.EventDBSlowQuery},
	}
	radius := BlastRadius(events, BlastCounts{Traces: 81932, Requests: 120443, Errors: 9823})

	if radius.ServiceCount != 3 || radius.EndpointCount != 2 {
		t.Fatalf("counts = %d services, %d endpoints", radius.ServiceCount, radius.EndpointCount)
	}
	// The counted aggregates win over anything derivable from a sample of
	// events: the store counted the whole window and the events are a sample.
	if radius.TraceCount != 81932 || radius.ErrorCount != 9823 {
		t.Fatalf("the store's counts were overwritten: %#v", radius)
	}
	if radius.Summary == "" {
		t.Fatal("a blast radius with no sentence cannot lead an incident page")
	}
}

// With no store behind it the errors are counted from the events, and the
// trace and request counts stay zero rather than being invented.
func TestBlastRadiusWithoutCounts(t *testing.T) {
	events := []model.SignalEvent{
		{Service: "order", Type: model.EventError},
		{Service: "order", Type: model.EventTimeout},
	}
	radius := BlastRadius(events, BlastCounts{})
	if radius.ErrorCount != 1 || radius.TimeoutCount != 1 {
		t.Fatalf("counts from events = %#v", radius)
	}
	if radius.RequestCount != 0 {
		t.Fatalf("a request count was invented: %d", radius.RequestCount)
	}
}

func TestBlastRadiusListsAreBounded(t *testing.T) {
	var events []model.SignalEvent
	for i := 0; i < maxListed*3; i++ {
		events = append(events, model.SignalEvent{Service: "svc", Endpoint: string(rune('a'+i%26)) + strings.Repeat("x", i)})
	}
	radius := BlastRadius(events, BlastCounts{})
	if len(radius.Endpoints) > maxListed {
		t.Fatalf("%d endpoints listed, want at most %d", len(radius.Endpoints), maxListed)
	}
	if radius.EndpointCount <= maxListed {
		t.Fatal("the count must be the real cardinality, not the listed one")
	}
}

func TestGradeSeverityIsExplainable(t *testing.T) {
	grade := GradeSeverity(SeverityInput{
		Blast:        model.BlastRadius{ServiceCount: 8, EndpointCount: 34, AffectedUsers: 4000},
		ErrorRate:    0.078,
		LatencyRatio: 4.2,
		Tier:         0,
	})
	if grade.Level != model.SeverityCritical {
		t.Fatalf("level = %s, want critical for eight services at 7.8%% errors", grade.Level)
	}

	var sum float64
	for _, f := range grade.Factors {
		sum += f.Earned
		if f.Why == "" {
			t.Fatalf("factor %q carries no explanation", f.Factor)
		}
	}
	if diff := sum - grade.Score; diff > 0.11 || diff < -0.11 {
		t.Fatalf("factors sum to %.2f, score is %.2f", sum, grade.Score)
	}
}

// Breadth over depth: one service completely broken is bad, six services
// partly broken usually reaches more customers.
func TestGradeSeverityWeightsBreadth(t *testing.T) {
	deep := GradeSeverity(SeverityInput{
		Blast: model.BlastRadius{ServiceCount: 1, EndpointCount: 2}, ErrorRate: 1.0, Tier: 3,
	})
	wide := GradeSeverity(SeverityInput{
		Blast: model.BlastRadius{ServiceCount: 6, EndpointCount: 30}, ErrorRate: 0.08, Tier: 3,
	})
	if wide.Score <= deep.Score {
		t.Fatalf("wide scored %.1f, deep %.1f", wide.Score, deep.Score)
	}
}

func TestGradeSeverityDropsWhenRecovered(t *testing.T) {
	in := SeverityInput{Blast: model.BlastRadius{ServiceCount: 4}, ErrorRate: 0.05, Tier: 2}
	ongoing := GradeSeverity(in)
	in.Recovered = true
	if recovered := GradeSeverity(in); recovered.Score >= ongoing.Score {
		t.Fatalf("recovered scored %.1f, ongoing %.1f", recovered.Score, ongoing.Score)
	}
}

func TestHealthScoreAndBreakdown(t *testing.T) {
	score := Health(HealthInput{
		Service: "order", SuccessRate: 0.996,
		LatencyP95NS: 220e6, BaselineP95NS: 200e6,
		ErrorRate: 0.004, BaselineErrorRate: 0.003,
		DependencyHealth: 0.95,
	})
	if score.Score < 80 {
		t.Fatalf("a healthy service scored %.1f: %#v", score.Score, score.Factors)
	}
	if len(score.Factors) != 4 {
		t.Fatalf("%d factors, want the four the weights name", len(score.Factors))
	}
	if score.Summary == "" || score.Level == "" {
		t.Fatal("a health score with no level or sentence is a number nobody can act on")
	}
}

// A service with no dependencies is not penalised for the ones it does not
// have: its share is redistributed.
func TestHealthWithoutDependencies(t *testing.T) {
	in := HealthInput{
		Service: "gateway", SuccessRate: 1, LatencyP95NS: 100, BaselineP95NS: 100,
		DependencyHealth: -1,
	}
	score := Health(in)
	if score.Score < 99 {
		t.Fatalf("a perfect service with no dependencies scored %.1f", score.Score)
	}
	for _, f := range score.Factors {
		if f.Name == "dependencies" {
			t.Fatal("a dependency factor was scored for a service with none")
		}
	}
}

// Averages hide episodes: ninety seconds completely down still averages well
// over fifteen minutes.
func TestHealthIsCappedByRecentAnomalies(t *testing.T) {
	in := HealthInput{
		Service: "order", SuccessRate: 0.999, LatencyP95NS: 100, BaselineP95NS: 100,
		DependencyHealth: 1, RecentAnomalies: 3,
	}
	if score := Health(in); score.Score > 70 {
		t.Fatalf("score = %.1f despite three confirmed anomalies", score.Score)
	}
}

func TestDNAReportsWhatLeftItsBand(t *testing.T) {
	steady := []float64{180, 175, 182, 178, 181, 179, 183, 177}
	profile := DNA(DNAInput{
		Service: "payment",
		Measures: []DNAMeasureInput{
			{Name: "p95", Unit: "ns", Reference: steady, Current: 920, Direction: DirectionUp},
			{Name: "error_rate", Unit: "ratio", Reference: []float64{0.004, 0.003, 0.005, 0.004}, Current: 0.072, Direction: DirectionUp},
			{Name: "cpu", Unit: "ratio", Reference: []float64{0.32, 0.30, 0.34, 0.33}, Current: 0.34, Direction: DirectionUp},
		},
	})

	if !profile.Changed {
		t.Fatal("a fivefold latency change was not reported")
	}
	changed := map[string]bool{}
	for _, m := range profile.Measures {
		changed[m.Name] = m.Changed
	}
	if !changed["p95"] || !changed["error_rate"] {
		t.Fatalf("latency and errors should both be outside their bands: %#v", profile.Measures)
	}
	if changed["cpu"] {
		t.Fatal("cpu is inside its band and must not be reported as changed")
	}
	if !strings.Contains(profile.Summary, "changed") {
		t.Fatalf("summary = %q", profile.Summary)
	}
}

// A noisy service must not report a change every afternoon.
func TestDNABandWidensWithNoise(t *testing.T) {
	noisy := []float64{100, 400, 150, 350, 120, 380, 160, 340}
	profile := DNA(DNAInput{Measures: []DNAMeasureInput{
		{Name: "p95", Reference: noisy, Current: 420, Direction: DirectionUp},
	}})
	if profile.Changed {
		t.Fatalf("420 is inside the spread of %v but was reported as a change: %#v", noisy, profile.Measures[0])
	}
}

// A service seen for the first time is not anomalous.
func TestDNAWithNoHistory(t *testing.T) {
	profile := DNA(DNAInput{Measures: []DNAMeasureInput{{Name: "p95", Current: 900}}})
	if profile.Changed {
		t.Fatal("a service with no history was reported as changed")
	}
}

func TestPredictReachesTheCeiling(t *testing.T) {
	pool := seriesOf(71, 78, 83, 89, 94)
	prediction, ok := Predict(pool, 100, PredictOptions{Metric: "pool_utilisation", Service: "order"})
	if !ok {
		t.Fatal("a clean rising trend produced no prediction")
	}
	if prediction.SecondsToCeiling <= 0 || prediction.SecondsToCeiling > 20*60 {
		t.Fatalf("seconds to ceiling = %v, want a few minutes", prediction.SecondsToCeiling)
	}
	if prediction.RSquared < 0.9 {
		t.Fatalf("R² = %.3f on five nearly collinear points", prediction.RSquared)
	}
	if prediction.ReachesAt == nil || prediction.Summary == "" {
		t.Fatalf("prediction is missing its answer: %#v", prediction)
	}
	phrase := prediction.SummaryPhrase
	if phrase == nil || phrase.Key != "say.prediction" {
		t.Fatalf("phrase = %+v, want say.prediction", phrase)
	}
	if phrase.Args["metric"] != "pool_utilisation" || phrase.Args["current"] == nil || phrase.Args["ceiling"] != formatValue(100) {
		t.Errorf("args = %v, want the series name and its numbers as they came", phrase.Args)
	}
	// What was measured, not when it will arrive: the first point, the time
	// the points cover and the rise per hour.
	if _, forecast := phrase.Args["gap_ns"]; forecast {
		t.Errorf("args = %v: the sentence says the time to the ceiling, a forecast", phrase.Args)
	}
	if phrase.Args["first"] != formatValue(71) || prediction.First != 71 || prediction.Since == nil {
		t.Errorf("first = %v (%v, since %v), want the window's first point, 71",
			phrase.Args["first"], prediction.First, prediction.Since)
	}
	if span, _ := phrase.Args["span_ns"].(float64); span != float64(4*time.Minute) {
		t.Errorf("span_ns = %v, want the four minutes the five points cover", phrase.Args["span_ns"])
	}
	if phrase.Args["rise"] == nil {
		t.Errorf("args = %v, want the rise per hour", phrase.Args)
	}
}

// A latency prediction carries nanoseconds the console can name in ms.
func TestPredictOnALatencySaysItsUnit(t *testing.T) {
	ms := func(v float64) float64 { return v * 1e6 }
	latency := seriesOf(ms(71), ms(78), ms(83), ms(89), ms(94))
	prediction, ok := Predict(latency, ms(100), PredictOptions{Metric: "latency_p99", Service: "order"})
	if !ok {
		t.Fatal("a clean rising latency produced no prediction")
	}
	args := prediction.SummaryPhrase.Args
	if args["metric"] != model.Term("say.rca.metric.latency_p99") {
		t.Errorf("metric = %v, want the term", args["metric"])
	}
	if args["ceiling_ns"] != ms(100) || args["current_ns"] == nil {
		t.Errorf("args = %v, want current_ns and ceiling_ns", args)
	}
}

// A confident number extrapolated from noise is worse than silence.
func TestPredictRefusesAPoorFit(t *testing.T) {
	noise := seriesOf(40, 95, 12, 88, 30, 91, 20)
	if _, ok := Predict(noise, 100, PredictOptions{}); ok {
		t.Fatal("a prediction was made from noise")
	}
}

func TestPredictRefusesFlatFallingAndArrivedSeries(t *testing.T) {
	if _, ok := Predict(seriesOf(50, 50, 50, 50), 100, PredictOptions{}); ok {
		t.Fatal("a flat series produced a prediction")
	}
	if _, ok := Predict(seriesOf(90, 80, 70, 60), 100, PredictOptions{}); ok {
		t.Fatal("a falling series produced a prediction")
	}
	if _, ok := Predict(seriesOf(80, 90, 100, 110), 100, PredictOptions{}); ok {
		t.Fatal("a series already past the ceiling produced a prediction rather than an anomaly")
	}
}

func TestExplainOpensWithWhatChanged(t *testing.T) {
	dna := DNA(DNAInput{
		Service: "payment",
		Measures: []DNAMeasureInput{
			{Name: "error rate", Reference: []float64{0.003, 0.003, 0.004, 0.003}, Current: 0.081, Direction: DirectionUp},
			{Name: "p95 latency", Reference: []float64{220, 218, 224, 221}, Current: 2800, Direction: DirectionUp},
		},
	})
	explanation := Explain(ExplainInput{
		Subject:  "payment",
		DNA:      &dna,
		Chain:    []string{"postgres", "payment", "order", "gateway"},
		FirstBad: "postgres slowed at 10:42:03",
		TopIssue: &model.Issue{Service: "payment", Exception: "TimeoutError", OccurrenceCount: 412},
		Share:    0.82,
	})

	if len(explanation.Reasons) < 4 {
		t.Fatalf("%d reasons: %#v", len(explanation.Reasons), explanation.Reasons)
	}
	// The first line must be a measurement, not an opinion about one.
	if !strings.Contains(explanation.Reasons[0], "changed from") {
		t.Fatalf("first reason = %q, want what changed and from what", explanation.Reasons[0])
	}
	if !strings.Contains(explanation.Reasons[len(explanation.Reasons)-1], "→") {
		t.Fatalf("last reason = %q, want the propagation", explanation.Reasons[len(explanation.Reasons)-1])
	}
}

func TestExplainWithNothingToSay(t *testing.T) {
	explanation := Explain(ExplainInput{Subject: "order"})
	if len(explanation.Reasons) != 1 || !strings.Contains(explanation.Reasons[0], "Nothing measurable") {
		t.Fatalf("reasons = %#v, want one honest sentence", explanation.Reasons)
	}
}

func TestExplainIsBounded(t *testing.T) {
	dna := DNA(DNAInput{Measures: []DNAMeasureInput{
		{Name: "a", Reference: []float64{1, 1, 1, 1}, Current: 100, Direction: DirectionUp},
		{Name: "b", Reference: []float64{1, 1, 1, 1}, Current: 90, Direction: DirectionUp},
		{Name: "c", Reference: []float64{1, 1, 1, 1}, Current: 80, Direction: DirectionUp},
	}})
	explanation := Explain(ExplainInput{
		Subject: "x", DNA: &dna, FirstBad: "something", Chain: []string{"a", "b"},
		TopIssue: &model.Issue{Service: "x"}, Blast: &model.BlastRadius{ServiceCount: 4},
	})
	if len(explanation.Reasons) > maxReasons {
		t.Fatalf("%d reasons, want at most %d", len(explanation.Reasons), maxReasons)
	}
}

func TestLeastSquares(t *testing.T) {
	slope, intercept, r2, ok := leastSquares([]float64{0, 1, 2, 3}, []float64{1, 3, 5, 7})
	if !ok || slope != 2 || intercept != 1 || r2 < 0.999 {
		t.Fatalf("fit = %v·x + %v, R² = %v", slope, intercept, r2)
	}
	if _, _, _, ok := leastSquares([]float64{5, 5, 5}, []float64{1, 2, 3}); ok {
		t.Fatal("a vertical line was fitted")
	}
}

func TestSaturating(t *testing.T) {
	if got := saturating(0.05, 0.10); got != 0.5 {
		t.Fatalf("saturating(0.05, 0.10) = %v, want 0.5", got)
	}
	if got := saturating(0.60, 0.10); got != 1 {
		t.Fatalf("a measurement past the full mark = %v, want 1", got)
	}
}

func TestFormatGap(t *testing.T) {
	cases := map[time.Duration]string{
		20 * time.Millisecond: "20ms",
		45 * time.Second:      "45s",
		4 * time.Minute:       "4m",
	}
	for d, want := range cases {
		if got := formatGap(d); got != want {
			t.Errorf("formatGap(%s) = %q, want %q", d, got, want)
		}
	}
}

// The score falls back to a fixed estate when the window's services were not
// counted; that number was never measured, so no sentence prints it.
func TestSeverityNamesTheServiceTotalOnlyWhenItWasCounted(t *testing.T) {
	affected := func(grade model.IncidentSeverity) model.SeverityBreakdown {
		for _, f := range grade.Factors {
			if f.Factor == "affected_services" {
				return f
			}
		}
		t.Fatal("no affected_services factor")
		return model.SeverityBreakdown{}
	}

	counted := affected(GradeSeverity(SeverityInput{Blast: model.BlastRadius{ServiceCount: 2}, TotalServices: 7, Tier: -1}))
	if counted.Why != "2 of the 7 services in this window are affected" || counted.WhyPhrase.Key != "say.severityWhy.services" || counted.WhyPhrase.Args["total"] != 7 {
		t.Errorf("counted: %q %+v", counted.Why, counted.WhyPhrase)
	}

	uncounted := affected(GradeSeverity(SeverityInput{Blast: model.BlastRadius{ServiceCount: 2}, Tier: -1}))
	if strings.Contains(uncounted.Why, "10") || uncounted.WhyPhrase.Key != "say.severityWhy.servicesUncounted" || uncounted.WhyPhrase.Args["total"] != nil {
		t.Errorf("uncounted: %q %+v, want no total", uncounted.Why, uncounted.WhyPhrase)
	}
}
