// Package alerting decides what is wrong and whether anybody should be told.
//
// Everything here is pure: a rule plus a sample plus the previous state
// produces the next state and a decision about notifying. The loop that reads
// ClickHouse, the store that persists state and the channels that deliver are
// all somewhere else, because the part worth testing exhaustively is this one —
// an alerting system's bugs are in its state machine, not in its HTTP client.
package alerting

import (
	"fmt"
	"strings"
	"time"
)

// Kind is what a rule watches.
type Kind string

const (
	// KindThreshold is a metric crossing a fixed bound. It is the rule
	// everybody writes first and the only one that needs no history.
	KindThreshold Kind = "threshold"
	// KindBaselineDeviation compares against the Holt-Winters model phase 6
	// already fits, so it expresses "slower than this service normally is at
	// three on a Tuesday", which no static bound can.
	KindBaselineDeviation Kind = "baseline_deviation"
	// KindHeartbeat fires when a service that was reporting stops. It is the
	// failure a threshold cannot see: no data means no metric to breach.
	KindHeartbeat Kind = "heartbeat"
	// KindSLOBurn is declared by the phase 0 schema and filled in phase 13.
	// The evaluator refuses it with a message that says so rather than
	// silently never firing.
	KindSLOBurn Kind = "slo_burn"
)

// Severity orders how loudly something is said.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Metric names the series a rule reads. They are the metrics the query layer
// already computes; a rule cannot ask for one that does not exist.
type Metric string

const (
	MetricLatencyP99 Metric = "latency_p99"
	MetricLatencyP50 Metric = "latency_p50"
	MetricErrorRate  Metric = "error_rate"
	MetricRate       Metric = "rate"
)

// Comparator is the direction of a threshold.
type Comparator string

const (
	Above Comparator = ">"
	Below Comparator = "<"
)

// Definition is the kind-specific half of a rule, stored as JSONB.
//
// One struct rather than one per kind: the set is small, the fields do not
// collide, and a single shape means the store, the API and the console each
// have one thing to serialise instead of four.
type Definition struct {
	Metric     Metric     `json:"metric,omitempty"`
	Comparator Comparator `json:"comparator,omitempty"`
	Threshold  float64    `json:"threshold,omitempty"`
	// Sigma is how many standard deviations from the predicted value counts as
	// a deviation. Three is the usual starting point.
	Sigma float64 `json:"sigma,omitempty"`
	// StaleAfterSeconds is the heartbeat's patience.
	StaleAfterSeconds int `json:"stale_after_seconds,omitempty"`
	// GroupBy names the labels alerts are bundled by. Empty means the rule.
	GroupBy []string `json:"group_by,omitempty"`
}

// Rule is one thing being watched.
type Rule struct {
	ID          int64
	Name        string
	Kind        Kind
	Service     string
	Environment string
	Operation   string
	Severity    Severity
	Enabled     bool
	Definition  Definition

	// SLOID is the objective a slo_burn rule watches. It is the one rule kind
	// whose subject is not a metric on a service but a promise about one, so
	// it is a column of its own rather than a field of Definition.
	SLOID int64

	// For is how long the condition must hold before anybody is told. A
	// condition true for one evaluation is a spike; one true for five minutes
	// is a problem.
	For time.Duration

	ChannelIDs []int64
	// EscalateAfter re-delivers a firing alert that nobody acknowledged, to
	// EscalationChannelIDs. Zero disables it.
	EscalateAfter        time.Duration
	EscalationChannelIDs []int64
}

// Sample is what the evaluator was able to observe for one series.
type Sample struct {
	Service     string
	Environment string
	Operation   string
	// Value is the metric at this evaluation, in the metric's own unit:
	// nanoseconds for latency, a 0..1 fraction for an error rate, per second
	// for a rate.
	Value float64
	// LastSeen is when the series last reported at all, which is what a
	// heartbeat rule reads and every other kind ignores.
	LastSeen time.Time
	// Missing says the series produced no data in the window. It is not the
	// same as a zero: no requests is not an error rate of zero, and treating
	// it as one fires every quiet Sunday.
	Missing bool
	// Baseline is the model's prediction, when there is one.
	Baseline *Band
	At       time.Time
}

// Band is a prediction and the spread around it.
type Band struct {
	Expected float64
	StdDev   float64
}

// Breach is the verdict on one sample: whether the condition holds, and the
// sentence a human reads.
type Breach struct {
	Firing  bool
	Value   float64
	Summary string
	// Err is set when the rule cannot be evaluated at all — an unimplemented
	// kind, a definition with no metric. It is not a breach and it is not
	// silence: the loop logs it, and the rule is visibly broken.
	Err error
}

// Evaluate applies one rule to one sample.
func (r Rule) Evaluate(s Sample, now time.Time) Breach {
	switch r.Kind {
	case KindThreshold:
		return r.evaluateThreshold(s)
	case KindBaselineDeviation:
		return r.evaluateBaseline(s)
	case KindHeartbeat:
		return r.evaluateHeartbeat(s, now)
	case KindSLOBurn:
		return Breach{Err: fmt.Errorf("alerting: slo_burn rules are evaluated from phase 13 onwards")}
	default:
		return Breach{Err: fmt.Errorf("alerting: unknown rule kind %q", r.Kind)}
	}
}

