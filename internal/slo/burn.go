package slo

import (
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Alerting on an error budget is a choice between two failures. A single short
// window pages for a blip that cost a thousandth of the month; a single long
// one stays quiet for hours while the budget drains. The pairs below are the
// standard answer: a long window that says the burn is real, and a short one
// that says it is still happening.

// BurnWindow is one long/short pair and the rate both must exceed.
type BurnWindow struct {
	// Severity is what firing on this pair means. Critical pairs are the ones
	// that will exhaust a 30-day budget in days.
	Severity string
	Long     time.Duration
	Short    time.Duration
	// Factor is the burn rate both windows must exceed. 14.4 over an hour
	// spends a 30-day budget in about two days.
	Factor float64
}

// BurnWindows are the four pairs from the SRE workbook, worst first. They are
// not configurable per SLO on purpose: four pairs cover what four pairs cover,
// and a per-SLO editor for them is a knob nobody turns correctly the first
// time.
var BurnWindows = []BurnWindow{
	{Severity: "critical", Long: time.Hour, Short: 5 * time.Minute, Factor: 14.4},
	{Severity: "critical", Long: 6 * time.Hour, Short: 30 * time.Minute, Factor: 6},
	{Severity: "warning", Long: 24 * time.Hour, Short: 2 * time.Hour, Factor: 3},
	{Severity: "warning", Long: 72 * time.Hour, Short: 6 * time.Hour, Factor: 1},
}

// WindowCounts is what a caller has to supply for one pair: the counts over the
// long window and over the short one.
type WindowCounts struct {
	Long  Counts
	Short Counts
}

// BurnResult is one pair, evaluated.
type BurnResult struct {
	Window BurnWindow
	// LongRate and ShortRate are burn rates, not error rates: an error rate of
	// 0.1% against a 99.9% objective is a burn rate of exactly 1.
	LongRate  float64
	ShortRate float64
	Breached  bool
}

// BurnRate is the error rate of a window expressed against the objective's
// allowance. It is the same arithmetic as Budget.BurnRate, on an arbitrary
// window rather than the objective's own.
func BurnRate(objective Objective, counts Counts) float64 {
	if counts.Total == 0 {
		return 0
	}
	allowance := 1 - objective.Target
	if allowance <= 0 {
		return 0
	}
	return (float64(counts.Bad()) / float64(counts.Total)) / allowance
}

// Evaluate scores every pair it was given counts for.
//
// A pair with no traffic in either window does not breach: a service nobody
// called has broken no promise, and a burn rate over zero requests is a
// division nobody should act on.
func Evaluate(objective Objective, counts map[time.Duration]Counts) []BurnResult {
	results := make([]BurnResult, 0, len(BurnWindows))
	for _, window := range BurnWindows {
		long, hasLong := counts[window.Long]
		short, hasShort := counts[window.Short]
		if !hasLong || !hasShort {
			continue
		}
		result := BurnResult{
			Window:    window,
			LongRate:  round2(BurnRate(objective, long)),
			ShortRate: round2(BurnRate(objective, short)),
		}
		// Both, not either: the long window is the evidence that this is real,
		// and the short one is what stops the alert firing for hours after the
		// incident ended.
		result.Breached = long.Total > 0 && short.Total > 0 &&
			result.LongRate > window.Factor && result.ShortRate > window.Factor
		results = append(results, result)
	}
	return results
}

// Worst returns the breached pair with the highest factor — the most urgent
// statement that is true — and false when none breached. BurnWindows is
// ordered worst first, so this is the first breach in that order.
func Worst(results []BurnResult) (BurnResult, bool) {
	for _, result := range results {
		if result.Breached {
			return result, true
		}
	}
	return BurnResult{}, false
}

// Durations lists every distinct window the pairs need, so a caller can fetch
// each one exactly once rather than eight times.
func Durations() []time.Duration {
	seen := make(map[time.Duration]bool, 2*len(BurnWindows))
	windows := make([]time.Duration, 0, 2*len(BurnWindows))
	for _, window := range BurnWindows {
		for _, duration := range []time.Duration{window.Long, window.Short} {
			if !seen[duration] {
				seen[duration] = true
				windows = append(windows, duration)
			}
		}
	}
	return windows
}

// Describe is the sentence an alert carries: what is burning, how fast, and
// what it costs. It names both windows because "14x over five minutes" and
// "14x for the last hour" are different problems.
func Describe(objective Objective, result BurnResult, budget Budget) string {
	return fmt.Sprintf(
		"%s is burning error budget at %.1fx over %s (%.1fx over %s); %.1f%% of the %d-day budget is left",
		objective.Name,
		result.LongRate, humanWindow(result.Window.Long),
		result.ShortRate, humanWindow(result.Window.Short),
		budget.RemainingFraction*100, objective.WindowDays,
	)
}

// DescribePhrase is Describe in catalogue form, for the console to say in the
// reader's language. The windows are lookbacks, which the console writes out
// in words ("1 soat") rather than as a unit an engineer reads. Past the
// allowance the remainder is negative and a percentage cannot show it, so an
// exhausted budget says how much of it was spent instead.
func DescribePhrase(objective Objective, result BurnResult, budget Budget) *model.Phrase {
	rates := []any{
		"objective", objective.Name,
		"long_x", result.LongRate, "lookback_ns", float64(result.Window.Long),
		"short_x", result.ShortRate, "lookback_short_ns", float64(result.Window.Short),
		"days", objective.WindowDays,
	}
	if budget.RemainingFraction < 0 {
		return model.Say("alert.burn.exhausted", append(rates, "spent_ratio", 1-budget.RemainingFraction)...)
	}
	return model.Say("alert.burn", append(rates, "left_ratio", budget.RemainingFraction)...)
}

func humanWindow(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
}
