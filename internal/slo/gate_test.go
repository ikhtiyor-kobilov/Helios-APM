package slo

import (
	"strings"
	"testing"
	"time"
)

// healthy is a reading whose every window burns at the given rate.
func readingAt(objective Objective, rate float64) GateReading {
	counts := map[time.Duration]Counts{objective.Window(): countsAtRate(rate)}
	for _, d := range Durations() {
		counts[d] = countsAtRate(rate)
	}
	return GateReading{Objective: objective, Counts: counts}
}

func TestGateAllowsAHealthyService(t *testing.T) {
	got := Gate([]GateReading{readingAt(availability(), 0.2)}, false)
	if got.Decision != GateAllow {
		t.Fatalf("decision = %s, want allow (%v)", got.Decision, got.Reasons)
	}
	if len(got.Objectives) != 1 || got.Objectives[0].Decision != GateAllow {
		t.Fatalf("objectives = %+v", got.Objectives)
	}
}

func TestGateBlocksASpentBudget(t *testing.T) {
	objective := availability()
	reading := readingAt(objective, 0.5)
	// The month is overspent, though nothing is burning right now: a deploy is
	// exactly the risk the policy says this service can no longer take.
	reading.Counts[objective.Window()] = countsAtRate(1.2)

	got := Gate([]GateReading{reading}, false)
	if got.Decision != GateBlock {
		t.Fatalf("decision = %s, want block", got.Decision)
	}
	if !strings.Contains(strings.Join(got.Reasons, " "), "budget is spent") {
		t.Fatalf("reasons = %v, want the spent budget named", got.Reasons)
	}
}

func TestGateBlocksACriticalBurn(t *testing.T) {
	// 20x over the hour and the last five minutes: an incident is under way,
	// and shipping into it muddies both the incident and the deploy.
	got := Gate([]GateReading{readingAt(availability(), 20)}, false)
	if got.Decision != GateBlock {
		t.Fatalf("decision = %s, want block", got.Decision)
	}
}

func TestGateWarnsOnALowBudget(t *testing.T) {
	objective := availability()
	reading := readingAt(objective, 0.2)
	reading.Counts[objective.Window()] = countsAtRate(0.85) // 15% left

	got := Gate([]GateReading{reading}, false)
	if got.Decision != GateWarn {
		t.Fatalf("decision = %s, want warn (%v)", got.Decision, got.Reasons)
	}
}

func TestGateWarnsOnAWarningBurn(t *testing.T) {
	objective := availability()
	reading := readingAt(objective, 0.2)
	reading.Counts[24*time.Hour] = countsAtRate(4)
	reading.Counts[2*time.Hour] = countsAtRate(4)

	if got := Gate([]GateReading{reading}, false); got.Decision != GateWarn {
		t.Fatalf("decision = %s, want warn", got.Decision)
	}
}

func TestGateTakesTheWorstObjective(t *testing.T) {
	latency := availability()
	latency.Name, latency.Kind, latency.LatencyThresholdMs = "checkout latency", KindLatency, 500

	got := Gate([]GateReading{readingAt(availability(), 0.2), readingAt(latency, 20)}, false)
	if got.Decision != GateBlock {
		t.Fatalf("decision = %s, want block", got.Decision)
	}
	if got.Objectives[0].Name != "checkout latency" {
		t.Fatalf("worst objective should come first, got %q", got.Objectives[0].Name)
	}
}

func TestGateLetsARollbackThrough(t *testing.T) {
	// A rollback is how a burning service gets fixed; blocking it would make
	// the gate part of the outage.
	got := Gate([]GateReading{readingAt(availability(), 20)}, true)
	if got.Decision != GateAllow {
		t.Fatalf("decision = %s, want allow for a rollback", got.Decision)
	}
	if len(got.Reasons) == 0 {
		t.Fatal("a rollback let through a block should still say what it overrode")
	}
}

func TestGateWithoutObjectivesAllowsAndSaysSo(t *testing.T) {
	got := Gate(nil, false)
	if got.Decision != GateAllow || len(got.Reasons) == 0 {
		t.Fatalf("got %+v, want allow with a reason", got)
	}
}

func TestGateIgnoresAnIdleService(t *testing.T) {
	// Nobody called it: no promise broken, nothing to judge.
	objective := availability()
	reading := GateReading{Objective: objective, Counts: map[time.Duration]Counts{}}
	if got := Gate([]GateReading{reading}, false); got.Decision != GateAllow {
		t.Fatalf("decision = %s, want allow", got.Decision)
	}
}
