// Package slo turns a promise into arithmetic.
//
// An SLO is a sentence — "99.9% of checkout requests succeed in under 300ms
// over 30 days" — and everything here is what follows from it: how much of the
// allowance is left, how fast it is going, and when it runs out at that rate.
//
// Everything in this file is pure. Counting the good and total events is a
// ClickHouse query, storing the definition is PostgreSQL, and deciding to send
// a message is `internal/alerting`; the part worth testing exhaustively is the
// arithmetic, because an error budget that is wrong is worse than no error
// budget — people stop shipping on it.
package slo

import (
	"fmt"
	"math"
	"time"
)

// Subject is what the promise is about.
//
// A service objective is a promise about what one service serves: its own
// spans, its own error rate, its own latency. A transaction objective is a
// promise about one thing the system is asked to do, measured from the
// customer's end of it — the root operation of a trace, across every service
// it crosses.
//
// The difference is not cosmetic and it is the reason this exists. Eight
// services each meeting 99.9% multiply out to 99.2% for a checkout that
// crosses all eight: one failure in a hundred and twenty, with every service
// dashboard green. A promise made about services cannot be a promise about
// what a customer experienced, and the second is the one anybody actually
// made.
type Subject string

const (
	// SubjectService promises for one service's own work. Empty means this,
	// because it is what every objective meant before there was a choice and
	// rows written then carry no value.
	SubjectService Subject = "service"
	// SubjectTransaction promises for one entry point, end to end. Service is
	// the service the transaction starts at and Operation is the transaction's
	// name, which is why a transaction objective must have one.
	SubjectTransaction Subject = "transaction"
)

// OrDefault resolves the empty subject to what it has always meant.
func (s Subject) OrDefault() Subject {
	if s == "" {
		return SubjectService
	}
	return s
}

// Kind is what the objective measures.
type Kind string

const (
	// KindAvailability counts a request as good when it did not fail.
	KindAvailability Kind = "availability"
	// KindLatency additionally requires it to have finished inside the
	// threshold. An error is never good, however fast it was: a request that
	// fails in 4ms served nobody.
	KindLatency Kind = "latency"
)

// LatencyLadder is the set of thresholds a latency objective may use, in
// milliseconds.
//
// It is fixed because the counts behind it are pre-aggregated per minute at
// write time — the only way to answer "how many requests were under 300ms"
// over a 30-day window when raw spans live for seven days. A threshold off the
// ladder would have to be interpolated, and an interpolated error budget is an
// estimate inside a number people freeze releases on.
var LatencyLadder = []int{5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000}

// LadderIndex returns the position of a threshold on the ladder, and false when
// it is not on it.
func LadderIndex(thresholdMs int) (int, bool) {
	for index, rung := range LatencyLadder {
		if rung == thresholdMs {
			return index, true
		}
	}
	return 0, false
}

// Objective is the promise itself.
type Objective struct {
	ID          int64
	Name        string
	Service     string
	Environment string
	// Operation empty means the whole service, which is the common case: a
	// promise is usually made about a product surface, not one span name. On a
	// transaction objective it is the transaction's name and is required —
	// "the checkout" is a promise, "everything that enters through checkout"
	// is the service objective next to it.
	Operation string
	// Subject is what is being promised for: one service's own work, or one
	// transaction end to end. Empty means service.
	Subject Subject
	Kind    Kind
	// LatencyThresholdMs is a rung on LatencyLadder, and zero for availability.
	LatencyThresholdMs int
	// Target is a fraction, not a percentage: 0.999. Every formula here uses
	// the fraction, and converting in two places is how one of them ends up
	// off by a factor of a hundred.
	Target     float64
	WindowDays int
	Enabled    bool
	// Origin is manual unless discovery provisioned this objective.
	Origin Origin
}

// Window is the objective's window as a duration.
func (o Objective) Window() time.Duration {
	if o.WindowDays <= 0 {
		return 30 * 24 * time.Hour
	}
	return time.Duration(o.WindowDays) * 24 * time.Hour
}

// Validate rejects an objective that cannot be evaluated. The messages name the
// field, because this is what the API answers a 400 with.
func (o Objective) Validate() error {
	if o.Name == "" {
		return fmt.Errorf("slo: name is required")
	}
	if o.Service == "" {
		return fmt.Errorf("slo: service is required")
	}
	switch o.Subject.OrDefault() {
	case SubjectService:
	case SubjectTransaction:
		// Without a name there is nothing to measure: a transaction objective
		// reads one row of the transaction rollup, and "every transaction this
		// service is the entry point for" is the service objective it would be
		// mistaken for.
		if o.Operation == "" {
			return fmt.Errorf("slo: a transaction objective must name the transaction in operation")
		}
	default:
		return fmt.Errorf("slo: subject must be service or transaction")
	}
	if o.Kind != KindAvailability && o.Kind != KindLatency {
		return fmt.Errorf("slo: kind must be availability or latency")
	}
	if o.Target <= 0 || o.Target >= 1 {
		return fmt.Errorf("slo: objective must be between 0 and 1 exclusive, as a fraction such as 0.999")
	}
	if o.WindowDays <= 0 {
		return fmt.Errorf("slo: window_days must be positive")
	}
	if o.Kind == KindLatency {
		if _, ok := LadderIndex(o.LatencyThresholdMs); !ok {
			return fmt.Errorf("slo: latency_threshold_ms must be one of %v", LatencyLadder)
		}
	}
	return nil
}

