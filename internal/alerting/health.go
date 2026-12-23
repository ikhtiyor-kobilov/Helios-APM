package alerting

import (
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// Health rules: the classic APM shape, kept deterministic.
//
// A threshold rule is one metric on one service at one severity. A health rule
// is what an operator actually writes down about a service or a transaction:
// "critical when the error rate is above 10% and calls are slower than three
// times the hour before; warning when either is half that". So it carries two
// sets of criteria — critical and warning — each a list of conditions joined
// by all or any, and it is applied to everything in its scope at once: every
// tier, every business transaction, or those of one application.
//
// Each subject in scope becomes up to two alert series, one per level, each
// with a fixed severity. Severity is what silences match and channels route
// on, so it must not change under a series from one tick to the next; instead
// the warning series is quiet whenever the critical one holds, and a warning
// that becomes critical reads as the warning resolving and the critical firing.
// That is how the upgrade is told without a series changing its severity.

// Scope is what a health rule is applied to.
type Scope string

const (
	// ScopeService applies the rule to tiers: one named service, every
	// service, or every service of one application.
	ScopeService Scope = "service"
	// ScopeTransaction applies it to business transactions: one, every one of
	// a service, every one of an application, or all of them.
	ScopeTransaction Scope = "transaction"
	// ScopeDatabase applies it to the databases the estate calls, measured
	// from the client spans of the services that call them: one by name,
	// every one, or every one an application's services call.
	ScopeDatabase Scope = "database"
)

// Match joins the conditions of one criteria.
type Match string

const (
	MatchAll Match = "all"
	MatchAny Match = "any"
)

// Metrics only a health rule reads. The latency and rate metrics are shared
// with threshold rules.
const (
	MetricLatencyP95 Metric = "latency_p95"
	// MetricSlowShare is the share of a transaction's calls slower than three
	// times its own baseline; MetricStalledShare the share slower than five.
	// Only a transaction has a baseline to be slower than.
	MetricSlowShare    Metric = "slow_share"
	MetricStalledShare Metric = "stalled_share"
)

// Condition is one comparison. With Relative set, Threshold is a multiple of
// the same metric over the hour before the evaluation window — "p95 above
// three times what it was" — which is what makes one rule right for a 2ms
// cache read and a 2s report.
type Condition struct {
	Metric     Metric     `json:"metric"`
	Comparator Comparator `json:"comparator"`
	Threshold  float64    `json:"threshold"`
	Relative   bool       `json:"relative,omitempty"`
}

// Criteria is one level of a health rule.
type Criteria struct {
	Match      Match       `json:"match"`
	Conditions []Condition `json:"conditions"`
}

// maxConditions bounds one criteria. Past eight, a rule is a query language,
// and nobody can read the notification it produces.
const maxConditions = 8

// Subject is one thing a health rule is evaluated on: a tier or a business
// transaction, its numbers now and over the hour before.
type Subject struct {
	Service   string
	Operation string
	Now       model.RED
	// Before is the hour before the window, nil when it was not seen then. A
	// relative condition with nothing to be relative to is unmeasured.
	Before *model.RED
	// Health is a transaction's scorecard, which the share metrics read.
	Health *model.TransactionHealth
}

// HealthVerdict is a health rule's answer for one subject.
type HealthVerdict struct {
	// Level is the severity whose criteria hold, critical first; empty when
	// neither does.
	Level Severity
	// Summary is the sentence for the level that holds, or for critical when
	// nothing does.
	Summary string
	// Phrase is Summary in catalogue form, and Metric what its first
	// condition measured. Both are set only when a level holds.
	Phrase *model.Phrase
	Metric Metric
}

// EvaluateHealth applies a health rule to one subject.
func (r Rule) EvaluateHealth(s Subject) HealthVerdict {
	if r.Definition.MinCalls > 0 && s.Now.Calls < uint64(r.Definition.MinCalls) {
		return HealthVerdict{Summary: fmt.Sprintf("%d calls, under the %d the rule needs before it judges",
			s.Now.Calls, r.Definition.MinCalls)}
	}
	if c := r.Definition.Critical; c != nil {
		if v := c.evaluate(s); v.holds {
			return HealthVerdict{Level: SeverityCritical, Summary: v.sentence, Phrase: v.phrase, Metric: v.metric}
		}
	}
	if w := r.Definition.Warning; w != nil {
		if v := w.evaluate(s); v.holds {
			return HealthVerdict{Level: SeverityWarning, Summary: v.sentence, Phrase: v.phrase, Metric: v.metric}
		}
	}
	return HealthVerdict{}
}

// held is a condition's answer, or a criteria's: the sentence, the same in
// catalogue form, and the metric it is about.
type held struct {
	holds    bool
	sentence string
	phrase   *model.Phrase
	metric   Metric
}

// evaluate joins the conditions. A condition nobody measured — a latency with
// no calls, a relative condition with no hour before — cannot confirm an
// "all", and does not count towards an "any": it leaves the decision rather
// than voting in it.
func (c Criteria) evaluate(s Subject) held {
	var all []held
	for _, condition := range c.Conditions {
		v := condition.evaluate(s)
		switch {
		case v.holds && c.Match == MatchAny:
			return v
		case v.holds:
			all = append(all, v)
		case c.Match != MatchAny:
			return held{}
		}
	}
	if c.Match == MatchAny || len(all) == 0 {
		return held{}
	}
	if len(all) == 1 {
		return all[0]
	}
	sentences := make([]string, 0, len(all))
	phrases := make([]*model.Phrase, 0, len(all))
	for _, v := range all {
		sentences = append(sentences, v.sentence)
		phrases = append(phrases, v.phrase)
	}
	return held{holds: true, sentence: strings.Join(sentences, " and "),
		phrase: model.Say("alert.health.all", "parts", phrases), metric: all[0].metric}
}

// evaluate says whether one condition holds, with its sentence. An unmeasured
// condition does not hold.
func (c Condition) evaluate(s Subject) held {
	value, ok := metricOf(c.Metric, s.Now, s.Health)
	if !ok {
		return held{}
	}
	valueArg, valueSaid := metricArg(c.Metric, "value", value)
	if c.Relative {
		if s.Before == nil {
			return held{}
		}
		before, ok := metricOf(c.Metric, *s.Before, nil)
		if !ok || before <= 0 {
			return held{}
		}
		ratio := value / before
		holds := ratio > c.Threshold
		if c.Comparator == Below {
			holds = ratio < c.Threshold
		}
		return held{holds: holds, metric: c.Metric,
			sentence: fmt.Sprintf("%s is %s, %.1f× the hour before (%s %.1f×)",
				metricLabel(c.Metric), FormatMetric(c.Metric, value), ratio, symbol(c.Comparator), c.Threshold),
			phrase: model.Say("alert.health.relative", "metric", metricTerm(c.Metric),
				valueArg, valueSaid, "ratio_x", ratio, "threshold_x", c.Threshold, "side", c.side())}
	}
	holds := value > c.Threshold
	if c.Comparator == Below {
		holds = value < c.Threshold
	}
	thresholdArg, threshold := metricArg(c.Metric, "threshold", c.Threshold)
	return held{holds: holds, metric: c.Metric,
		sentence: fmt.Sprintf("%s is %s (%s %s)",
			metricLabel(c.Metric), FormatMetric(c.Metric, value), symbol(c.Comparator), FormatMetric(c.Metric, c.Threshold)),
		phrase: model.Say("alert.health", "metric", metricTerm(c.Metric), valueArg, valueSaid, thresholdArg, threshold, "side", c.side())}
}

func (c Condition) side() string {
	if c.Comparator == Below {
		return "@alert.side.below"
	}
	return "@alert.side.above"
}

// metricOf reads one metric off a subject, and says whether it was measured.
// A window with no calls has a rate of zero — that is a measurement, and the
// one a "traffic stopped" condition is written against — but no latency and no
// error rate.
func metricOf(metric Metric, red model.RED, health *model.TransactionHealth) (float64, bool) {
	if metric == MetricRate {
		return red.CallsPerSec, true
	}
	if red.Calls == 0 {
		return 0, false
	}
	// A percentile of fewer calls than it needs is their slowest one, not a
	// percentile: unmeasured, like a latency with no calls.
	if red.Calls < minCallsFor(metric) {
		return 0, false
	}
	switch metric {
	case MetricLatencyP50:
		return float64(red.Latency.P50), true
	case MetricLatencyP95:
		return float64(red.Latency.P95), true
	case MetricLatencyP99:
		return float64(red.Latency.P99), true
	case MetricErrorRate:
		return red.ErrorRate, true
	case MetricSlowShare, MetricStalledShare:
		if health == nil || health.BaselineNs == 0 {
			return 0, false
		}
		count := health.VerySlow + health.Stalled
		if metric == MetricSlowShare {
			count += health.Slow
		}
		return float64(count) / float64(red.Calls), true
	default:
		return 0, false
	}
}

func symbol(c Comparator) string {
	if c == Below {
		return "<"
	}
	return ">"
}

// ValidateHealth refuses a health rule the evaluator could not apply, so a bad
// definition is a 400 when it is saved rather than a rule that never fires.
func ValidateHealth(d Definition) error {
	switch d.Scope {
	case ScopeService, ScopeTransaction, ScopeDatabase:
	default:
		return fmt.Errorf("a health rule's scope is service, transaction or database")
	}
	if d.Critical == nil && d.Warning == nil {
		return fmt.Errorf("a health rule needs critical or warning criteria")
	}
	if d.MinCalls < 0 {
		return fmt.Errorf("min_calls cannot be negative")
	}
	for level, criteria := range map[string]*Criteria{"critical": d.Critical, "warning": d.Warning} {
		if criteria == nil {
			continue
		}
		if criteria.Match != MatchAll && criteria.Match != MatchAny {
			return fmt.Errorf("%s.match is all or any", level)
		}
		if len(criteria.Conditions) == 0 || len(criteria.Conditions) > maxConditions {
			return fmt.Errorf("%s has 1 to %d conditions", level, maxConditions)
		}
		for i, condition := range criteria.Conditions {
			if err := validateCondition(d.Scope, condition); err != nil {
				return fmt.Errorf("%s.conditions[%d]: %w", level, i, err)
			}
		}
	}
	return nil
}

func validateCondition(scope Scope, c Condition) error {
	switch c.Metric {
	case MetricLatencyP50, MetricLatencyP95, MetricLatencyP99, MetricErrorRate, MetricRate:
	case MetricSlowShare, MetricStalledShare:
		if scope != ScopeTransaction {
			return fmt.Errorf("%s is graded against a transaction's baseline, so it needs the transaction scope", c.Metric)
		}
		if c.Relative {
			return fmt.Errorf("%s is already relative to the transaction's baseline", c.Metric)
		}
	default:
		return fmt.Errorf("unknown metric %q", c.Metric)
	}
	if c.Comparator != Above && c.Comparator != Below {
		return fmt.Errorf("comparator is > or <")
	}
	if c.Threshold < 0 {
		return fmt.Errorf("threshold cannot be negative")
	}
	if c.Relative && c.Threshold == 0 {
		return fmt.Errorf("a relative threshold is a multiple, and zero times anything is zero")
	}
	return nil
}

// HealthFingerprint names one level's series for one subject. The level is in
// the hash so the critical and warning series of one subject are two alerts,
// each with a severity of its own that never changes.
func HealthFingerprint(ruleID int64, service, environment, operation string, level Severity) string {
	return Fingerprint(ruleID, service, environment, operation+"\x00"+string(level))
}
