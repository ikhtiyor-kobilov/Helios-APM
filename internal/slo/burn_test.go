package slo

import (
	"math"
	"strings"
	"testing"
	"time"
)

// counts returns a window whose bad fraction produces exactly the burn rate
// asked for against a 99.9% objective, so the tests read as rates rather than
// as arithmetic.
func countsAtRate(rate float64) Counts {
	const total = 1_000_000
	bad := uint64(math.Round(rate * 0.001 * total))
	return Counts{Total: total, Good: total - bad}
}

func TestBurnRateIsAnErrorRateAgainstTheAllowance(t *testing.T) {
	objective := availability()

	// 0.1% errors against a 99.9% objective is exactly one budget per window.
	if rate := BurnRate(objective, Counts{Total: 1000, Good: 999}); math.Abs(rate-1) > 1e-9 {
		t.Fatalf("burn rate = %v, want 1", rate)
	}
	if rate := BurnRate(objective, Counts{}); rate != 0 {
		t.Fatalf("burn rate over no requests = %v, want 0", rate)
	}
}

func TestEvaluateNeedsBothWindowsToBreach(t *testing.T) {
	objective := availability()

	// The incident ended: the hour still shows it, the last five minutes are
	// clean. Firing here is how an alert stays up for an hour after recovery.
	over := map[time.Duration]Counts{
		time.Hour:        countsAtRate(20),
		5 * time.Minute:  countsAtRate(0.2),
		6 * time.Hour:    countsAtRate(0.5),
		30 * time.Minute: countsAtRate(0.5),
		24 * time.Hour:   countsAtRate(0.2),
		2 * time.Hour:    countsAtRate(0.2),
		72 * time.Hour:   countsAtRate(0.1),
	}

	for _, result := range Evaluate(objective, over) {
		if result.Breached {
			t.Fatalf("pair %v/%v breached on a recovered incident", result.Window.Long, result.Window.Short)
		}
	}
}

func TestEvaluateBreachesTheCriticalPairOnAHardOutage(t *testing.T) {
	objective := availability()
	burning := map[time.Duration]Counts{
		time.Hour:        countsAtRate(30),
		5 * time.Minute:  countsAtRate(40),
		6 * time.Hour:    countsAtRate(8),
		30 * time.Minute: countsAtRate(35),
		24 * time.Hour:   countsAtRate(2),
		2 * time.Hour:    countsAtRate(30),
		72 * time.Hour:   countsAtRate(0.8),
	}

	results := Evaluate(objective, burning)
	worst, ok := Worst(results)
	if !ok {
		t.Fatal("a 30x burn over an hour and 40x over five minutes must breach")
	}
	// Worst first: the 14.4x pair is the most urgent true statement.
	if worst.Window.Factor != 14.4 || worst.Window.Severity != "critical" {
		t.Fatalf("worst pair = %+v, want the 14.4x critical pair", worst.Window)
	}
}

func TestEvaluateIgnoresAPairWithNoTraffic(t *testing.T) {
	objective := availability()
	// Nothing served in the short window. A burn rate over zero requests is a
	// division nobody should act on.
	idle := map[time.Duration]Counts{
		time.Hour:       countsAtRate(30),
		5 * time.Minute: {},
	}

	for _, result := range Evaluate(objective, idle) {
		if result.Breached {
			t.Fatal("an empty short window must not breach")
		}
	}
}

func TestEvaluateSkipsPairsItWasNotGivenCountsFor(t *testing.T) {
	results := Evaluate(availability(), map[time.Duration]Counts{
		time.Hour:       countsAtRate(30),
		5 * time.Minute: countsAtRate(30),
	})

	if len(results) != 1 {
		t.Fatalf("scored %d pairs, want the one it had counts for", len(results))
	}
}

func TestDurationsListsEachWindowOnce(t *testing.T) {
	windows := Durations()

	seen := map[time.Duration]int{}
	for _, window := range windows {
		seen[window]++
	}
	for window, count := range seen {
		if count != 1 {
			t.Fatalf("%v appears %d times; a caller would query it twice", window, count)
		}
	}
	// 6h is both a long window of one pair and a short window of another, so
	// eight slots collapse to seven queries.
	if len(windows) != 7 {
		t.Fatalf("got %d windows, want 7 (6h is shared between two pairs)", len(windows))
	}
}

func TestDescribeCarriesBothWindowsAndTheBudget(t *testing.T) {
	objective := availability()
	budget := Compute(objective, countsAtRate(2))
	result := BurnResult{Window: BurnWindows[0], LongRate: 20, ShortRate: 30, Breached: true}

	sentence := Describe(objective, result, budget)

	for _, want := range []string{"20.0x over 1h", "30.0x over 5m", "30-day"} {
		if !strings.Contains(sentence, want) {
			t.Fatalf("sentence %q is missing %q", sentence, want)
		}
	}
}

// The console says the same sentence in the reader's language, from the
// values rather than from the English.
func TestDescribePhraseCarriesTheSameValues(t *testing.T) {
	objective := availability()
	budget := Compute(objective, countsAtRate(0.5))
	result := BurnResult{Window: BurnWindows[0], LongRate: 20, ShortRate: 30, Breached: true}

	phrase := DescribePhrase(objective, result, budget)

	if phrase.Key != "alert.burn" {
		t.Fatalf("key = %q, want alert.burn", phrase.Key)
	}
	args := phrase.Args
	if args["objective"] != objective.Name || args["long_x"] != 20.0 || args["short_x"] != 30.0 {
		t.Errorf("args = %v, want the objective and both rates", args)
	}
	if args["lookback_ns"] != float64(time.Hour) || args["lookback_short_ns"] != float64(5*time.Minute) {
		t.Errorf("windows = %v, %v; want 1h and 5m in nanoseconds", args["lookback_ns"], args["lookback_short_ns"])
	}
	if args["left_ratio"] != budget.RemainingFraction || args["days"] != objective.WindowDays {
		t.Errorf("budget = %v of %v days, want %v of %d", args["left_ratio"], args["days"], budget.RemainingFraction, objective.WindowDays)
	}

	spent := DescribePhrase(objective, result, Budget{RemainingFraction: -1.5})
	if spent.Key != "alert.burn.exhausted" || spent.Args["spent_ratio"] != 2.5 {
		t.Errorf("exhausted = %+v, want alert.burn.exhausted with 250%% spent", spent)
	}
}
