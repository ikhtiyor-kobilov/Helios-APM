package alerting_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
)

// The two halves of the noise a team learns to ignore: a recovery announced on
// the first good minute of a flapping series, and a firing alert nobody took
// that is never mentioned again.

func TestARecoveryIsAnnouncedOnlyOnceItHasHeld(t *testing.T) {
	rule := thresholdRule()
	rule.For, rule.ResolveAfter = 0, 5*time.Minute
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(100 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	firingSince := decision.State.FiringSince

	// Good for four minutes: still firing, and nobody is told anything.
	for minute := 1; minute <= 4; minute++ {
		decision = rule.Step(decision.State, rule.Evaluate(quiet, at(minute)), at(minute))
		if decision.State.Phase != alerting.PhaseFiring || decision.Notify != alerting.NotifyNone {
			t.Fatalf("minute %d: phase = %q notify = %q, want firing and silent while the recovery is unproven",
				minute, decision.State.Phase, decision.Notify)
		}
	}

	// Five good minutes: now it is over.
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(6)), at(6))
	if decision.State.Phase != alerting.PhaseResolved || decision.Notify != alerting.NotifyResolved {
		t.Fatalf("phase = %q notify = %q, want resolved after five good minutes", decision.State.Phase, decision.Notify)
	}
	if decision.State.FiringSince == nil || !decision.State.FiringSince.Equal(*firingSince) {
		t.Error("the recovery must still say when the problem began")
	}
	if decision.State.ClearSince != nil {
		t.Error("a resolved alert carries no recovery in progress")
	}
}

func TestABreachDuringTheRecoveryRestartsIt(t *testing.T) {
	rule := thresholdRule()
	rule.For, rule.ResolveAfter = 0, 5*time.Minute
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(100 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(1)), at(1))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(4)), at(4))
	// The flap: bad again for a minute. It is the same problem, so no new page.
	decision = rule.Step(decision.State, rule.Evaluate(breaching, at(5)), at(5))
	if decision.Notify != alerting.NotifyNone || decision.State.ClearSince != nil {
		t.Fatalf("notify = %q clear = %v; a flap inside the recovery is the same alert", decision.Notify, decision.State.ClearSince)
	}
	// Good from minute 6: five minutes from there, not from minute 1.
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(6)), at(6))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(10)), at(10))
	if decision.Notify != alerting.NotifyNone {
		t.Fatalf("notify = %q at minute 10; the recovery restarted at minute 6", decision.Notify)
	}
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(11)), at(11))
	if decision.Notify != alerting.NotifyResolved {
		t.Fatalf("notify = %q at minute 11, want resolved", decision.Notify)
	}
}

func TestNoResolveAfterResolvesOnTheFirstGoodEvaluation(t *testing.T) {
	rule := thresholdRule()
	rule.For = 0
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(100 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(1)), at(1))
	if decision.Notify != alerting.NotifyResolved {
		t.Fatalf("notify = %q; a rule that asked for no wait resolves at once", decision.Notify)
	}
}

func TestAnUnacknowledgedAlertIsRepeatedUntilSomebodyTakesIt(t *testing.T) {
	rule := thresholdRule()
	rule.For, rule.RepeatEvery = 0, 4*time.Hour
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	reminders := 0
	for minute := 1; minute <= 9*60; minute++ {
		decision = rule.Step(decision.State, rule.Evaluate(breaching, at(minute)), at(minute))
		if decision.Notify == alerting.NotifyReminder {
			reminders++
		} else if decision.Notify != alerting.NotifyNone {
			t.Fatalf("minute %d: notify = %q, want only reminders", minute, decision.Notify)
		}
	}
	if reminders != 2 {
		t.Fatalf("%d reminders in nine hours every four, want 2", reminders)
	}

	decision.State = decision.State.Acknowledge("ali", at(9*60))
	for minute := 9*60 + 1; minute <= 20*60; minute++ {
		decision = rule.Step(decision.State, rule.Evaluate(breaching, at(minute)), at(minute))
		if decision.Notify != alerting.NotifyNone {
			t.Fatalf("minute %d: notify = %q; somebody has it, the reminders stop", minute, decision.Notify)
		}
	}
}

func TestNoReminderWhileTheAlertIsRecovering(t *testing.T) {
	rule := thresholdRule()
	rule.For, rule.RepeatEvery, rule.ResolveAfter = 0, time.Hour, 10*time.Minute
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}
	quiet := alerting.Sample{Service: "checkout", Value: float64(100 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(55)), at(55))
	decision = rule.Step(decision.State, rule.Evaluate(quiet, at(61)), at(61))
	if decision.Notify != alerting.NotifyNone {
		t.Fatalf("notify = %q; \"still broken\" is false while it has been good for six minutes", decision.Notify)
	}
}

func TestEscalationIsNotDelayedByAReminder(t *testing.T) {
	rule := thresholdRule()
	rule.For, rule.RepeatEvery, rule.EscalateAfter = 0, 15*time.Minute, 15*time.Minute
	breaching := alerting.Sample{Service: "checkout", Value: float64(900 * time.Millisecond)}

	decision := rule.Step(alerting.State{}, rule.Evaluate(breaching, at(0)), at(0))
	decision = rule.Step(decision.State, rule.Evaluate(breaching, at(15)), at(15))
	if decision.Notify != alerting.NotifyEscalation {
		t.Fatalf("notify = %q at fifteen minutes, want the escalation first", decision.Notify)
	}
	decision = rule.Step(decision.State, rule.Evaluate(breaching, at(30)), at(30))
	if decision.Notify != alerting.NotifyReminder {
		t.Fatalf("notify = %q fifteen minutes after the escalation, want a reminder", decision.Notify)
	}
}

// Stopped altogether, on a live shop: no calls, so no slow ones. That is the
// worst it can be, and the message used to say response time was back to normal.
func TestASilentServiceIsNotAnnouncedAsRecovered(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	h.series.services = nil
	*h.clock = h.clock.Add(10 * time.Minute)
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	got := h.sender.all()
	if len(got) != 2 {
		t.Fatalf("%d messages, want the alert and its end", len(got))
	}
	want := "⚠️ checkout: it cannot be measured now"
	if last := got[1]; last.Title != want || !strings.HasPrefix(last.Body, "There is too little data to tell") {
		t.Errorf("message = %q / %q, want %q", last.Title, last.Body, want)
	}
}
