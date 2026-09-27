package slo

import (
	"math"
	"strings"
	"testing"
	"time"
)

// The numbers in these tests are hand-computed rather than taken from the
// implementation. An error budget is a number people stop shipping on, so a
// test that only says "whatever the code did last time" is worth nothing.

func availability() Objective {
	return Objective{
		Name:        "checkout availability",
		Service:     "checkout",
		Environment: "production",
		Kind:        KindAvailability,
		Target:      0.999,
		WindowDays:  30,
		Enabled:     true,
	}
}

func TestComputeSpendsTheAllowance(t *testing.T) {
	// A million requests against 99.9% allows a thousand failures.
	budget := Compute(availability(), Counts{Total: 1_000_000, Good: 999_750})

	// Tolerances, not equality: 1-0.999 is not exactly 0.001 in binary, and an
	// assertion that pretends otherwise fails for a reason that has nothing to
	// do with error budgets.
	if math.Abs(budget.Allowed-1000) > 1e-6 {
		t.Fatalf("allowed = %v, want 1000", budget.Allowed)
	}
	if math.Abs(budget.Remaining-750) > 1e-6 {
		t.Fatalf("remaining = %v, want 750", budget.Remaining)
	}
	if math.Abs(budget.RemainingFraction-0.75) > 1e-9 {
		t.Fatalf("remaining fraction = %v, want 0.75", budget.RemainingFraction)
	}
	// 250 bad in a million is 0.025%, a quarter of the 0.1% allowance.
	if math.Abs(budget.BurnRate-0.25) > 1e-9 {
		t.Fatalf("burn rate = %v, want 0.25", budget.BurnRate)
	}
	if math.Abs(budget.SLI-0.99975) > 1e-9 {
		t.Fatalf("sli = %v, want 0.99975", budget.SLI)
	}
}

func TestComputeReportsOverspendRatherThanClamping(t *testing.T) {
	// Three times the allowance spent: 3000 bad against a 1000 budget.
	budget := Compute(availability(), Counts{Total: 1_000_000, Good: 997_000})

	if math.Abs(budget.Remaining+2000) > 1e-6 {
		t.Fatalf("remaining = %v, want -2000: clamping hides how far past the budget is", budget.Remaining)
	}
	if math.Abs(budget.RemainingFraction+2) > 1e-9 {
		t.Fatalf("remaining fraction = %v, want -2", budget.RemainingFraction)
	}
	if math.Abs(budget.BurnRate-3) > 1e-9 {
		t.Fatalf("burn rate = %v, want 3", budget.BurnRate)
	}
}

func TestComputeOnAnIdleWindowBreaksNoPromise(t *testing.T) {
	budget := Compute(availability(), Counts{})

	if budget.SLI != 1 || budget.RemainingFraction != 1 || budget.BurnRate != 0 {
		t.Fatalf("idle window produced %+v, want a whole budget: a service nobody called failed nobody", budget)
	}
}

func TestExhaustionProjectsTheCurrentRate(t *testing.T) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	// A quarter of the month's budget spent, and the last hour burning at 6x.
	// The whole budget lasts 30 days / 6 = 5 days at that rate, so the 75%
	// that is left lasts 3.75 days.
	budget := Compute(availability(), Counts{Total: 1_000_000, Good: 999_750})
	if math.Abs(budget.RemainingFraction-0.75) > 1e-6 {
		t.Fatalf("fixture is wrong: %+v", budget)
	}

	left, at, ok := Exhaustion(availability(), budget, 6, now)
	if !ok {
		t.Fatal("a 6x burn with three quarters of a budget left has a projection")
	}
	want := 90 * time.Hour // 3.75 days
	if left != want {
		t.Fatalf("left = %v, want %v", left, want)
	}
	if !at.Equal(now.Add(want)) {
		t.Fatalf("at = %v, want %v", at, now.Add(want))
	}
}

func TestExhaustionSaysNothingWhenTheWindowAbsorbsIt(t *testing.T) {
	now := time.Now()
	half := Compute(availability(), Counts{Total: 1_000_000, Good: 999_500})

	if _, _, ok := Exhaustion(availability(), half, 0.5, now); ok {
		t.Fatal("a burn rate at or below 1 is absorbed by the window and has no exhaustion date")
	}

	spent := Compute(availability(), Counts{Total: 1_000_000, Good: 990_000})
	if _, _, ok := Exhaustion(availability(), spent, 12, now); ok {
		t.Fatal("an already-overspent budget has no 'when' left to project")
	}
}

func TestValidateNamesTheFieldItRejected(t *testing.T) {
	cases := map[string]Objective{
		"name":                 {Service: "checkout", Kind: KindAvailability, Target: 0.999, WindowDays: 30},
		"service":              {Name: "a", Kind: KindAvailability, Target: 0.999, WindowDays: 30},
		"kind":                 {Name: "a", Service: "checkout", Target: 0.999, WindowDays: 30},
		"objective":            {Name: "a", Service: "checkout", Kind: KindAvailability, Target: 99.9, WindowDays: 30},
		"window_days":          {Name: "a", Service: "checkout", Kind: KindAvailability, Target: 0.999},
		"latency_threshold_ms": {Name: "a", Service: "checkout", Kind: KindLatency, Target: 0.999, WindowDays: 30, LatencyThresholdMs: 333},
	}

	for field, objective := range cases {
		err := objective.Validate()
		if err == nil {
			t.Fatalf("%s: expected a rejection", field)
		}
		if !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: message %q does not name the field", field, err)
		}
	}
}

