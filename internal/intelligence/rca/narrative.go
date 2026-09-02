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
	return fmt.Sprintf("%s Most likely cause: %s (score %.2f). %s",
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
