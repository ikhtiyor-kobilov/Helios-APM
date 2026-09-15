package model_test

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// The ladder the rollups keep their counts against, in milliseconds. Same
// rungs as slo.LatencyLadder; repeated here so this package's tests do not
// depend on the objective package.
var ladder = []int{5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000}

// under builds a cumulative count array: how many successful calls finished
// inside each rung.
func under(counts map[int]uint64) []uint64 {
	out := make([]uint64, len(ladder))
	var running uint64
	for i, rung := range ladder {
		running += counts[rung]
		out[i] = running
	}
	return out
}

func TestClassifyTransaction_EveryCallLandsInExactlyOneState(t *testing.T) {
	// A 100ms transaction: 300ms is slow, 500ms very slow, 1s stalled.
	health := model.ClassifyTransaction(1000, 50, under(map[int]uint64{
		100:   700, // comfortably normal
		300:   150, // at the slow threshold, so still normal
		500:   60,  // slow
		1000:  30,  // very slow
		10000: 10,  // stalled
	}), ladder, 100*1_000_000, false)

	total := health.Normal + health.Slow + health.VerySlow + health.Stalled + health.Failed
	if total != 1000 {
		t.Fatalf("the states add to %d, not to the 1000 calls that were made: %+v", total, health)
	}
	if health.Normal != 850 {
		t.Errorf("normal = %d, want 850: a call at exactly the threshold is not yet slow", health.Normal)
	}
	if health.Slow != 60 || health.VerySlow != 30 || health.Stalled != 10 {
		t.Errorf("bands = %d/%d/%d, want 60/30/10: %+v", health.Slow, health.VerySlow, health.Stalled, health)
	}
	if health.Failed != 50 {
		t.Errorf("failed = %d, want 50", health.Failed)
	}
}

func TestClassifyTransaction_AFailedCallIsNeverNormal(t *testing.T) {
	// Every call failed, and every one of them was fast. A request that fails
	// in 4ms served nobody, and counting it as normal is how a broken
	// transaction reads as healthy.
	health := model.ClassifyTransaction(100, 100, under(map[int]uint64{5: 0}), ladder, 100*1_000_000, false)
	if health.Normal != 0 || health.Slow != 0 || health.VerySlow != 0 || health.Stalled != 0 {
		t.Errorf("a failed call was graded for speed: %+v", health)
	}
	if health.Failed != 100 {
		t.Errorf("failed = %d, want 100", health.Failed)
	}
}

func TestClassifyTransaction_ThresholdsSnapUpToARungAndAreReported(t *testing.T) {
	// 80ms baseline: three times is 240ms, which is not a rung. Snapping down
	// would call a 245ms call slow when it is under three times its baseline.
	health := model.ClassifyTransaction(10, 0, under(map[int]uint64{250: 10}), ladder, 80*1_000_000, false)
	if health.SlowNs != 250*1_000_000 {
		t.Errorf("slow threshold = %dns, want the 250ms rung", health.SlowNs)
	}
	if health.Normal != 10 {
		t.Errorf("normal = %d; a call inside the snapped threshold was called slow", health.Normal)
	}
	// And the baseline is reported, because "slow" means nothing without it.
	if health.BaselineNs != 80*1_000_000 {
		t.Errorf("baseline = %dns", health.BaselineNs)
	}
}

func TestClassifyTransaction_ABaselinePastTheLadderHasNoStalledCalls(t *testing.T) {
	// A transaction whose median is already four seconds: ten times that is
	// forty, and nothing on the ladder can say how many calls passed it.
	// Inventing them would be worse than admitting the ladder ends.
	health := model.ClassifyTransaction(100, 0, under(map[int]uint64{10000: 100}), ladder, 4000*1_000_000, false)
	if health.Stalled != 0 {
		t.Errorf("stalled = %d; the ladder cannot see past its top rung", health.Stalled)
	}
	if health.Normal != 100 {
		t.Errorf("normal = %d, want every call: none of them passed a threshold the ladder holds", health.Normal)
	}
}

func TestClassifyTransaction_NoBaselineGradesNothing(t *testing.T) {
	// A transaction first seen in this window has nothing to be three times
	// slower than. Grading against zero would put every call past every rung
	// and report a healthy transaction as entirely stalled.
	health := model.ClassifyTransaction(100, 0, under(map[int]uint64{5: 100}), ladder, 0, true)
	if health.Stalled != 0 || health.Slow != 0 || health.VerySlow != 0 {
		t.Errorf("calls were graded against a baseline that does not exist: %+v", health)
	}
	if health.Normal != 100 {
		t.Errorf("normal = %d, want 100", health.Normal)
	}
	if health.SlowNs != 0 {
		t.Errorf("a threshold was reported for a baseline nobody has: %+v", health)
	}
}
