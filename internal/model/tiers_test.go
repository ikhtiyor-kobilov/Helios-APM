package model

import "testing"

func TestTierNodes_CountGradesEachInstanceOnItsOwn(t *testing.T) {
	var tier TierNodes
	tier.Count(1000, 0)   // fine
	tier.Count(1000, 20)  // 2%: warning
	tier.Count(1000, 80)  // 8%: error
	tier.Count(1000, 500) // 50%: critical
	tier.Count(0, 0)      // up, asked nothing

	want := TierNodes{Total: 5, OK: 1, Warn: 1, Error: 1, Critical: 1, Idle: 1}
	if tier != want {
		t.Errorf("got %+v, want %+v", tier, want)
	}
}
