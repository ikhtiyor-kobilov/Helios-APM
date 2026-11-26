package rca

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The output of RCA is a sentence with citations, not a chart. It is built
// here rather than in the console so an alert, a webhook and the UI all say
// the same thing, with the same numbers, in the same words.

// narrate is the one-line answer: what happened, and what most likely caused
// it.
func narrate(symptom model.RCASymptom, shift model.ChangePoint, causes []model.RCACause) string {
	head := fmt.Sprintf("%s %s %s from %s to %s at %s.",
		subjectOf(symptom),
		metricPhrase(symptom.Metric),
		verb(shift.Delta()),
		formatValue(symptom.Metric, shift.Before),
		formatValue(symptom.Metric, shift.After),
		formatTime(shift.Timestamp))

	if len(causes) == 0 {
		return head + " No downstream candidate accounts for it."
	}
	top := causes[0]
	return fmt.Sprintf("%s Strongest evidence: %s (score %.2f). %s",
		head, top.Subject(), top.Score, top.Summary)
}

// summarize is one candidate's own sentence, carrying every number that put it
// where it is in the ranking.
func summarize(symptom model.RCASymptom, shift model.ChangePoint, cause model.RCACause) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s %s %s from %s to %s",
		cause.Subject(),
		metricPhrase(cause.MetricLabel),
		verb(cause.Evidence.Delta),
		formatValue(cause.MetricLabel, cause.Evidence.Before),
		formatValue(cause.MetricLabel, cause.Evidence.After))

	if cp := cause.Evidence.ChangePoint; cp != nil {
		fmt.Fprintf(&b, " at %s", formatTime(cp.Timestamp))
		switch lead := cause.Evidence.LeadSeconds; {
		case lead > 0:
			fmt.Fprintf(&b, ", %s before %s", formatGap(lead), symptom.Service)
		case lead < 0:
			fmt.Fprintf(&b, ", %s after %s", formatGap(-lead), symptom.Service)
		default:
			fmt.Fprintf(&b, ", in the same bucket as %s", symptom.Service)
		}
	}
	b.WriteString(".")

	if c := cause.Change; c != nil && cause.Evidence.ChangeProximitySeconds != nil {
		gap := *cause.Evidence.ChangeProximitySeconds
		when := "earlier"
		if c.OccurredAt.After(referenceOf(cause, shift)) {
			when = "later"
		}
		fmt.Fprintf(&b, " %s %s landed %s %s.",
			capitalize(c.Kind), c.Label(), formatGap(gap), when)
	}

	fmt.Fprintf(&b, " Correlation %.2f over %d buckets.",
		cause.Evidence.Correlation, cause.Evidence.SampleCount)

	if cause.Evidence.Contribution > 0 {
		fmt.Fprintf(&b, " Accounts for %.0f%% of %s's change.",
			100*math.Min(cause.Evidence.Contribution, 1), symptom.Service)
	}
	return b.String()
}

// referenceOf is the moment a change is compared against: when the candidate
// moved, or when the symptom did if the candidate has no shift of its own.
func referenceOf(cause model.RCACause, shift model.ChangePoint) time.Time {
	if cp := cause.Evidence.ChangePoint; cp != nil {
		return cp.Timestamp
	}
	return shift.Timestamp
}

// capitalize starts a sentence with a change kind: "deploy" -> "Deploy".
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func verb(delta float64) string {
	if delta < 0 {
		return "fell"
	}
	return "rose"
}

// metricPhrase is how a metric is named in a sentence, as opposed to how it is
// named on the wire.
func metricPhrase(m model.MetricKind) string {
	switch m {
	case model.MetricLatencyP99:
		return "p99 latency"
	case model.MetricLatencyP50:
		return "p50 latency"
	case model.MetricErrorRate:
		return "error rate"
	case model.MetricRate:
		return "throughput"
	default:
		return string(m)
	}
}