// Counts is what a window of telemetry contributed: how many requests there
// were, and how many of them were good.
type Counts struct {
	Total uint64
	Good  uint64
}

// Bad is the requests that spent budget.
func (c Counts) Bad() uint64 {
	if c.Good > c.Total {
		return 0
	}
	return c.Total - c.Good
}

// Add merges two windows. Counts are additive by construction — they are sums
// of per-minute rows — which is what makes any window the console asks for
// answerable from the same rollup.
func (c Counts) Add(other Counts) Counts {
	return Counts{Total: c.Total + other.Total, Good: c.Good + other.Good}
}

// Bucket is one time slice of an SLI: the counts, and when they were.
type Bucket struct {
	Timestamp time.Time
	Counts
}

// Budget is the state of the allowance.
type Budget struct {
	Counts
	// SLI is good/total over the window, or 1 when nothing was served: a
	// service nobody called has broken no promise.
	SLI float64
	// Allowed is how many bad events the objective permits over this window.
	Allowed float64
	// Remaining is Allowed minus the bad events. It goes negative rather than
	// clamping at zero, because "we are 40 minutes past a 43-minute budget" is
	// the true statement and clamping hides how far past.
	Remaining float64
	// RemainingFraction is Remaining/Allowed: 1 means untouched, 0 means spent,
	// negative means overspent.
	RemainingFraction float64
	// BurnRate is the average rate over the objective's own window. It is
	// exactly 1-RemainingFraction by construction — over one window the two
	// say the same thing — which is why a projection takes a *recent* rate
	// instead of this one. It is still worth reporting: "we spent this month's
	// budget at 0.4x on average" is a different sentence from "we are burning
	// at 14x right now".
	BurnRate float64
}

// Compute derives the budget from a window's counts.
func Compute(objective Objective, counts Counts) Budget {
	budget := Budget{Counts: counts, SLI: 1, RemainingFraction: 1}
	if counts.Total == 0 {
		// Nothing was served, so nothing was promised badly. Reporting 0% here
		// would page every service overnight.
		return budget
	}

	total := float64(counts.Total)
	bad := float64(counts.Bad())
	budget.SLI = float64(counts.Good) / total
	budget.Allowed = total * (1 - objective.Target)
	budget.Remaining = budget.Allowed - bad
	if budget.Allowed > 0 {
		budget.RemainingFraction = budget.Remaining / budget.Allowed
		budget.BurnRate = (bad / total) / (1 - objective.Target)
	}
	return budget
}

// Exhaustion projects when the budget reaches zero if the current rate holds.
//
// The two inputs come from different windows on purpose: the budget is what the
// objective's own window has spent so far, and `currentRate` is how fast it is
// going *now* — usually the burn rate over the last hour. Taking both from the
// same window would be circular, since over one window the remaining fraction
// is exactly 1 minus the rate.
//
// It is a projection of a rate, not a forecast: a forecast needs a model of
// what happens next, and the only honest thing to say during an incident is
// "at this rate, this long".
func Exhaustion(objective Objective, budget Budget, currentRate float64, now time.Time) (time.Duration, time.Time, bool) {
	if currentRate <= 1 || budget.RemainingFraction <= 0 {
		// At or below rate 1 the window absorbs it; an already-overspent budget
		// has no "when" left to project.
		return 0, time.Time{}, false
	}
	// The whole budget lasts Window/rate; what is left lasts that fraction of
	// it.
	full := time.Duration(float64(objective.Window()) / currentRate)
	left := time.Duration(float64(full) * budget.RemainingFraction)
	if left <= 0 {
		return 0, time.Time{}, false
	}
	return left, now.Add(left), true
}

// FormatBudget renders the budget the way an alert message and a console row
// both need it, so the two cannot disagree. The rate is passed in rather than
// read off the budget for the reason Exhaustion documents.
func FormatBudget(budget Budget, currentRate float64) string {
	if budget.Total == 0 {
		return "no requests in the window"
	}
	// Past the allowance the remainder is negative, and "-200% left" is
	// arithmetic rather than a sentence. How far past is still the useful
	// part, so it is said as how much was spent.
	if budget.RemainingFraction < 0 {
		return fmt.Sprintf("budget exhausted: %.2f%% of it spent, burning at %.1fx",
			(1-budget.RemainingFraction)*100, currentRate)
	}
	return fmt.Sprintf("%.2f%% of the budget left, burning at %.1fx",
		budget.RemainingFraction*100, currentRate)
}

// round2 keeps a rate readable without pretending to precision the counts do
// not support.
func round2(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Round(value*100) / 100
}

// Origin says who wrote the objective down.
//
// It exists so an objective HELIOS provisioned for a service it had just
// discovered can be told apart from one a person committed to — the console
// labels it, and the partial unique index that keeps discovery idempotent keys
// on it. It changes nothing about how an objective is evaluated: an automatic
// objective is edited, disabled and deleted exactly like any other.
type Origin string

const (
	OriginManual    Origin = "manual"
	OriginAutomatic Origin = "automatic"
)
