package alerting_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
)

func at(minutes int) time.Time {
	return time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
}

func thresholdRule() alerting.Rule {
	return alerting.Rule{
		ID: 1, Name: "checkout p99", Kind: alerting.KindThreshold,
		Service: "checkout", Environment: "production", Severity: alerting.SeverityWarning,
		Enabled: true, For: 5 * time.Minute,
		Definition: alerting.Definition{
			Metric: alerting.MetricLatencyP99, Comparator: alerting.Above,
			Threshold: float64(500 * time.Millisecond),
		},
	}
}

func TestThresholdFiresOnlyAfterItsForDuration(t *testing.T) {
	rule := thresholdRule()
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}

	// First evaluation: the condition holds, but a spike is not a problem.
	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	if decision.State.Phase != alerting.PhasePending {
		t.Fatalf("phase = %q, want pending", decision.State.Phase)
	}
	if decision.Notify != alerting.NotifyNone {
		t.Fatalf("notify = %q; a single breaching evaluation must not page anybody", decision.Notify)
	}

	// Four minutes in: still pending.
	decision = rule.Step(decision.State, rule.Evaluate(breaching, at(4)), at(4))
	if decision.Notify != alerting.NotifyNone {
		t.Fatalf("notify = %q at four minutes, want none", decision.Notify)
	}

	// Five minutes: it has held long enough.
	decision = rule.Step(decision.State, rule.Evaluate(breaching, at(5)), at(5))
	if decision.State.Phase != alerting.PhaseFiring || decision.Notify != alerting.NotifyFiring {
		t.Fatalf("phase = %q notify = %q, want firing", decision.State.Phase, decision.Notify)
	}
	if decision.State.Summary == "" {
		t.Error("a firing alert with no summary is a message that says nothing")
	}
}

func TestFiringIsAnnouncedOnceHoweverOftenItIsEvaluated(t *testing.T) {
	rule := thresholdRule()
	rule.For = 0
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}

	state := alerting.State{}
	notifications := 0
	for minute := 0; minute < 20; minute++ {
		decision := rule.Step(state, rule.Evaluate(breaching, at(minute)), at(minute))
		state = decision.State
		if decision.Notify != alerting.NotifyNone {
			notifications++
		}
	}
	if notifications != 1 {
		t.Fatalf("%d notifications for one continuous problem, want 1", notifications)
	}
}

func TestResolutionIsAnnouncedAndClearsTheAcknowledgement(t *testing.T) {
	rule := thresholdRule()
	rule.For = 0
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(100 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	acked := decision.State.Acknowledge("ikhtiyor", at(1))
	if acked.AcknowledgedAt == nil {
		t.Fatal("Acknowledge did not record anything")
	}

	decision = rule.Step(acked, rule.Evaluate(quiet, at(2)), at(2))
	if decision.State.Phase != alerting.PhaseResolved || decision.Notify != alerting.NotifyResolved {
		t.Fatalf("phase = %q notify = %q, want resolved", decision.State.Phase, decision.Notify)
	}
	if decision.State.AcknowledgedAt != nil {
		t.Error("the acknowledgement must not survive resolution: the next firing is a new problem")
	}
}

func TestPendingThatRecoversTellsNobody(t *testing.T) {
	rule := thresholdRule()
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(50 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(1)), at(1))

	if decision.Notify != alerting.NotifyNone {
		t.Fatalf("notify = %q; nothing was ever announced, so there is no recovery to announce", decision.Notify)
	}
	if decision.State.Phase != alerting.PhaseOK {
		t.Errorf("phase = %q, want ok", decision.State.Phase)
	}
}

func TestEscalationOnlyForAnUnacknowledgedAlertAndOnlyOnce(t *testing.T) {
	rule := thresholdRule()
	rule.For = 0
	rule.EscalateAfter = 10 * time.Minute
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}

	state := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0)).State

	escalations := 0
	for minute := 1; minute <= 30; minute++ {
		decision := rule.Step(state, rule.Evaluate(breaching, at(minute)), at(minute))
		state = decision.State
		if decision.Notify == alerting.NotifyEscalation {
			escalations++
		}
	}
	if escalations != 1 {
		t.Fatalf("%d escalations, want exactly 1", escalations)
	}

	// And an acknowledged alert never escalates.
	acked := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0)).State
	acked = acked.Acknowledge("ikhtiyor", at(1))
	for minute := 1; minute <= 30; minute++ {
		decision := rule.Step(acked, rule.Evaluate(breaching, at(minute)), at(minute))
		acked = decision.State
		if decision.Notify == alerting.NotifyEscalation {
			t.Fatal("an acknowledged alert escalated: somebody is already on it")
		}
	}
}

func TestThresholdIgnoresASeriesWithNoData(t *testing.T) {
	rule := thresholdRule()
	rule.Definition.Comparator = alerting.Below
	rule.Definition.Metric = alerting.MetricRate
	rule.Definition.Threshold = 1

	breach := rule.Evaluate(alerting.Sample{Service: "checkout", Missing: true}, at(0))
	if breach.Firing {
		t.Error("a quiet Sunday is not an outage; heartbeat rules exist for absence")
	}
}

