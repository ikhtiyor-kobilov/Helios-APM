package alerting

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/notify"
)

// Rendering. One message per group, assembled here rather than in each channel,
// so what an operator reads on Telegram and what arrives on a webhook say the
// same thing.
//
// The shape is deliberate, and it is read top to bottom on a lock screen:
// how bad and where (the title), what is wrong in plain words (the headline),
// the number against the limit it broke, how long, what probably caused it,
// who is on call, and the buttons. An alert that says only "checkout p99 high"
// sends somebody to a laptop to find out what this message already knows.

// Render turns a group into the message that will be delivered.
//
// consoleURL is the base the buttons link to. When it is empty the buttons that
// need a link are dropped rather than rendered as a dead one: a button that
// goes nowhere is worse than no button.
func Render(group Group, notification Notification, consoleURL string, onCall []string, cause string) notify.Message {
	message := notify.Message{
		Severity: string(group.Severity()),
		Title:    prefix(notification, group.Severity()) + " · " + subject(group),
		DedupKey: group.Key,
		Resolved: notification == NotifyResolved,
	}

	var b strings.Builder
	if len(group.Alerts) == 1 {
		alert := group.Alerts[0]
		message.Headline = headline(alert.Rule, notification)
		writeDetails(&b, alert, notification)
	} else {
		message.Headline = plural(len(group.Alerts), "alert")
		if notification == NotifyResolved {
			message.Headline += " back to normal"
		}
		for _, alert := range group.Alerts {
			b.WriteString("• ")
			b.WriteString(where(alert.State, true))
			b.WriteString(": ")
			b.WriteString(alert.State.Summary)
			b.WriteString("\n")
		}
		if notification == NotifyResolved {
			if lasted := longestFiring(group); lasted > 0 {
				b.WriteString("⏱ Lasted up to ")
				b.WriteString(shortDuration(lasted))
				b.WriteString("\n")
			}
		}
	}

	if cause != "" && notification != NotifyResolved {
		// The RCA summary as it stood when the alert fired. It is the
		// difference between a page that starts an investigation and one that
		// finishes it.
		b.WriteString("\n🔎 Likely cause: ")
		b.WriteString(cause)
		b.WriteString("\n")
	}
	if len(group.Alerts) == 1 {
		if runbook := runbookOf(group.Alerts[0]); runbook != "" {
			b.WriteString("📘 Runbook: ")
			b.WriteString(runbook)
			b.WriteString("\n")
		}
	}
	if len(onCall) > 0 {
		b.WriteString("👤 On call: ")
		b.WriteString(strings.Join(onCall, ", "))
		b.WriteString("\n")
	}
	if notification == NotifyEscalation {
		b.WriteString("\n❗ Nobody has acknowledged this yet.\n")
	}
	if name := ruleName(group); name != "" {
		b.WriteString("\nRule: ")
		b.WriteString(name)
	}
	message.Body = strings.TrimSpace(b.String())

	// A single-alert group carries its fingerprint, which is what the buttons
	// act on. A group of several has no single thing to acknowledge, so it
	// links instead — acknowledging six alerts with one tap is a way to lose
	// five of them.
	if len(group.Alerts) == 1 {
		alert := group.Alerts[0]
		message.Fingerprint = alert.State.Fingerprint
		message.URL = alertURL(consoleURL, alert.State.Fingerprint)
		if notification != NotifyResolved {
			message.Buttons = append(message.Buttons,
				notify.Button{Label: "Acknowledge", Action: notify.ActionAck, Data: alert.State.Fingerprint},
				notify.Button{Label: "Silence 1h", Action: notify.ActionSilence, Data: alert.State.Fingerprint},
			)
		}
	} else {
		message.URL = strings.TrimRight(consoleURL, "/") + "/alerts"
	}

	if message.URL != "" && consoleURL != "" {
		message.Buttons = append(message.Buttons,
			notify.Button{Label: "Open", Action: notify.ActionOpen, Data: message.URL})
	}
	return message
}

