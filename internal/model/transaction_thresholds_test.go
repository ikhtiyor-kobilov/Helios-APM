package model

import (
	"errors"
	"testing"
)

func TestTransactionThresholds_Validate(t *testing.T) {
	ok := TransactionThresholds{Service: "gateway", Name: "POST /checkout", SlowMs: 800, VerySlowMs: 2000, StalledMs: 5000}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid thresholds refused: %v", err)
	}
	for name, bad := range map[string]TransactionThresholds{
		"no name":       {Service: "gateway", SlowMs: 1, VerySlowMs: 2, StalledMs: 3},
		"zero slow":     {Service: "gateway", Name: "x", SlowMs: 0, VerySlowMs: 2, StalledMs: 3},
		"out of order":  {Service: "gateway", Name: "x", SlowMs: 5, VerySlowMs: 2, StalledMs: 3},
		"stall too low": {Service: "gateway", Name: "x", SlowMs: 1, VerySlowMs: 3, StalledMs: 3},
		"absurd":        {Service: "gateway", Name: "x", SlowMs: 1, VerySlowMs: 2, StalledMs: maxThresholdMs + 1},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// With thresholds set, a transaction is graded against them rather than
// against its baseline, and says so.
func TestClassifyTransactionWith_UsesTheOperatorsThresholds(t *testing.T) {
	ladder := []int{100, 500, 1000, 2000, 5000}
	// 100 calls, none failed: 60 under 100ms, 80 under 500ms, 90 under 1s,
	// 95 under 2s, 99 under 5s.
	under := []uint64{60, 80, 90, 95, 99}
	fixed := &TransactionThresholds{SlowMs: 500, VerySlowMs: 1000, StalledMs: 2000}

	got := ClassifyTransactionWith(100, 0, under, ladder, 30_000_000, true, fixed)
	if !got.Static || got.Estimated {
		t.Errorf("static=%v estimated=%v, want static and not an estimate", got.Static, got.Estimated)
	}
	if got.Normal != 80 || got.Slow != 10 || got.VerySlow != 5 || got.Stalled != 5 {
		t.Errorf("graded %+v, want 80 normal, 10 slow, 5 very slow, 5 stalled", got)
	}
	if got.SlowNs != 500_000_000 || got.StalledNs != 2_000_000_000 {
		t.Errorf("thresholds reported as %d / %d", got.SlowNs, got.StalledNs)
	}

	// Without a baseline the multiples grade nothing; set thresholds still do.
	if got := ClassifyTransactionWith(100, 0, under, ladder, 0, true, fixed); got.Normal != 80 {
		t.Errorf("with no baseline graded %+v, want the thresholds applied", got)
	}

	if got := ClassifyTransaction(100, 0, under, ladder, 0, true); got.Normal != 100 || got.Static {
		t.Errorf("default grading changed: %+v", got)
	}
}

func TestThresholdsFor(t *testing.T) {
	all := []TransactionThresholds{{Service: "a", Name: "GET /"}, {Service: "b", Name: "GET /"}}
	if got := ThresholdsFor(all, "b", "GET /"); got == nil || got.Service != "b" {
		t.Errorf("ThresholdsFor = %+v", got)
	}
	if ThresholdsFor(all, "c", "GET /") != nil {
		t.Error("found thresholds for a transaction that has none")
	}
}
