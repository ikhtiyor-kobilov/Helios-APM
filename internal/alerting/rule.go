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
	"slices"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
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
	// KindHealth is a health rule: critical and warning criteria, each a set
	// of conditions, applied to every tier or transaction in its scope. See
	// health.go.
	KindHealth Kind = "health"
	// KindLogMatch counts the log lines that match a search, a level and
	// attributes over the evaluation window. It is the rule a metric cannot
	// express: "OutOfMemoryError more than three times" or "the nightly job
	// stopped logging its success".
	KindLogMatch Kind = "log_match"
	// KindSynthetic watches the share of a synthetic check's runs that passed
	// over the window: availability that does not depend on real traffic.
	KindSynthetic Kind = "synthetic"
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

	// The health rule half. Scope is what it applies to, Application narrows
	// that to the tiers or transactions of one application, and MinCalls is
	// the traffic below which a subject is not judged — one failed call in
	// three is not a 33% error rate anybody should be woken for.
	Scope       Scope     `json:"scope,omitempty"`
	Application string    `json:"application,omitempty"`
	MinCalls    int       `json:"min_calls,omitempty"`
	Critical    *Criteria `json:"critical,omitempty"`
	Warning     *Criteria `json:"warning,omitempty"`

	// The log_match half: what a line must contain, its lowest level and the
	// attributes it must carry. Threshold and Comparator are the count's.
	Search     string            `json:"search,omitempty"`
	Level      string            `json:"level,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`

	// CheckID is the synthetic check a synthetic rule watches; Threshold is
	// then the lowest acceptable share of passing runs, 0..1.
	CheckID int64 `json:"check_id,omitempty"`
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
	// Origin is manual unless discovery provisioned this rule for a service it
	// had just seen for the first time.
	Origin Origin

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
	// Burn is the evaluated state of the objective a slo_burn rule watches.
	// The arithmetic is `internal/slo`'s and the queries are the runner's;
	// what arrives here is the verdict, so this package stays pure.
	Burn *BurnState
	At   time.Time
}

// BurnState is what a slo_burn rule is evaluated against.
type BurnState struct {
	// Objective names the promise, for the message.
	Objective string
	// Breached is whether any window pair tripped.
	Breached bool
	// Rate is the long-window burn rate of the worst pair that tripped, or the
	// worst rate seen when none did.
	Rate float64
	// Summary is the sentence slo.Describe produced: the rate, both windows
	// and what is left of the budget.
	Summary string
	// Phrase is Summary in catalogue form, set when a pair tripped.
	Phrase *model.Phrase
	// service, environment and operation attribute the alert to what the
	// objective is a promise about, which is where a fingerprint and a scope
	// check have to look. They are set by the runner and read by it.
	service     string
	environment string
	operation   string
	// Pair names which pair tripped, e.g. "critical 14.4x". The rule's
	// own severity still decides how loudly it is said — severity is what
	// silences match on and what channels route by, and a severity that
	// changed from tick to tick would slip past a silence somebody set.
	Pair string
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
	// Phrase is Summary in catalogue form, for the console to say in the
	// reader's language. Nil when it has none: the console then shows Summary
	// as it is.
	Phrase *model.Phrase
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
		return r.evaluateSLOBurn(s)
	case KindLogMatch:
		return r.evaluateLogMatch(s)
	case KindSynthetic:
		return r.evaluateSynthetic(s)
	case KindHealth:
		// A health rule fans out over its scope and is evaluated by the
		// runner subject by subject, never through this single-sample path.
		return Breach{Err: fmt.Errorf("alerting: rule %q is a health rule and has no single sample", r.Name)}
	default:
		return Breach{Err: fmt.Errorf("alerting: unknown rule kind %q", r.Kind)}
	}
}

// evaluateSLOBurn reads the verdict the runner computed. There is nothing to
// decide here beyond whether a pair tripped: the multi-window arithmetic is in
// internal/slo, where it is tested against hand-computed budgets.
func (r Rule) evaluateSLOBurn(s Sample) Breach {
	if r.SLOID <= 0 {
		return Breach{Err: fmt.Errorf("alerting: rule %q is a slo_burn rule with no objective", r.Name)}
	}
	if s.Burn == nil {
		// The objective was deleted, disabled, or could not be read. Silence
		// would be indistinguishable from "nothing is burning".
		return Breach{Err: fmt.Errorf("alerting: rule %q could not read objective %d", r.Name, r.SLOID)}
	}
	if !s.Burn.Breached {
		return Breach{Value: s.Burn.Rate}
	}
	return Breach{
		Firing:  true,
		Value:   s.Burn.Rate,
		Summary: s.Burn.Summary,
		Phrase:  s.Burn.Phrase,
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
			metricLabel(r.Definition.Metric), FormatMetric(r.Definition.Metric, s.Value),
			r.comparator(), FormatMetric(r.Definition.Metric, r.Definition.Threshold)),
		Phrase: model.Say("alert.threshold",
			"metric", metricTerm(r.Definition.Metric),
			"value", FormatMetric(r.Definition.Metric, s.Value),
			"side", "@alert.side."+r.comparator(),
			"threshold", FormatMetric(r.Definition.Metric, r.Definition.Threshold)),
	}
}