// writeDetails is the body of a single-alert message: the measured value, the
// limit it is held to, how long, and where. The value and the limit are on
// separate lines because "12.40%" means nothing until the reader sees "5%"
// directly under it.
func writeDetails(b *strings.Builder, alert Alert, notification Notification) {
	rule, state := alert.Rule, alert.State
	switch rule.Kind {
	case KindThreshold:
		fmt.Fprintf(b, "📊 %s: %s\n", metricLabel(rule.Definition.Metric),
			FormatMetric(rule.Definition.Metric, state.Value))
		fmt.Fprintf(b, "🎯 Limit: must stay %s %s\n", allowedSide(rule.Definition.Comparator),
			FormatMetric(rule.Definition.Metric, rule.Definition.Threshold))
	case KindHeartbeat:
		stale := time.Duration(rule.Definition.StaleAfterSeconds) * time.Second
		if stale <= 0 {
			stale = 5 * time.Minute
		}
		if notification == NotifyResolved {
			b.WriteString("📊 Data is arriving again\n")
		} else {
			fmt.Fprintf(b, "📊 Last data: %s ago\n",
				shortDuration(time.Duration(state.Value*float64(time.Second))))
		}
		fmt.Fprintf(b, "🎯 Limit: at most %s without data\n", shortDuration(stale))
	default:
		// A baseline deviation or a burn rate: the evaluator's sentence
		// already pairs the value with what it was expected to be.
		if state.Summary != "" {
			fmt.Fprintf(b, "📊 %s\n", state.Summary)
		}
	}

	switch {
	case notification == NotifyResolved:
		if state.FiringSince != nil {
			if lasted := state.Since.Sub(*state.FiringSince); lasted > 0 {
				fmt.Fprintf(b, "⏱ Lasted %s\n", shortDuration(lasted))
			}
		}
	case state.FiringSince != nil:
		since := state.FiringSince.UTC().Format("15:04 UTC")
		if ongoing := state.LastEvaluatedAt.Sub(*state.FiringSince); !state.LastEvaluatedAt.IsZero() && ongoing >= time.Minute {
			fmt.Fprintf(b, "⏱ Ongoing for %s · since %s\n", shortDuration(ongoing), since)
		} else {
			fmt.Fprintf(b, "⏱ Started %s\n", since)
		}
	}

	if place := where(state, false); place != "" {
		fmt.Fprintf(b, "🌍 %s\n", place)
	}
}

// headline says what is wrong without a number or a metric name in it, so the
// person who reads only one line still knows whether to get up.
func headline(rule Rule, notification Notification) string {
	if notification == NotifyResolved {
		return "Back to normal"
	}
	below := rule.Definition.Comparator == Below
	switch rule.Kind {
	case KindHeartbeat:
		return "Service stopped sending data"
	case KindSLOBurn:
		return "Error budget is burning fast"
	case KindSynthetic:
		return "Synthetic check is failing"
	case KindLogMatch:
		if below {
			return "An expected log line stopped"
		}
		return "A log line keeps appearing"
	case KindHealth:
		// The level is the news: a health rule's two series share a name, and
		// "critical" is what tells the reader the warning just got worse.
		if rule.Severity == SeverityCritical {
			return "Health rule is critical"
		}
		return "Health rule warning"
	case KindThreshold:
		switch rule.Definition.Metric {
		case MetricErrorRate:
			if below {
				return "Error rate is unusually low"
			}
			return "Errors are up"
		case MetricLatencyP99, MetricLatencyP50:
			if below {
				return "Responses are unusually fast"
			}
			return "Requests are slow"
		case MetricRate:
			if below {
				return "Traffic dropped"
			}
			return "Traffic is above the limit"
		}
	case KindBaselineDeviation:
		switch rule.Definition.Metric {
		case MetricErrorRate:
			if below {
				return "Fewer errors than usual"
			}
			return "More errors than usual"
		case MetricLatencyP99, MetricLatencyP50:
			if below {
				return "Faster than usual"
			}
			return "Slower than usual"
		case MetricRate:
			if below {
				return "Less traffic than usual"
			}
			return "More traffic than usual"
		}
	}
	return rule.Name
}

