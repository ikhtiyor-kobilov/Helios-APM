package alerting

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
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

// RenderOptions is what a message needs besides its alerts.
type RenderOptions struct {
	// ConsoleURL is the base the buttons link to. When it is empty the
	// buttons that need a link are dropped rather than rendered as a dead
	// one: a button that goes nowhere is worse than no button.
	ConsoleURL string
	OnCall     []string
	// Language is what the message is written in; empty is English. The
	// names in it — services, operations, the rule's own name — are never
	// translated.
	Language i18n.Locale
}

// say writes in one language. English keeps the engine's own sentences
// (Summary, Cause) word for word, which is what webhooks and tests read; the
// other two say the phrase beside them.
type say struct{ lang i18n.Locale }

func (s say) t(key string, pairs ...any) string { return i18n.Text(s.lang, key, pairs...) }

func (s say) sentence(phrase *model.Phrase, english string) string {
	if s.lang == i18n.EN {
		return english
	}
	return i18n.Say(s.lang, phrase, english)
}

// duration is "30m", "1h5m" in English as it always was, and words in the
// other two: "1 soat 5 daqiqa".
func (s say) duration(d time.Duration) string {
	if s.lang == i18n.EN {
		return shortDuration(d)
	}
	return i18n.Span(s.lang, d.Round(time.Second))
}

// Render turns a group into the message that will be delivered.
func Render(group Group, notification Notification, opts RenderOptions) notify.Message {
	s := say{lang: opts.Language}
	if _, ok := i18n.Parse(string(s.lang)); !ok {
		s.lang = i18n.EN
	}
	consoleURL := opts.ConsoleURL

	message := notify.Message{
		Severity: string(group.Severity()),
		Title:    s.prefix(notification, group.Severity()) + " · " + subject(group),
		DedupKey: group.Key,
		Resolved: notification == NotifyResolved,
	}

	var b strings.Builder
	if len(group.Alerts) == 1 {
		alert := group.Alerts[0]
		message.Headline = s.headline(alert.Rule, notification)
		s.writeDetails(&b, alert, notification)
	} else {
		key := "notify.alerts"
		if notification == NotifyResolved {
			key = "notify.alerts.resolved"
		}
		message.Headline = s.t(key, "count", len(group.Alerts))
		for _, alert := range group.Alerts {
			b.WriteString("• ")
			b.WriteString(where(alert.State, true))
			b.WriteString(": ")
			b.WriteString(s.sentence(alert.State.SummaryPhrase, alert.State.Summary))
			b.WriteString("\n")
		}
		if notification == NotifyResolved {
			if lasted := longestFiring(group); lasted > 0 {
				b.WriteString("⏱ " + s.t("notify.lastedUpTo", "duration", s.duration(lasted)) + "\n")
			}
		}
	}

	if cause, phrase := causeOf(group); cause != "" && notification != NotifyResolved {
		// The RCA summary as it stood when the alert fired. It is the
		// difference between a page that starts an investigation and one that
		// finishes it.
		b.WriteString("\n🔎 " + s.t("notify.cause", "cause", s.sentence(phrase, cause)) + "\n")
	}
	if len(group.Alerts) == 1 {
		if runbook := runbookOf(group.Alerts[0]); runbook != "" {
			b.WriteString("📘 " + s.t("notify.runbook", "url", runbook) + "\n")
		}
	}
	if len(opts.OnCall) > 0 {
		b.WriteString("👤 " + s.t("notify.onCall", "people", strings.Join(opts.OnCall, ", ")) + "\n")
	}
	if notification == NotifyEscalation || notification == NotifyReminder {
		b.WriteString("\n❗ " + s.t("notify.unacknowledged") + "\n")
	}
	if name := ruleName(group); name != "" {
		b.WriteString("\n" + s.t("notify.rule", "name", name))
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
				notify.Button{Label: s.t("notify.button.acknowledge"), Action: notify.ActionAck, Data: alert.State.Fingerprint},
				notify.Button{Label: s.t("notify.button.silence"), Action: notify.ActionSilence, Data: alert.State.Fingerprint},
			)
		}
	} else {
		message.URL = strings.TrimRight(consoleURL, "/") + "/alerts"
	}

	if message.URL != "" && consoleURL != "" {
		message.Buttons = append(message.Buttons,
			notify.Button{Label: s.t("notify.button.open"), Action: notify.ActionOpen, Data: message.URL})
	}
	return message
}