// formatValue renders a value in the unit its metric is measured in. Latency
// is stored in nanoseconds everywhere, and a sentence that said "300000000"
// would be useless.
func formatValue(m model.MetricKind, v float64) string {
	switch m {
	case model.MetricLatencyP99, model.MetricLatencyP50:
		return formatDuration(time.Duration(v))
	case model.MetricErrorRate:
		return fmt.Sprintf("%.2f%%", 100*v)
	case model.MetricRate:
		return fmt.Sprintf("%.1f/s", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func formatDuration(d time.Duration) string {
	switch {
	case d >= time.Second:
		return fmt.Sprintf("%.2fs", d.Seconds())
	case d >= time.Millisecond:
		return fmt.Sprintf("%.0fms", float64(d)/float64(time.Millisecond))
	case d >= time.Microsecond:
		return fmt.Sprintf("%.0fµs", float64(d)/float64(time.Microsecond))
	default:
		return fmt.Sprintf("%dns", d.Nanoseconds())
	}
}

// formatGap renders a number of seconds the way an operator says it.
func formatGap(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	minutes := int(d.Minutes())
	if rest := int(d.Seconds()) % 60; rest != 0 {
		return fmt.Sprintf("%dm %ds", minutes, rest)
	}
	return fmt.Sprintf("%dm", minutes)
}

// formatTime is the wall clock of the incident. Everything is stored in UTC,
// and the console renders its own local time beside this.
func formatTime(t time.Time) string { return t.UTC().Format("15:04:05 UTC") }

// The same sentences as catalogue phrases, for the console to say in the
// reader's language (model.Phrase). The English above stays the API's
// default and what a webhook reads; these carry the same numbers.

// narratePhrase is narrate's sentence as a phrase.
func narratePhrase(symptom model.RCASymptom, shift model.ChangePoint, causes []model.RCACause) *model.Phrase {
	head := movePhrase(subjectOf(symptom), symptom.Metric, shift.Delta(), shift.Before, shift.After, &shift.Timestamp)
	if len(causes) == 0 {
		return model.Say("say.rca.narrative.none", "shift", head)
	}
	top := causes[0]
	return model.Say("say.rca.narrative", "shift", head,
		"cause", top.Subject(), "score", math.Round(top.Score*100)/100, "summary", top.SummaryPhrase)
}

// unchangedPhrase is the narrative when the symptom never shifted.
func unchangedPhrase(symptom model.RCASymptom) *model.Phrase {
	return model.Say("say.rca.unchanged", "subject", subjectOf(symptom), "metric", metricTerm(symptom.Metric))
}

// summaryPhrase is summarize's sentence as a phrase: its clauses as a list,
// so a translation orders each clause's own words and the list stays in the
// order of the evidence.
func summaryPhrase(symptom model.RCASymptom, shift model.ChangePoint, cause model.RCACause) *model.Phrase {
	parts := []*model.Phrase{
		movePhrase(cause.Subject(), cause.MetricLabel, cause.Evidence.Delta, cause.Evidence.Before, cause.Evidence.After, nil),
	}

	if cp := cause.Evidence.ChangePoint; cp != nil {
		switch lead := cause.Evidence.LeadSeconds; {
		case lead > 0:
			parts = append(parts, model.Say("say.rca.timing.before", "at", cp.Timestamp, "gap_ns", secondsNS(lead), "service", symptom.Service))
		case lead < 0:
			parts = append(parts, model.Say("say.rca.timing.after", "at", cp.Timestamp, "gap_ns", secondsNS(-lead), "service", symptom.Service))
		default:
			parts = append(parts, model.Say("say.rca.timing.same", "at", cp.Timestamp, "service", symptom.Service))
		}
	}

	if c := cause.Change; c != nil && cause.Evidence.ChangeProximitySeconds != nil {
		key := "say.rca.change.earlier"
		if c.OccurredAt.After(referenceOf(cause, shift)) {
			key = "say.rca.change.later"
		}
		parts = append(parts, model.Say(key, "kind", changeKindTerm(c.Kind), "change", c.Label(),
			"gap_ns", secondsNS(*cause.Evidence.ChangeProximitySeconds)))
	}

	parts = append(parts, model.Say("say.rca.correlation",
		"correlation", math.Round(cause.Evidence.Correlation*100)/100, "buckets", cause.Evidence.SampleCount))

	if cause.Evidence.Contribution > 0 {
		parts = append(parts, model.Say("say.rca.contribution",
			"share_ratio", math.Min(cause.Evidence.Contribution, 1), "service", symptom.Service))
	}
	return model.Say("say.rca.summary", "parts", parts)
}

// movePhrase is "<subject>'s <metric> rose from <before> to <after>", at a
// moment when one is given.
func movePhrase(subject string, metric model.MetricKind, delta, before, after float64, at *time.Time) *model.Phrase {
	key := "say.rca.rose"
	if delta < 0 {
		key = "say.rca.fell"
	}
	pairs := []any{"subject", subject, "metric", metricTerm(metric),
		"before", valuePhrase(metric, before), "after", valuePhrase(metric, after)}
	if at != nil {
		key += ".at"
		pairs = append(pairs, "at", *at)
	}
	return model.Say(key, pairs...)
}

// valuePhrase is a measurement in its unit: the argument's suffix tells the
// console how to format it.
func valuePhrase(m model.MetricKind, v float64) *model.Phrase {
	switch m {
	case model.MetricLatencyP99, model.MetricLatencyP95, model.MetricLatencyP50:
		return model.Say("say.rca.value", "value_ns", v)
	case model.MetricErrorRate:
		return model.Say("say.rca.value", "value_ratio", v)
	case model.MetricRate:
		return model.Say("say.rca.value", "value_rate", v)
	default:
		return model.Say("say.rca.value", "value", math.Round(v*100)/100)
	}
}

func metricTerm(m model.MetricKind) string {
	switch m {
	case model.MetricLatencyP99:
		return model.Term("say.rca.metric.latency_p99")
	case model.MetricLatencyP95:
		return model.Term("say.rca.metric.latency_p95")
	case model.MetricLatencyP50:
		return model.Term("say.rca.metric.latency_p50")
	case model.MetricErrorRate:
		return model.Term("say.rca.metric.error_rate")
	case model.MetricRate:
		return model.Term("say.rca.metric.rate")
	default:
		return string(m)
	}
}

// changeKindTerm names a change kind in the reader's words when it is one the
// change log defines; a kind a script made up is shown as it was written.
func changeKindTerm(kind string) string {
	switch kind {
	case "deploy", "rollback", "config", "feature_flag", "scale":
		return model.Term("changes.kind." + kind)
	}
	return kind
}

func secondsNS(seconds float64) float64 { return seconds * float64(time.Second) }