func (r Rule) evaluateThreshold(s Sample) Breach {
	if r.Definition.Metric == "" {
		return Breach{Err: fmt.Errorf("alerting: rule %q has no metric", r.Name)}
	}
	// A series with no data cannot breach a threshold. Reporting one would
	// turn every quiet period into an incident, which is what heartbeat rules
	// are for instead.
	if s.Missing {
		return Breach{}
	}

	firing := s.Value > r.Definition.Threshold
	if r.Definition.Comparator == Below {
		firing = s.Value < r.Definition.Threshold
	}
	return Breach{
		Firing: firing,
		Value:  s.Value,
		Summary: fmt.Sprintf("%s is %s (threshold %s %s)",
			r.Definition.Metric, FormatMetric(r.Definition.Metric, s.Value),
			r.comparator(), FormatMetric(r.Definition.Metric, r.Definition.Threshold)),
	}
}

func (r Rule) evaluateBaseline(s Sample) Breach {
	if s.Missing {
		return Breach{}
	}
	if s.Baseline == nil {
		// Not an error: a service that has been running for an hour has no
		// seasonal model yet, and saying so is better than firing on a
		// prediction that does not exist.
		return Breach{Summary: "no baseline has been fitted for this series yet"}
	}
	sigma := r.Definition.Sigma
	if sigma <= 0 {
		sigma = 3
	}
	// A model whose residuals are flat would make every deviation infinite, so
	// the spread has a floor of a whole unit of the metric's own scale.
	spread := s.Baseline.StdDev
	if spread <= 0 {
		spread = 1
	}

	deviation := (s.Value - s.Baseline.Expected) / spread
	firing := deviation >= sigma
	if r.Definition.Comparator == Below {
		firing = deviation <= -sigma
	}
	return Breach{
		Firing: firing,
		Value:  s.Value,
		Summary: fmt.Sprintf("%s is %s, %.1fσ from the predicted %s",
			r.Definition.Metric, FormatMetric(r.Definition.Metric, s.Value),
			deviation, FormatMetric(r.Definition.Metric, s.Baseline.Expected)),
	}
}

func (r Rule) evaluateHeartbeat(s Sample, now time.Time) Breach {
	stale := time.Duration(r.Definition.StaleAfterSeconds) * time.Second
	if stale <= 0 {
		stale = 5 * time.Minute
	}
	// A service that has never reported is not a service that stopped. Firing
	// on one would page somebody about a name that was mistyped in a rule.
	if s.LastSeen.IsZero() {
		return Breach{Summary: "this service has never reported"}
	}

	silent := now.Sub(s.LastSeen)
	return Breach{
		Firing:  silent > stale,
		Value:   silent.Seconds(),
		Summary: fmt.Sprintf("no telemetry for %s (allowed %s)", roundDuration(silent), stale),
	}
}

func (r Rule) comparator() string {
	if r.Definition.Comparator == Below {
		return "below"
	}
	return "above"
}

// FormatMetric renders a value in the unit its metric is measured in. The
// evaluator produces the sentence a human reads, rather than leaving four
// consumers to each guess whether a latency is seconds or nanoseconds.
func FormatMetric(metric Metric, value float64) string {
	switch metric {
	case MetricLatencyP99, MetricLatencyP50:
		return roundDuration(time.Duration(value)).String()
	case MetricErrorRate:
		return fmt.Sprintf("%.2f%%", value*100)
	case MetricRate:
		return fmt.Sprintf("%.1f/s", value)
	default:
		return fmt.Sprintf("%.3f", value)
	}
}

// roundDuration keeps a message readable: nobody needs nanosecond precision in
// a sentence that says a service has been silent for eleven minutes.
func roundDuration(d time.Duration) time.Duration {
	switch {
	case d >= time.Hour:
		return d.Round(time.Minute)
	case d >= time.Minute:
		return d.Round(time.Second)
	case d >= time.Second:
		return d.Round(10 * time.Millisecond)
	default:
		return d.Round(time.Microsecond)
	}
}

// ParseKind and ParseSeverity refuse anything the schema does not allow, so a
// bad value is rejected at the edge rather than stored and skipped forever.
func ParseKind(raw string) (Kind, error) {
	switch Kind(raw) {
	case KindThreshold, KindBaselineDeviation, KindHeartbeat, KindSLOBurn:
		return Kind(raw), nil
	default:
		return "", fmt.Errorf("alerting: unknown rule kind %q", raw)
	}
}

func ParseSeverity(raw string) (Severity, error) {
	switch Severity(strings.ToLower(raw)) {
	case SeverityInfo, SeverityWarning, SeverityCritical:
		return Severity(strings.ToLower(raw)), nil
	default:
		return "", fmt.Errorf("alerting: unknown severity %q", raw)
	}
}