func TestBaselineDeviationNeedsAModel(t *testing.T) {
	rule := alerting.Rule{
		ID: 2, Name: "unusual", Kind: alerting.KindBaselineDeviation,
		Definition: alerting.Definition{Metric: alerting.MetricLatencyP99, Sigma: 3},
	}

	if breach := rule.Evaluate(alerting.Sample{Value: 100}, at(0)); breach.Firing {
		t.Error("fired with no baseline fitted: the prediction it compared against does not exist")
	}

	sample := alerting.Sample{Value: 400, Baseline: &alerting.Band{Expected: 100, StdDev: 50}}
	if breach := rule.Evaluate(sample, at(0)); !breach.Firing {
		t.Error("six sigma above the prediction did not fire")
	}
	sample.Value = 180
	if breach := rule.Evaluate(sample, at(0)); breach.Firing {
		t.Error("1.6 sigma fired at a threshold of 3")
	}
}

// A p99 of 35 calls is the slowest of them. On prod (incident 77, onatili,
// 2026-11-26) one 53ms request among ~35 in five minutes read as "+7.9σ",
// held the five-minute For by sitting in the five-minute window, fired and
// resolved 30s later: eight of the fortnight's 43 incidents were this.
func TestAPercentileIsNotJudgedOnTooFewCalls(t *testing.T) {
	baseline := alerting.Rule{
		ID: 2, Name: "unusual", Kind: alerting.KindBaselineDeviation,
		Definition: alerting.Definition{Metric: alerting.MetricLatencyP99, Sigma: 3},
	}
	sample := alerting.Sample{Value: 400, Calls: 35, Baseline: &alerting.Band{Expected: 100, StdDev: 50}}
	breach := baseline.Evaluate(sample, at(0))
	if breach.Firing {
		t.Error("a p99 of 35 calls fired: it is their maximum, not a percentile")
	}
	if breach.Phrase == nil || breach.Phrase.Key != "alert.fewCalls" {
		t.Errorf("phrase = %+v, want alert.fewCalls saying why it was not judged", breach.Phrase)
	}
	sample.Calls = 100
	if !baseline.Evaluate(sample, at(0)).Firing {
		t.Error("100 calls are enough for a p99, and six sigma did not fire")
	}

	threshold := thresholdRule()
	threshold.Definition.Metric = alerting.MetricLatencyP95
	slow := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond), Calls: 19}
	if threshold.Evaluate(slow, at(0)).Firing {
		t.Error("a p95 of 19 calls fired")
	}
	slow.Calls = 20
	if !threshold.Evaluate(slow, at(0)).Firing {
		t.Error("a p95 of 20 calls did not fire")
	}

	// An error rate or a rate is a count, meaningful at any size.
	threshold.Definition.Metric = alerting.MetricErrorRate
	threshold.Definition.Threshold = 0.05
	if !threshold.Evaluate(alerting.Sample{Service: "checkout", Value: 0.5, Calls: 4}, at(0)).Firing {
		t.Error("two failures in four calls did not fire an error-rate rule")
	}
}

func TestHeartbeatFiresOnSilenceButNotOnAServiceThatNeverReported(t *testing.T) {
	rule := alerting.Rule{
		ID: 3, Name: "checkout is alive", Kind: alerting.KindHeartbeat,
		Definition: alerting.Definition{StaleAfterSeconds: 300},
	}

	if breach := rule.Evaluate(alerting.Sample{}, at(0)); breach.Firing {
		t.Error("fired for a service that has never reported: that is a typo in a rule, not an outage")
	}
	if breach := rule.Evaluate(alerting.Sample{LastSeen: at(-2)}, at(0)); breach.Firing {
		t.Error("fired after two minutes of silence with a five minute window")
	}
	breach := rule.Evaluate(alerting.Sample{LastSeen: at(-11)}, at(0))
	if !breach.Firing {
		t.Fatal("eleven minutes of silence did not fire")
	}
	if breach.Summary == "" {
		t.Error("the message must say how long it has been quiet")
	}
}

func TestAKindNobodyEvaluatesIsRefusedRatherThanSilentlyNeverFiring(t *testing.T) {
	rule := alerting.Rule{ID: 4, Kind: alerting.Kind("slo_burn")}
	if breach := rule.Evaluate(alerting.Sample{Value: 1}, at(0)); breach.Err == nil {
		t.Error("an unimplemented kind must report itself; a rule that quietly never fires is worse than none")
	}
}

func TestFingerprintIsStablePerSeriesAndDiffersBetweenThem(t *testing.T) {
	first := alerting.Fingerprint(1, "checkout", "production", "")
	again := alerting.Fingerprint(1, "checkout", "production", "")
	other := alerting.Fingerprint(1, "cart", "production", "")

	if first != again {
		t.Error("the same series produced two fingerprints: every evaluation would be a new alert")
	}
	if first == other {
		t.Error("two services share a fingerprint")
	}
	if len(first) > 32 {
		t.Errorf("fingerprint is %d characters; it has to fit in a 64-byte Telegram callback", len(first))
	}
}
