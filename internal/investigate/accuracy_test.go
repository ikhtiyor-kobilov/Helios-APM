package investigate

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// How often the engine is right, measured over the scenarios whose answer was
// decided before it ran — docs/change.md §20: top-1 and top-3 accuracy, the
// share of confident wrong answers, and whether it says "not sure" when two
// unrelated failures compete or when there is nothing to go on.
//
// The numbers are logged so a weight change shows its effect in the test
// output, and floored so a change that makes the engine worse fails.
func TestAccuracy_TopOneTopThreeAndUncertainty(t *testing.T) {
	var total, top1, top3, confidentWrong int
	for _, s := range scenarios() {
		result := runScenario(t, s)
		total++
		for i, candidate := range result.Candidates {
			if candidate.Component != s.wantRootCause {
				continue
			}
			if i == 0 {
				top1++
			}
			if i < 3 {
				top3++
			}
		}
		if result.RootCause != nil && result.RootCause.Component != s.wantRootCause && result.Certainty.Level == CertaintyConclusive {
			confidentWrong++
		}
		if result.Certainty.Level != CertaintyConclusive {
			t.Errorf("%s: a clear single cause was called %s (%s)", s.name, result.Certainty.Level, result.Certainty.Reason)
		}
	}
	t.Logf("scenarios %d: top-1 %d/%d, top-3 %d/%d, confident and wrong %d", total, top1, total, top3, total, confidentWrong)
	if top1 < total || top3 < total || confidentWrong > 0 {
		t.Fatalf("accuracy fell: top-1 %d/%d, top-3 %d/%d, confident and wrong %d", top1, total, top3, total, confidentWrong)
	}
}

func TestCertainty_SaysWhenItIsNotSure(t *testing.T) {
	candidate := func(component string, score float64) model.RootCauseCandidate {
		return model.RootCauseCandidate{Component: component, Score: score}
	}
	for _, tc := range []struct {
		name       string
		candidates []model.RootCauseCandidate
		want       string
	}{
		{"nothing to go on", nil, CertaintyInsufficient},
		{"one weak candidate", []model.RootCauseCandidate{candidate("a", 20)}, CertaintyInsufficient},
		{"two causes at once, neither strong", []model.RootCauseCandidate{candidate("postgres", 46), candidate("elastic", 35.5)}, CertaintyAmbiguous},
		{"a near tie", []model.RootCauseCandidate{candidate("a", 70), candidate("b", 67)}, CertaintyAmbiguous},
		{"a clear lead", []model.RootCauseCandidate{candidate("a", 74), candidate("b", 28)}, CertaintyConclusive},
		{"a lone strong candidate", []model.RootCauseCandidate{candidate("a", 79)}, CertaintyConclusive},
	} {
		if got := certainty(tc.candidates); got.Level != tc.want || got.Reason == "" {
			t.Errorf("%s: %+v, want %s with a reason", tc.name, got, tc.want)
		}
	}
}
