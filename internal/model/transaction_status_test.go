package model

import "testing"

func gradedTx(calls, errors uint64, health *TransactionHealth) BusinessTransaction {
	return BusinessTransaction{
		Service: "checkout", Name: "POST /checkout",
		RED:    RED{Calls: calls, Errors: errors, ErrorRate: ErrorRatio(errors, calls), Latency: Quantiles{P50: 80e6, P95: 200e6}},
		Health: health,
	}
}

func reasonOf(status TransactionStatus, code string) (TransactionReason, bool) {
	for _, reason := range status.Reasons {
		if reason.Code == code {
			return reason, true
		}
	}
	return TransactionReason{}, false
}

func TestGradeTransaction_TooLittleTrafficIsUnknownNotNormal(t *testing.T) {
	// One failure in three calls is 33%, and a smoke test is not checkout.
	status := GradeTransaction(gradedTx(3, 1, nil))
	if status.Level != TransactionUnknown {
		t.Fatalf("level = %s, want unknown", status.Level)
	}
	if _, ok := reasonOf(status, ReasonLowTraffic); !ok {
		t.Errorf("unknown without saying why: %+v", status)
	}
}

func TestGradeTransaction_QuietTransactionIsNormal(t *testing.T) {
	status := GradeTransaction(gradedTx(1000, 1, &TransactionHealth{Normal: 999, Failed: 1, BaselineNs: 80e6}))
	if status.Level != TransactionNormal || len(status.Reasons) != 0 {
		t.Fatalf("status = %+v, want normal with no reasons", status)
	}
}

func TestGradeTransaction_ErrorShare(t *testing.T) {
	cases := []struct {
		errors uint64
		want   TransactionLevel
	}{
		{10, TransactionNormal},    // 1%
		{30, TransactionWarning},   // 3%
		{150, TransactionCritical}, // 15%
	}
	for _, c := range cases {
		status := GradeTransaction(gradedTx(1000, c.errors, nil))
		if status.Level != c.want {
			t.Errorf("%d failures in 1000: level = %s, want %s", c.errors, status.Level, c.want)
		}
	}
}

func TestGradeTransaction_StalledCallsAreCriticalAndNotAlsoSlow(t *testing.T) {
	// 6% of calls past five times normal: those are customers who gave up.
	health := &TransactionHealth{Normal: 900, Slow: 40, VerySlow: 30, Stalled: 30, BaselineNs: 80e6}
	status := GradeTransaction(gradedTx(1000, 0, health))
	if status.Level != TransactionCritical {
		t.Fatalf("level = %s, want critical", status.Level)
	}
	if _, ok := reasonOf(status, ReasonSlowCalls); ok {
		t.Errorf("one cause reported twice: %+v", status.Reasons)
	}
}

func TestGradeTransaction_SlowShareWithoutStalls(t *testing.T) {
	health := &TransactionHealth{Normal: 850, Slow: 150, BaselineNs: 80e6}
	status := GradeTransaction(gradedTx(1000, 0, health))
	reason, ok := reasonOf(status, ReasonSlowCalls)
	if !ok || reason.Level != TransactionWarning || status.Level != TransactionWarning {
		t.Fatalf("status = %+v, want a slow-calls warning", status)
	}
	if reason.Value != 0.15 || reason.Threshold != SlowShareWarning {
		t.Errorf("reason = %+v: the numbers it fired on are part of the verdict", reason)
	}
}

func TestGradeTransaction_NoBaselineNoSlownessVerdict(t *testing.T) {
	// Without a baseline nothing was graded, and "slow" has no meaning.
	health := &TransactionHealth{Normal: 1000}
	status := GradeTransaction(gradedTx(1000, 0, health))
	if status.Level != TransactionNormal {
		t.Fatalf("level = %s, want normal", status.Level)
	}
}

func TestGradeTransaction_LatencyRegressionAgainstTheWindowBefore(t *testing.T) {
	tx := gradedTx(1000, 0, nil)
	tx.Previous = &RED{Calls: 900, Latency: Quantiles{P95: 40e6}}
	status := GradeTransaction(tx) // 200ms against 40ms is five times
	reason, ok := reasonOf(status, ReasonLatencyRegression)
	if !ok || reason.Level != TransactionCritical {
		t.Fatalf("status = %+v, want a critical regression", status)
	}

	// A window before with almost nothing in it is not a baseline.
	tx.Previous = &RED{Calls: 2, Latency: Quantiles{P95: 1e6}}
	if _, ok := reasonOf(GradeTransaction(tx), ReasonLatencyRegression); ok {
		t.Error("a regression was judged against two calls")
	}
}

func TestGradeTransaction_ErrorRegressionNeedsAFloor(t *testing.T) {
	tx := gradedTx(10000, 15, nil) // 0.15%: four times worse and nobody's problem
	tx.Previous = &RED{Calls: 10000, ErrorRate: 0.0004}
	if _, ok := reasonOf(GradeTransaction(tx), ReasonErrorRegression); ok {
		t.Error("a regression below the floor was reported")
	}

	tx = gradedTx(10000, 150, nil) // 1.5%, from a clean window
	tx.Previous = &RED{Calls: 10000}
	status := GradeTransaction(tx)
	if reason, ok := reasonOf(status, ReasonErrorRegression); !ok || reason.Level != TransactionWarning {
		t.Fatalf("status = %+v, want the first errors after a clean window to warn", status)
	}
}
