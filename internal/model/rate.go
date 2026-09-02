package model

import "time"

// ErrorRatio is errors as a fraction of calls, in [0, 1].
//
// No traffic means no error rate rather than a division by zero: an idle
// service is not a failing one, and NaN would poison every chart it reached.
func ErrorRatio(errors, calls uint64) float64 {
	if calls == 0 {
		return 0
	}
	if errors >= calls {
		return 1
	}
	return float64(errors) / float64(calls)
}

// PerSecond spreads a count over a window. A zero window yields zero, not +Inf.
func PerSecond(count uint64, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return float64(count) / window.Seconds()
}

// NewRED assembles a rollup, deriving the rates the console displays from the
// counts the store keeps. Derivation happens once, here, so every endpoint
// reports the same numbers the same way.
func NewRED(calls, errors uint64, latency Quantiles, window time.Duration) RED {
	return RED{
		Calls:       calls,
		Errors:      errors,
		ErrorRate:   ErrorRatio(errors, calls),
		CallsPerSec: PerSecond(calls, window),
		Latency:     latency,
	}
}
