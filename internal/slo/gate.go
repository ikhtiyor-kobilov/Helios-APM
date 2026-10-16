package slo

import (
	"fmt"
	"sort"
	"time"
)

// The deploy gate is the error budget policy made executable.
//
// An error budget is only worth tracking if spending it changes what a team
// does, and the one decision it is meant to change is "ship now?". A pipeline
// asks before it deploys; the answer is the worst of the service's objectives,
// with the numbers behind it, so the job log tells whoever reads it why.
//
// Three answers, not two: a warning lets a pipeline go ahead loudly (a merge
// request comment, a yellow job) without a person having to override a hard
// stop for a budget that is merely low.

// GateDecision is the gate's answer.
type GateDecision string

const (
	GateAllow GateDecision = "allow"
	GateWarn  GateDecision = "warn"
	GateBlock GateDecision = "block"
)

// lowBudgetFraction is where a budget counts as nearly spent. A quarter of a
// month's allowance is one bad afternoon away from zero.
const lowBudgetFraction = 0.25

// GateReading is one objective and its counts over its own window and every
// burn window (see Durations).
type GateReading struct {
	Objective Objective
	Counts    map[time.Duration]Counts
}

// GateObjective is one objective's part of the verdict.
type GateObjective struct {
	ID                int64        `json:"id"`
	Name              string       `json:"name"`
	Decision          GateDecision `json:"decision"`
	RemainingFraction float64      `json:"remaining_fraction"`
	// BurnRate is the last hour's, the rate a deploy would land in.
	BurnRate float64  `json:"burn_rate"`
	Reasons  []string `json:"reasons,omitempty"`
}

// GateResult is the verdict for a service.
type GateResult struct {
	Decision   GateDecision    `json:"decision"`
	Reasons    []string        `json:"reasons"`
	Objectives []GateObjective `json:"objectives"`
}

var gateRank = map[GateDecision]int{GateAllow: 0, GateWarn: 1, GateBlock: 2}

// Gate judges a deploy against every reading. A rollback is judged too, so
// the answer still says what is wrong, but it is always let through: rolling
// back is how a burning service is fixed, and a gate that refuses it becomes
// part of the outage.
func Gate(readings []GateReading, rollback bool) GateResult {
	result := GateResult{Decision: GateAllow, Reasons: []string{}, Objectives: []GateObjective{}}
	if len(readings) == 0 {
		result.Reasons = append(result.Reasons, "no objective covers this service, so there is no budget to protect")
		return result
	}

	for _, reading := range readings {
		judged := judge(reading)
		result.Objectives = append(result.Objectives, judged)
		if gateRank[judged.Decision] > gateRank[result.Decision] {
			result.Decision = judged.Decision
		}
	}
	// Worst first, then the least budget left: the first line of the job log
	// is the one that gets read.
	sort.SliceStable(result.Objectives, func(i, j int) bool {
		a, b := result.Objectives[i], result.Objectives[j]
		if gateRank[a.Decision] != gateRank[b.Decision] {
			return gateRank[a.Decision] > gateRank[b.Decision]
		}
		return a.RemainingFraction < b.RemainingFraction
	})
	for _, objective := range result.Objectives {
		for _, reason := range objective.Reasons {
			result.Reasons = append(result.Reasons, objective.Name+": "+reason)
		}
	}

	if rollback && result.Decision != GateAllow {
		result.Reasons = append([]string{fmt.Sprintf("a rollback is always allowed; without it the gate would %s", result.Decision)}, result.Reasons...)
		result.Decision = GateAllow
	}
	return result
}

func judge(reading GateReading) GateObjective {
	objective := reading.Objective
	budget := Compute(objective, reading.Counts[objective.Window()])
	out := GateObjective{
		ID: objective.ID, Name: objective.Name, Decision: GateAllow,
		RemainingFraction: round2(budget.RemainingFraction),
		BurnRate:          round2(BurnRate(objective, reading.Counts[time.Hour])),
	}
	raise := func(decision GateDecision, reason string) {
		out.Reasons = append(out.Reasons, reason)
		if gateRank[decision] > gateRank[out.Decision] {
			out.Decision = decision
		}
	}

	// A window nobody was served in has spent nothing (Compute says so); only
	// a budget with traffic behind it can be spent.
	switch {
	case budget.Total > 0 && budget.RemainingFraction <= 0:
		raise(GateBlock, fmt.Sprintf("the %d-day error budget is spent (%.0f%% left)", objective.WindowDays, budget.RemainingFraction*100))
	case budget.Total > 0 && budget.RemainingFraction < lowBudgetFraction:
		raise(GateWarn, fmt.Sprintf("only %.0f%% of the %d-day error budget is left", budget.RemainingFraction*100, objective.WindowDays))
	}

	if worst, ok := Worst(Evaluate(objective, reading.Counts)); ok {
		decision := GateWarn
		if worst.Window.Severity == "critical" {
			decision = GateBlock
		}
		raise(decision, fmt.Sprintf("burning error budget at %.1fx over %s (%.1fx over %s)",
			worst.LongRate, humanWindow(worst.Window.Long), worst.ShortRate, humanWindow(worst.Window.Short)))
	}
	return out
}
