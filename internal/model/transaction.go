package model

// How a transaction did, call by call, rather than on average.
//
// A percentile says where the middle and the tail were; it does not say how
// many people waited. "p95 is 1.2s" and "one call in twenty took over a
// second" are the same fact, but only the second one is a number of customers,
// and only the second one can be compared against last week without arguing
// about what a percentile of a different traffic mix means.
//
// So a transaction is also graded the way an operator grades it: against what
// it normally costs. Three times its usual is slow, five times is very slow,
// ten times is a call nobody waited for — those multiples are conventions
// rather than discoveries, and they are here because a fixed millisecond
// threshold cannot be right for both a cache read and a monthly report.

// Thresholds are multiples of the transaction's own baseline.
const (
	SlowMultiple     = 3
	VerySlowMultiple = 5
	StalledMultiple  = 10
)

// TransactionHealth is one transaction's calls, sorted into the four states an
// operator acts on plus the failures.
//
// The five counts add up to the call count, which is what makes it a
// scorecard: every call the window contains is in exactly one of them. A
// failed call is counted as failed and nowhere else, however long it took — a
// request that fails in 4ms served nobody, and counting it as "normal" because
// it was fast is how a broken transaction reads as healthy.
type TransactionHealth struct {
	Normal   uint64 `json:"normal"`
	Slow     uint64 `json:"slow"`
	VerySlow uint64 `json:"very_slow"`
	Stalled  uint64 `json:"stalled"`
	Failed   uint64 `json:"failed"`

	// BaselineNs is what the thresholds were derived from: this transaction's
	// median over a stretch of its own history. Reported because "slow" means
	// nothing without it — 900ms is slow for a cache and fast for a report.
	BaselineNs uint64 `json:"baseline_ns"`
	// The thresholds actually used, after snapping to the ladder the counts
	// are kept against. They are not exactly the multiples of the baseline,
	// and the difference is worth showing rather than hiding.
	SlowNs     uint64 `json:"slow_ns"`
	VerySlowNs uint64 `json:"very_slow_ns"`
	StalledNs  uint64 `json:"stalled_ns"`

	// Estimated is true when the baseline came from the window being graded
	// rather than from history: a transaction first seen an hour ago is graded
	// against itself, which can say "a fifth of these were slow" but cannot
	// say "slower than it used to be".
	Estimated bool `json:"estimated,omitempty"`
}

// ClassifyTransaction sorts a window's calls into the scorecard.
//
// `under` is the cumulative count of successful calls at or below each rung of
// `ladderMs`, which is exactly what the rollups keep: under[i] is "how many
// finished inside ladderMs[i]". Everything here is subtraction between rungs,
// because that is the only arithmetic those counts support — there is no
// per-call duration left at this point, and there cannot be over a thirty-day
// window.
//
// A threshold that falls between two rungs snaps up to the higher one, so
// "slow" is the conservative reading: a call is only called slow when it is
// certainly past the multiple.
func ClassifyTransaction(calls, failed uint64, under []uint64, ladderMs []int, baselineNs uint64, estimated bool) TransactionHealth {
	health := TransactionHealth{Failed: failed, BaselineNs: baselineNs, Estimated: estimated}
	if calls < failed {
		// Cannot happen from consistent rows; a merged aggregate and a sum read
		// at different granularities is exactly where it would.
		failed = calls
		health.Failed = calls
	}
	succeeded := calls - failed

	// With no baseline there is nothing to be three times slower than. Grading
	// against a threshold of zero would put every call past every rung and
	// report a healthy transaction as entirely stalled, so the calls stay
	// ungraded and the thresholds stay visibly absent.
	if baselineNs == 0 {
		health.Normal = succeeded
		return health
	}

	slowIndex, slowNs := rungAtLeast(ladderMs, baselineNs*SlowMultiple)
	verySlowIndex, verySlowNs := rungAtLeast(ladderMs, baselineNs*VerySlowMultiple)
	stalledIndex, stalledNs := rungAtLeast(ladderMs, baselineNs*StalledMultiple)
	health.SlowNs, health.VerySlowNs, health.StalledNs = slowNs, verySlowNs, stalledNs

	// Counts are cumulative and monotonic, so each band is the difference
	// between two rungs, clamped: a merge can leave a later rung marginally
	// below an earlier one, and an underflowed uint64 would report four
	// billion slow calls.
	normal := countUnder(under, slowIndex, succeeded)
	toVerySlow := countUnder(under, verySlowIndex, succeeded)
	toStalled := countUnder(under, stalledIndex, succeeded)

	health.Normal = min(normal, succeeded)
	health.Slow = saturatingSub(min(toVerySlow, succeeded), health.Normal)
	health.VerySlow = saturatingSub(min(toStalled, succeeded), health.Normal+health.Slow)
	health.Stalled = saturatingSub(succeeded, health.Normal+health.Slow+health.VerySlow)
	return health
}

// rungAtLeast is the first rung that is at or above a threshold, with its index
// and its value in nanoseconds.
//
// Past the top of the ladder there is no rung to snap to, so the answer is the
// count of rungs — an index past the end, which countUnder reads as "every
// successful call". A transaction whose baseline is already seconds long
// therefore has no stalled calls rather than fictional ones.
func rungAtLeast(ladderMs []int, thresholdNs uint64) (int, uint64) {
	for index, rung := range ladderMs {
		ns := uint64(rung) * 1_000_000
		if ns >= thresholdNs {
			return index, ns
		}
	}
	return len(ladderMs), 0
}

// countUnder reads a cumulative count at one rung, treating an index past the
// ladder as "all of them" and a short or missing array as "none of them known".
func countUnder(under []uint64, index int, succeeded uint64) uint64 {
	if index >= len(under) {
		return succeeded
	}
	return under[index]
}

func saturatingSub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}