// writeDetails is the body of a single-alert message: the measured value, the
// limit it is held to, how long, and where. The value and the limit are on
// separate lines because "12.40%" means nothing until the reader sees "5%"
// directly under it.
func (s say) writeDetails(b *strings.Builder, alert Alert, notification Notification) {
	rule, state := alert.Rule, alert.State
	switch rule.Kind {
	case KindThreshold:
		metric := rule.Definition.Metric
		fmt.Fprintf(b, "📊 %s\n", s.t("notify.value",
			"metric", metricTerm(metric), "value", FormatMetric(metric, state.Value)))
		fmt.Fprintf(b, "🎯 %s\n", s.t("notify.limit."+allowedSide(rule.Definition.Comparator),
			"threshold", FormatMetric(metric, rule.Definition.Threshold)))
	case KindHeartbeat:
		stale := time.Duration(rule.Definition.StaleAfterSeconds) * time.Second
		if stale <= 0 {
			stale = 5 * time.Minute
		}
		if notification == NotifyResolved {
			b.WriteString("📊 " + s.t("notify.heartbeat.back") + "\n")
		} else {
			fmt.Fprintf(b, "📊 %s\n", s.t("notify.heartbeat.last",
				"ago", s.duration(time.Duration(state.Value*float64(time.Second)))))
		}
		fmt.Fprintf(b, "🎯 %s\n", s.t("notify.heartbeat.limit", "stale", s.duration(stale)))
	default:
		// A baseline deviation: the evaluator's sentence
		// already pairs the value with what it was expected to be.
		if state.Summary != "" {
			fmt.Fprintf(b, "📊 %s\n", s.sentence(state.SummaryPhrase, state.Summary))
		}
	}

	if top := alert.TopError; top != nil && notification != NotifyResolved {
		what := strings.Join(slices.DeleteFunc([]string{top.Type, top.Message}, func(v string) bool { return v == "" }), ": ")
		fmt.Fprintf(b, "🔥 %s\n", s.t("notify.topError", "operation", top.Operation, "error", what, "count", top.Occurrences))
		if top.Location != "" {
			fmt.Fprintf(b, "📍 %s\n", s.t("notify.thrownAt", "location", top.Location))
		}
	}

	switch {
	case notification == NotifyResolved:
		if state.FiringSince != nil {
			if lasted := state.Since.Sub(*state.FiringSince); lasted > 0 {
				fmt.Fprintf(b, "⏱ %s\n", s.t("notify.lasted", "duration", s.duration(lasted)))
			}
		}
	case state.FiringSince != nil:
		// Already a string: a time.Time would be formatted again as a phrase
		// value, and the reader's clock is not known here anyway.
		since := i18n.Clock(*state.FiringSince)
		if ongoing := state.LastEvaluatedAt.Sub(*state.FiringSince); !state.LastEvaluatedAt.IsZero() && ongoing >= time.Minute {
			fmt.Fprintf(b, "⏱ %s\n", s.t("notify.ongoing", "duration", s.duration(ongoing), "since", since))
		} else {
			fmt.Fprintf(b, "⏱ %s\n", s.t("notify.started", "since", since))
		}
	}

	if place := where(state, false); place != "" {
		fmt.Fprintf(b, "🌍 %s\n", place)
	}
}

// headline says what is wrong without a number or a metric name in it, so the
// person who reads only one line still knows whether to get up.
func (s say) headline(rule Rule, notification Notification) string {
	if key := headlineKey(rule, notification); key != "" {
		return s.t("notify.headline." + key)
	}
	return rule.Name
}

func headlineKey(rule Rule, notification Notification) string {
	if notification == NotifyResolved {
		return "resolved"
	}
	below := rule.Definition.Comparator == Below
	pick := func(low, high string) string {
		if below {
			return low
		}
		return high
	}
	switch rule.Kind {
	case KindHeartbeat:
		return "heartbeat"
	case KindSynthetic:
		return "synthetic"
	case KindLogMatch:
		return pick("logStopped", "logRepeats")
	case KindHealth:
		// The level is the news: a health rule's two series share a name, and
		// "critical" is what tells the reader the warning just got worse.
		if rule.Severity == SeverityCritical {
			return "healthCritical"
		}
		return "healthWarning"
	case KindThreshold:
		switch rule.Definition.Metric {
		case MetricErrorRate:
			return pick("errorsLow", "errorsUp")
		case MetricLatencyP99, MetricLatencyP50:
			return pick("fast", "slow")
		case MetricRate:
			return pick("trafficDropped", "trafficHigh")
		}
	case KindBaselineDeviation:
		switch rule.Definition.Metric {
		case MetricErrorRate:
			return pick("fewerErrors", "moreErrors")
		case MetricLatencyP99, MetricLatencyP50:
			return pick("faster", "slower")
		case MetricRate:
			return pick("lessTraffic", "moreTraffic")
		}
	}
	return ""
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
func (s say) prefix(notification Notification, severity Severity) string {
	if notification == NotifyResolved {
		return "✅ " + s.t("notify.prefix.resolved")
	}
	label := "⚠️ " + s.t("notify.prefix.warning")
	switch severity {
	case SeverityCritical:
		label = "🔴 " + s.t("notify.prefix.critical")
	case SeverityInfo:
		label = "ℹ️ " + s.t("notify.prefix.info")
	}
	if notification == NotifyEscalation || notification == NotifyReminder {
		return label + " · " + s.t("notify.prefix.stillFiring")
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