func TestValidateAcceptsARungOfTheLadder(t *testing.T) {
	objective := Objective{
		Name: "checkout latency", Service: "checkout", Kind: KindLatency,
		Target: 0.99, WindowDays: 30, LatencyThresholdMs: 300,
	}
	if err := objective.Validate(); err != nil {
		t.Fatalf("300ms is on the ladder: %v", err)
	}
	if _, ok := LadderIndex(300); !ok {
		t.Fatal("LadderIndex disagrees with Validate")
	}
	if _, ok := LadderIndex(301); ok {
		t.Fatal("301ms is not a rung and must not be treated as one")
	}
}

func TestCountsAddAcrossWindows(t *testing.T) {
	// Counts are additive because they are sums of per-minute rows; this is
	// what lets any window the console asks for come from the same rollup.
	total := Counts{Total: 10, Good: 9}.Add(Counts{Total: 5, Good: 5})
	if total.Total != 15 || total.Good != 14 || total.Bad() != 1 {
		t.Fatalf("add produced %+v", total)
	}
}

func TestWindowBurnRateIsTheMirrorOfWhatIsLeft(t *testing.T) {
	// Over one window these two numbers are the same statement, which is the
	// whole reason Exhaustion takes a recent rate instead of this one. Locking
	// it here so a future change to Compute cannot quietly make the projection
	// circular again.
	for _, good := range []uint64{1_000_000, 999_750, 999_000, 990_000} {
		budget := Compute(availability(), Counts{Total: 1_000_000, Good: good})
		if math.Abs(budget.BurnRate-(1-budget.RemainingFraction)) > 1e-9 {
			t.Fatalf("good=%d: burn %v and remaining %v are not mirrors", good, budget.BurnRate, budget.RemainingFraction)
		}
	}
}

// validObjective is the shortest objective that passes, so a test about one
// field changes that field and nothing else.
func validObjective() Objective {
	return Objective{
		Name: "checkout availability", Service: "checkout",
		Kind: KindAvailability, Target: 0.999, WindowDays: 30,
	}
}

func TestObjectiveSubjectDefaultsToService(t *testing.T) {
	// Every objective written before there was a choice has no subject stored,
	// and every one of them is a promise about a service. Reading one back as
	// an unknown subject would take a working SLO off the board.
	var none Subject
	if none.OrDefault() != SubjectService {
		t.Errorf("empty subject resolves to %q", none.OrDefault())
	}

	objective := validObjective()
	objective.Subject = ""
	if err := objective.Validate(); err != nil {
		t.Errorf("an objective with no subject was rejected: %v", err)
	}
}

func TestObjectiveTransactionMustNameTheTransaction(t *testing.T) {
	objective := validObjective()
	objective.Subject = SubjectTransaction

	// "Every transaction entering through checkout" is the service objective
	// sitting next to this one. A transaction objective with no name would
	// measure that and report it under the other one's meaning.
	if err := objective.Validate(); err == nil {
		t.Error("a transaction objective with no transaction name was accepted")
	}

	objective.Operation = "POST /checkout"
	if err := objective.Validate(); err != nil {
		t.Errorf("a named transaction objective was rejected: %v", err)
	}
}

func TestObjectiveRejectsASubjectItCannotMeasure(t *testing.T) {
	objective := validObjective()
	objective.Subject = "database"
	if err := objective.Validate(); err == nil {
		t.Error("an objective was accepted for a subject nothing measures")
	}
}

func TestFormatBudgetSaysSpentRatherThanANegativeRemainder(t *testing.T) {
	// Three times the allowance spent. "-200.00% of the budget left" was the
	// old reading: true arithmetic, and a sentence nobody can act on. The
	// console's banner showed "-5994.59% of the budget left" for a test shop.
	budget := Compute(availability(), Counts{Total: 1_000_000, Good: 997_000})
	got := FormatBudget(budget, 3)
	if strings.Contains(got, "-") {
		t.Fatalf("FormatBudget = %q, want no negative figure", got)
	}
	want := "budget exhausted: 300.00% of it spent, burning at 3.0x"
	if got != want {
		t.Fatalf("FormatBudget = %q, want %q", got, want)
	}
}

func TestFormatBudgetInsideTheAllowanceIsUnchanged(t *testing.T) {
	// A quarter spent: 250 bad against a 1000 budget.
	budget := Compute(availability(), Counts{Total: 1_000_000, Good: 999_750})
	want := "75.00% of the budget left, burning at 0.2x"
	if got := FormatBudget(budget, 0.25); got != want {
		t.Fatalf("FormatBudget = %q, want %q", got, want)
	}
}