// metricLabel is the name a person uses for a metric, not the column name.
// metricTerm is a metric's name as a catalogue term, so a phrase can say it
// in the reader's language; a metric the catalogue does not know is passed as
// it is written.
func metricTerm(metric Metric) string {
	switch metric {
	case MetricLatencyP99, MetricLatencyP50, MetricLatencyP95, MetricSlowShare,
		MetricStalledShare, MetricErrorRate, MetricRate:
		return "@alert.metric." + string(metric)
	default:
		return string(metric)
	}
}

func metricLabel(metric Metric) string {
	switch metric {
	case MetricLatencyP99:
		return "p99 latency"
	case MetricLatencyP50:
		return "p50 latency"
	case MetricLatencyP95:
		return "p95 latency"
	case MetricSlowShare:
		return "Slow calls"
	case MetricStalledShare:
		return "Stalled calls"
	case MetricErrorRate:
		return "Error rate"
	case MetricRate:
		return "Traffic"
	default:
		return string(metric)
	}
}

// allowedSide turns the direction a rule fires in into the direction the value
// is meant to stay in, which is how a limit is read.
func allowedSide(comparator Comparator) string {
	if comparator == Below {
		return "above"
	}
	return "below"
}

// where is the environment and the operation, the two things that say which
// part of a service is in trouble. withService prefixes the service name, for
// the lines of a multi-alert message where the title cannot carry it.
func where(state State, withService bool) string {
	parts := make([]string, 0, 3)
	if withService {
		parts = append(parts, state.Service)
	}
	if state.Environment != "" {
		parts = append(parts, state.Environment)
	}
	if state.Operation != "" {
		parts = append(parts, state.Operation)
	}
	return strings.Join(parts, " · ")
}

// subject is the title's second half: the service, or the services, affected.
func subject(group Group) string {
	services := make([]string, 0, len(group.Alerts))
	seen := make(map[string]struct{}, len(group.Alerts))
	for _, alert := range group.Alerts {
		if _, ok := seen[alert.State.Service]; ok {
			continue
		}
		seen[alert.State.Service] = struct{}{}
		services = append(services, alert.State.Service)
	}
	sort.Strings(services)
	return strings.Join(services, ", ")
}

// ruleName is the rule the message is about, when there is exactly one. It goes
// last: it is what to search for in the console, not what to read first.
func ruleName(group Group) string {
	name := ""
	for _, alert := range group.Alerts {
		if name != "" && alert.Rule.Name != name {
			return ""
		}
		name = alert.Rule.Name
	}
	return name
}

// prefix is the first thing read on a phone's lock screen, so it says how bad
// before it says anything else.
func prefix(notification Notification, severity Severity) string {
	if notification == NotifyResolved {
		return "✅ RESOLVED"
	}
	label := "⚠️ WARNING"
	switch severity {
	case SeverityCritical:
		label = "🔴 CRITICAL"
	case SeverityInfo:
		label = "ℹ️ INFO"
	}
	if notification == NotifyEscalation {
		return label + " · STILL FIRING"
	}
	return label
}

// shortDuration is a duration as a person writes it: "30m", "1h5m", "45s" —
// not Go's "30m0s". Above a minute the seconds are noise.
func shortDuration(d time.Duration) string {
	if d >= time.Minute {
		d = d.Round(time.Minute)
	} else {
		d = d.Round(time.Second)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// longestFiring is how long the worst member of the group was firing, measured
// from when it started rather than from when it was last evaluated.
func longestFiring(group Group) time.Duration {
	longest := time.Duration(0)
	for _, alert := range group.Alerts {
		if alert.State.FiringSince == nil {
			continue
		}
		if lasted := alert.State.Since.Sub(*alert.State.FiringSince); lasted > longest {
			longest = lasted
		}
	}
	return longest
}

// runbookOf is filled by the runner from the service registry, through the
// rule's own annotation. It is a function so the lookup stays in one place when
// phase 15 adds incident links beside it.
func runbookOf(alert Alert) string { return alert.Runbook }

func alertURL(consoleURL, fingerprint string) string {
	if consoleURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/alerts?alert=%s", strings.TrimRight(consoleURL, "/"), url.QueryEscape(fingerprint))
}
