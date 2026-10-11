package model

import "math"

// A transaction's verdict: is it healthy, and if not, why.
//
// The scorecard counts calls and the RED numbers measure them; neither says
// "this one needs somebody". This is the step that does, and it is written as
// rules rather than as a score so that every red row can say which rule made
// it red and with what numbers. A transaction that is critical because one in
// eight checkouts failed and one that is critical because a fifth of them
// crawled are both critical, and the operator reading the list needs to know
// which afternoon they are about to have.
//
// The thresholds are defaults in the sense a classic APM's default health rules
// are defaults: conventions that are right for most request/response traffic.
// They are graded against the transaction's own baseline wherever a baseline
// exists — "slow" is already three times what this transaction usually costs
// — so the fixed numbers below are shares of customers, never milliseconds.

// TransactionLevel orders verdicts. Unknown is not a better normal: it says the
// window holds too few calls to say anything, which is a different fact from
// "it was fine".
type TransactionLevel string

const (
	TransactionUnknown  TransactionLevel = "unknown"
	TransactionNormal   TransactionLevel = "normal"
	TransactionWarning  TransactionLevel = "warning"
	TransactionCritical TransactionLevel = "critical"
)

// The reasons a transaction can be judged by. Codes rather than sentences: the
// console writes them in the reader's language, with the numbers in them.
const (
	// ReasonErrors: the share of calls that failed.
	ReasonErrors = "errors"
	// ReasonSlowCalls: the share of calls slower than three times normal.
	ReasonSlowCalls = "slow_calls"
	// ReasonStalledCalls: the share of calls slower than five times normal —
	// very slow and stalled together, the calls somebody gave up on.
	ReasonStalledCalls = "stalled_calls"
	// ReasonLatencyRegression: p95 against the window before.
	ReasonLatencyRegression = "latency_regression"
	// ReasonErrorRegression: the error rate against the window before.
	ReasonErrorRegression = "error_regression"
	// ReasonLowTraffic: too few calls to grade.
	ReasonLowTraffic = "low_traffic"
)

// TransactionReason is one rule that fired, with the numbers it fired on.
type TransactionReason struct {
	Code  string           `json:"code"`
	Level TransactionLevel `json:"level"`
	// Value is what was measured, Threshold what it was held against. Both are
	// fractions for shares and ratios for regressions.
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// TransactionStatus is the verdict and everything it was reached from.
type TransactionStatus struct {
	Level   TransactionLevel    `json:"level"`
	Reasons []TransactionReason `json:"reasons,omitempty"`
}

// Default thresholds. Shares are of the calls in the window.
const (
	// MinGradedCalls is the least traffic a verdict is given on. Below it one
	// failed call is a 10% error rate, and a list sorted by verdict would put a
	// smoke test above checkout.
	MinGradedCalls = 10

	ErrorShareWarning  = 0.02
	ErrorShareCritical = 0.10

	SlowShareWarning  = 0.10
	SlowShareCritical = 0.25

	StalledShareWarning  = 0.02
	StalledShareCritical = 0.05

	// A regression is judged against the window before, and only when that
	// window had enough calls to have a p95 worth comparing against.
	LatencyRegressionWarning  = 2.0
	LatencyRegressionCritical = 4.0
	// An error rate regression needs both a ratio and an absolute floor: 0.01%
	// to 0.04% is four times worse and nobody's problem.
	ErrorRegressionRatio = 3.0
	ErrorRegressionFloor = 0.01
)

// GradeTransaction applies the rules to one window of one transaction.
func GradeTransaction(tx BusinessTransaction) TransactionStatus {
	if tx.Calls < MinGradedCalls {
		return TransactionStatus{
			Level: TransactionUnknown,
			Reasons: []TransactionReason{{
				Code: ReasonLowTraffic, Level: TransactionUnknown,
				Value: float64(tx.Calls), Threshold: MinGradedCalls,
			}},
		}
	}

	var reasons []TransactionReason
	add := func(code string, value, warning, critical float64) {
		switch {
		case value >= critical:
			reasons = append(reasons, TransactionReason{Code: code, Level: TransactionCritical, Value: value, Threshold: critical})
		case value >= warning:
			reasons = append(reasons, TransactionReason{Code: code, Level: TransactionWarning, Value: value, Threshold: warning})
		}
	}

	add(ReasonErrors, tx.ErrorRate, ErrorShareWarning, ErrorShareCritical)

	if h := tx.Health; h != nil && h.BaselineNs > 0 {
		calls := float64(tx.Calls)
		gaveUp := float64(h.VerySlow+h.Stalled) / calls
		slow := float64(h.Slow+h.VerySlow+h.Stalled) / calls
		add(ReasonStalledCalls, gaveUp, StalledShareWarning, StalledShareCritical)
		// Slow is not reported again when stalled already said it: the stalled
		// calls are inside the slow share, and two reasons for one cause read
		// as two problems.
		if !hasReason(reasons, ReasonStalledCalls) {
			add(ReasonSlowCalls, slow, SlowShareWarning, SlowShareCritical)
		}
	}

	if was := tx.Previous; was != nil && was.Calls >= MinGradedCalls {
		if was.Latency.P95 > 0 && tx.Latency.P95 > 0 {
			add(ReasonLatencyRegression, float64(tx.Latency.P95)/float64(was.Latency.P95),
				LatencyRegressionWarning, LatencyRegressionCritical)
		}
		if tx.ErrorRate >= ErrorRegressionFloor && !hasReason(reasons, ReasonErrors) {
			ratio := ErrorRegressionRatio // first errors after a clean window
			if was.ErrorRate > 0 {
				ratio = tx.ErrorRate / was.ErrorRate
			}
			// A regression is a warning on its own: the absolute rule above is
			// what makes it critical.
			add(ReasonErrorRegression, ratio, ErrorRegressionRatio, math.Inf(1))
		}
	}

	status := TransactionStatus{Level: TransactionNormal, Reasons: reasons}
	for _, reason := range reasons {
		if levelRank(reason.Level) > levelRank(status.Level) {
			status.Level = reason.Level
		}
	}
	return status
}

func hasReason(reasons []TransactionReason, code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func levelRank(level TransactionLevel) int {
	switch level {
	case TransactionCritical:
		return 3
	case TransactionWarning:
		return 2
	case TransactionNormal:
		return 1
	default:
		return 0
	}
}