func (r Rule) evaluateLogMatch(s Sample) Breach {
	d := r.Definition
	// Without any of the three the rule counts every line the service writes,
	// which is a traffic rule wearing the wrong name.
	if d.Search == "" && d.Level == "" && len(d.Attributes) == 0 {
		return Breach{Err: fmt.Errorf("alerting: log rule %q matches every line; give it a search, a level or an attribute", r.Name)}
	}
	// Missing here means the count could not be read. Zero matching lines is a
	// real answer and is not missing; an unread count must neither fire nor
	// resolve, so it is an error the loop skips.
	if s.Missing {
		return Breach{Err: fmt.Errorf("alerting: log rule %q could not count its lines", r.Name)}
	}
	firing := s.Value > d.Threshold
	if d.Comparator == Below {
		firing = s.Value < d.Threshold
	}
	return Breach{
		Firing: firing,
		Value:  s.Value,
		Summary: fmt.Sprintf("%.0f log lines matched %s (threshold %s %.0f)",
			s.Value, d.logQuery(), r.comparator(), d.Threshold),
		Phrase: model.Say("alert.logs",
			"count", s.Value, "query", d.logQuery(),
			"side", "@alert.side."+r.comparator(), "threshold", d.Threshold),
	}
}

func (r Rule) evaluateSynthetic(s Sample) Breach {
	if r.Definition.CheckID <= 0 {
		return Breach{Err: fmt.Errorf("alerting: rule %q is a synthetic rule with no check", r.Name)}
	}
	if s.Missing {
		return Breach{Err: fmt.Errorf("alerting: synthetic check %d has no runs in the window; is the prober running?", r.Definition.CheckID)}
	}
	// Zero is "every run must pass", not "anything goes": a rule written with
	// no threshold is a rule about any failure.
	floor := r.Definition.Threshold
	if floor <= 0 {
		floor = 1
	}
	return Breach{
		Firing:  s.Value < floor,
		Value:   s.Value,
		Summary: fmt.Sprintf("synthetic check passed %.0f%% of runs (at least %.0f%% expected)", s.Value*100, floor*100),
		Phrase:  model.Say("alert.synthetic", "passed_ratio", s.Value, "floor_ratio", floor),
	}
}

// logQuery is what a log rule searches for, as a person would say it.
func (d Definition) logQuery() string {
	var parts []string
	if d.Search != "" {
		parts = append(parts, fmt.Sprintf("%q", d.Search))
	}
	if d.Level != "" {
		parts = append(parts, "level "+d.Level+"+")
	}
	keys := make([]string, 0, len(d.Attributes))
	for key := range d.Attributes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		parts = append(parts, key+"="+d.Attributes[key])
	}
	return strings.Join(parts, ", ")
}

func (r Rule) evaluateBaseline(s Sample) Breach {
	if s.Missing {
		return Breach{}
	}
	if s.Baseline == nil {
		// Not an error: a service that has been running for an hour has no
		// seasonal model yet, and saying so is better than firing on a
		// prediction that does not exist.
		return Breach{Summary: "no baseline has been fitted for this series yet", Phrase: model.Say("alert.baseline.none")}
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
		Summary: fmt.Sprintf("%s is %s, usually %s at this time (%+.1fσ)",
			metricLabel(r.Definition.Metric), FormatMetric(r.Definition.Metric, s.Value),
			FormatMetric(r.Definition.Metric, s.Baseline.Expected), deviation),
		Phrase: model.Say("alert.baseline",
			"metric", metricTerm(r.Definition.Metric),
			"value", FormatMetric(r.Definition.Metric, s.Value),
			"expected", FormatMetric(r.Definition.Metric, s.Baseline.Expected),
			"sigma", fmt.Sprintf("%+.1f", deviation)),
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
		return Breach{Summary: "this service has never reported", Phrase: model.Say("alert.heartbeat.never")}
	}

	silent := now.Sub(s.LastSeen)
	return Breach{
		Firing:  silent > stale,
		Value:   silent.Seconds(),
		Summary: fmt.Sprintf("no telemetry for %s (allowed %s)", roundDuration(silent), stale),
		Phrase: model.Say("alert.heartbeat",
			"silent_ns", float64(roundDuration(silent)), "allowed_ns", float64(stale)),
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
	case MetricLatencyP99, MetricLatencyP95, MetricLatencyP50:
		return roundDuration(time.Duration(value)).String()
	case MetricSlowShare, MetricStalledShare:
		return fmt.Sprintf("%.1f%%", value*100)
	case MetricErrorRate:
		return fmt.Sprintf("%.1f%%", value*100)
	case MetricRate:
		// Below ten a second, one decimal rounds a quiet service's whole
		// traffic to zero.
		if value < 10 {
			return fmt.Sprintf("%.2f req/s", value)
		}
		return fmt.Sprintf("%.1f req/s", value)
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
	case KindThreshold, KindBaselineDeviation, KindHeartbeat, KindSLOBurn, KindHealth, KindLogMatch, KindSynthetic:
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

// Origin says who wrote the rule down: a person, or discovery provisioning a
// newly seen service. See slo.Origin — the two are the same idea, kept in each
// domain package rather than shared, because neither package imports the other.
type Origin string

const (
	OriginManual    Origin = "manual"
	OriginAutomatic Origin = "automatic"
)
