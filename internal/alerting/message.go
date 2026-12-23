package alerting

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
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
// A message is read once, on a phone, by somebody who may not know the service.
// So it is one short line per question, in this order: how bad and where, what
// is wrong, how much, which request, which call or query, why, what to do
// first. A question the telemetry did not answer has no line. The rest is one
// tap away: the buttons open the trace and the service's page.
//
// Backticks mark code (an endpoint, a query); Telegram and Slack set it apart.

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

	resolved := notification == NotifyResolved
	var b strings.Builder
	line := func(icon, text string) {
		if text != "" { // a question with no answer has no line
			b.WriteString(icon + " " + text + "\n")
		}
	}

	lead := leadAlert(group)
	if len(group.Alerts) == 1 {
		message.Headline = s.headline(lead.Rule, notification)
		line("📊", s.measure(lead, notification))
	} else {
		message.Headline = s.groupHeadline(group, notification)
		for i, alert := range group.Alerts {
			if i == maxGroupLines {
				line("•", s.t("notify.group.more", "count", len(group.Alerts)-i))
				break
			}
			line("•", where(alert.State)+": "+s.measure(alert, notification))
		}
	}
	if !resolved {
		s.writeEvidence(line, lead)
	}

	duration := ""
	if resolved {
		if lasted := longestFiring(group); lasted > 0 {
			key := "notify.lasted"
			if len(group.Alerts) > 1 {
				key = "notify.lastedUpTo"
			}
			line("⏱", s.t(key, "duration", s.duration(lasted)))
		}
	} else if since := lead.State.FiringSince; since != nil {
		// No clock: the message carries its own, in the reader's time zone.
		if ongoing := lead.State.LastEvaluatedAt.Sub(*since); ongoing >= time.Minute {
			duration = s.t("notify.since", "duration", s.duration(ongoing))
		}
	}
	place := []string{duration}
	if len(group.Alerts) == 1 {
		place = []string{lead.State.Environment, lead.State.Operation, duration}
	}
	line("🌍", joinFilled(place, " · "))
	if len(opts.OnCall) > 0 {
		line("👤", s.t("notify.onCall", "people", strings.Join(opts.OnCall, ", ")))
	}
	if notification == NotifyEscalation || notification == NotifyReminder {
		line("❗", s.t("notify.unacknowledged"))
	}
	// A name somebody gave their rule is worth reading back to them. The
	// automatic ones only repeat the headline.
	if name := ruleName(group); name != "" && lead.Rule.Origin != OriginAutomatic {
		b.WriteString(s.t("notify.rule", "name", name))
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

	if consoleURL == "" {
		message.URL = ""
		return message
	}
	open := func(label, link string) {
		if link != "" {
			message.Buttons = append(message.Buttons, notify.Button{Label: s.t(label), Action: notify.ActionOpen, Data: link})
		}
	}
	if !resolved {
		open("notify.button.trace", traceURL(consoleURL, lead.Evidence))
		if lead.Rule.Kind == KindLogMatch {
			open("notify.button.logs", logsURL(consoleURL, lead))
		} else {
			open("notify.button.service", serviceURL(consoleURL, lead.State))
		}
	}
	open("notify.button.open", message.URL)
	return message
}

// maxGroupLines is how many alerts a message lists by name. Past it the list
// is a wall nobody reads, and the console has it.
const maxGroupLines = 8

// leadAlert is the alert whose evidence a message shows: in a group, the one
// that says most about why.
func leadAlert(group Group) Alert {
	best, most, longest := 0, -1, time.Duration(0)
	for i, alert := range group.Alerts {
		e, score := alert.Evidence, 0
		if e.Cause != nil {
			score++
		}
		slowest := time.Duration(0)
		if e.Slow != nil {
			score += 2
			slowest = e.Slow.P95
		}
		if e.Error != nil {
			score += 2
			if e.Error.CausedBy != nil {
				score++
			}
		}
		if score > most || (score == most && slowest > longest) {
			best, most, longest = i, score, slowest
		}
	}
	return group.Alerts[best]
}

// groupHeadline is "Requests are slow: 3 services" when every member says the
// same thing, and a plain count when they do not.
func (s say) groupHeadline(group Group, notification Notification) string {
	if notification == NotifyResolved {
		return s.t("notify.alerts.resolved", "count", len(group.Alerts))
	}
	first := s.headline(group.Alerts[0].Rule, notification)
	if headlineKey(group.Alerts[0].Rule, notification) == "" {
		return s.t("notify.alerts", "count", len(group.Alerts))
	}
	services := map[string]bool{}
	for _, alert := range group.Alerts {
		if s.headline(alert.Rule, notification) != first {
			return s.t("notify.alerts", "count", len(group.Alerts))
		}
		services[alert.State.Service] = true
	}
	return s.t("notify.group", "problem", first, "count", len(services))
}

// measure is the number that broke the limit, beside the limit or the usual
// value: "12%" means nothing alone.
func (s say) measure(alert Alert, notification Notification) string {
	rule, state := alert.Rule, alert.State
	switch rule.Kind {
	case KindThreshold:
		metric := rule.Definition.Metric
		valueArg, value := metricArg(metric, "value", state.Value)
		thresholdArg, threshold := metricArg(metric, "threshold", rule.Definition.Threshold)
		pairs := []any{"metric", plainMetricTerm(metricTerm(metric)), valueArg, value, thresholdArg, threshold}
		if calls := alert.Evidence.Calls; metric == MetricErrorRate && calls > 0 && notification != NotifyResolved {
			return s.t("notify.measure.counted", append(pairs,
				"calls", calls, "failed", math.Round(state.Value*float64(calls)))...)
		}
		return s.t("notify.measure", pairs...)
	case KindHeartbeat:
		if notification == NotifyResolved {
			return s.t("notify.heartbeat.back")
		}
		stale := time.Duration(rule.Definition.StaleAfterSeconds) * time.Second
		if stale <= 0 {
			stale = 5 * time.Minute
		}
		return s.t("notify.heartbeat.last",
			"ago", s.duration(time.Duration(state.Value*float64(time.Second))), "allowed_ns", float64(stale))
	default:
		return i18n.Say(s.lang, plainPhrase(state.SummaryPhrase), state.Summary)
	}
}

// plainPhrase is a summary's phrase in a message's words: "slowest 1%" rather
// than "p99", and no sigma. The console keeps the exact ones.
func plainPhrase(p *model.Phrase) *model.Phrase {
	if p == nil {
		return nil
	}
	out := &model.Phrase{Key: p.Key, Args: make(map[string]any, len(p.Args))}
	if key, ok := plainKeys[p.Key]; ok {
		out.Key = key
	}
	for name, value := range p.Args {
		switch v := value.(type) {
		case string:
			value = plainMetricTerm(v)
		case []*model.Phrase:
			parts := make([]*model.Phrase, len(v))
			for i := range v {
				parts[i] = plainPhrase(v[i])
			}
			value = parts
		}
		out.Args[name] = value
	}
	return out
}

// plainKeys are the summaries a message says in fewer words.
var plainKeys = map[string]string{
	"alert.baseline":  "notify.measure.usual",
	"alert.logs":      "notify.measure.logs",
	"alert.synthetic": "notify.measure.synthetic",
}

func plainMetricTerm(term string) string {
	return strings.Replace(term, "@alert.metric.", "@notify.metric.", 1)
}

// writeEvidence is the middle of the message: which request, which call or
// query, why, and what to do first.
func (s say) writeEvidence(line func(icon, text string), alert Alert) {
	e := alert.Evidence
	said := ""
	if e.Error != nil {
		line("❌", s.failure(*e.Error))
		line("🔗", s.hop(alert.State.Service, e))
		for _, class := range []*model.ErrorClass{e.Hop, e.Error} {
			if class == nil {
				continue
			}
			if said = s.errorText(class.Plain, class.Type, firstFilled(class.SampleMessage, class.Message, class.LogMessage)); said != "" {
				line("💬", said)
				break
			}
		}
		if e.Error.Location != "" {
			line("📍", "`"+clip(e.Error.Location, 100)+"`")
		}
	}
	if e.Slow != nil {
		line("🐢", s.slow(*e.Slow))
		if e.Slow.Statement != "" {
			line("🗄", "`"+shortStatement(e.Slow.Statement)+"`")
		}
	}
	line("💬", clip(e.LogLine, 160))
	line("🔎", s.cause(e, said))
	if alert.Runbook != "" {
		line("📘", s.t("notify.runbook", "url", alert.Runbook))
	}
	line("👉", s.firstStep(alert))
}

// failure is "GET /orders → 404, not found (23 times)".
func (s say) failure(class model.ErrorClass) string {
	operation := clip(class.Operation, 80)
	what := s.statuses(class.HTTPStatuses, true)
	if what == "" {
		what = class.Type
	}
	if what == "" {
		return s.t("notify.error.plain", "operation", operation, "count", class.Occurrences)
	}
	return s.t("notify.error", "operation", operation, "what", clip(what, 80), "count", class.Occurrences)
}

// statuses is the status codes with, for a single one, what it means.
func (s say) statuses(codes []int, explain bool) string {
	parts := make([]string, 0, len(codes))
	for _, code := range codes {
		parts = append(parts, strconv.Itoa(code))
	}
	text := strings.Join(parts, ", ")
	if explain && len(codes) == 1 {
		key := "notify.status." + text
		if meaning := s.t(key); meaning != key {
			text += ", " + meaning
		}
	}
	return text
}

// hop is who called whom and how that answered: "storefront → orders:8410
// `/checkout` → 422". Without an outgoing call it is where the request came in.
func (s say) hop(service string, e Evidence) string {
	if hop := e.Hop; hop != nil {
		target, path, _ := strings.Cut(hop.Target, "/")
		if u, err := url.Parse(hop.URL); err == nil && u.Path != "" {
			path = u.Path
		}
		text := service + " → " + target
		if path = strings.TrimPrefix(path, "/"); path != "" {
			text += " `/" + clip(path, 60) + "`"
		} else if strings.Contains(hop.Operation, " ") {
			text += " `" + clip(hop.Operation, 60) + "`"
		}
		if codes := s.statuses(hop.HTTPStatuses, false); codes != "" {
			text += " → " + codes
		}
		return text
	}
	if tx := e.Error.Transaction; tx != nil && tx.Service != service {
		return tx.Service + " `" + clip(tx.Name, 60) + "` → " + service
	}
	return ""
}

func (s say) errorText(plain *model.Phrase, kind, message string) string {
	if plain != nil {
		return i18n.Say(s.lang, plain, message)
	}
	if message == "" {
		return ""
	}
	return clip(joinFilled([]string{kind, message}, ": "), 160)
}

func (s say) slow(c SlowCall) string {
	what := "SQL"
	if !sqlSystems[strings.ToLower(c.DBSystem)] {
		what = "@notify.slow.command"
	}
	text := ""
	switch {
	case c.PerRequest > 0:
		text = s.t("notify.slow.repeated", "what", what, "times", math.Round(c.PerRequest), "p95_ns", float64(c.P95))
	case c.Usual > 0:
		text = s.t("notify.slow.slower", "what", what, "from_ns", float64(c.Usual), "to_ns", float64(c.P95))
	case c.Statement != "":
		text = s.t("notify.slow.statement", "what", what, "p95_ns", float64(c.P95))
	default:
		text = s.t("notify.slow.call", "p95_ns", float64(c.P95))
	}
	return c.From + " → " + c.To + ": " + text
}

// cause is why, when something says so: the failure further down that these
// requests end in, else the change or the service that moved first. said is
// the error already printed, which is not repeated as its own cause.
func (s say) cause(e Evidence, said string) string {
	if e.Error != nil && e.Error.CausedBy != nil {
		by := e.Error.CausedBy
		text := s.errorText(by.Plain, by.Type, by.Text())
		if text == "" && by.Operation != "" {
			text = "`" + clip(by.Operation, 80) + "`"
		}
		if text == "" || text == said {
			return ""
		}
		return s.t("notify.cause", "cause", by.Service+" — "+text)
	}
	c := e.Cause
	if c == nil {
		return ""
	}
	if c.Change != nil {
		return s.t("notify.cause.change", "change", c.Change.Label())
	}
	if e.Slow != nil && e.Slow.To == c.Service {
		return ""
	}
	switch c.MetricLabel {
	case model.MetricKind(MetricErrorRate):
		return s.t("notify.cause.errors", "service", c.Subject(), "from_ratio", c.Evidence.Before, "to_ratio", c.Evidence.After)
	case model.MetricKind(MetricLatencyP99), model.MetricKind(MetricLatencyP50):
		return s.t("notify.cause.slower", "service", c.Subject(), "from_ns", c.Evidence.Before, "to_ns", c.Evidence.After)
	}
	return ""
}

// firstStep is the one thing to do first, chosen by the evidence the message
// shows, so it never sends anybody somewhere the message does not explain.
func (s say) firstStep(alert Alert) string {
	e := alert.Evidence
	if e.Cause != nil && e.Cause.Change != nil && (e.Error == nil || e.Error.CausedBy == nil) {
		return s.t("notify.step.change")
	}
	if e.Error != nil {
		return s.errorStep(e)
	}
	if e.Slow != nil {
		switch {
		case e.Slow.PerRequest > 0:
			return s.t("notify.step.repeated")
		case sqlSystems[strings.ToLower(e.Slow.DBSystem)]:
			return s.t("notify.step.statement")
		}
		return s.t("notify.step.slowCall", "target", e.Slow.To)
	}
	switch alert.Rule.Kind {
	case KindHeartbeat:
		return s.t("notify.step.heartbeat")
	case KindSynthetic:
		return s.t("notify.step.synthetic")
	case KindLogMatch:
		if alert.Rule.Definition.Comparator == Below {
			return s.t("notify.step.logStopped")
		}
		return s.t("notify.step.logRepeats")
	}
	if e.Metric == MetricRate && alert.Rule.Definition.Comparator == Below {
		return s.t("notify.step.traffic")
	}
	return ""
}

func (s say) errorStep(e Evidence) string {
	target := ""
	if e.Hop != nil {
		target, _, _ = strings.Cut(e.Hop.Target, "/")
	}
	worst := 0
	for _, class := range []*model.ErrorClass{e.Hop, e.Error} {
		if class != nil && len(class.HTTPStatuses) > 0 {
			worst = max(worst, slices.Max(class.HTTPStatuses))
		}
	}
	switch {
	case e.Error.CausedBy != nil:
		return s.t("notify.step.callee", "target", e.Error.CausedBy.Service)
	case target != "" && e.Hop.Plain != nil:
		return s.t("notify.step.connection", "target", target)
	case target != "" && worst >= 500:
		return s.t("notify.step.callee", "target", target)
	case worst == 404:
		return s.t("notify.step.notFound")
	case worst >= 400 && worst < 500:
		return s.t("notify.step.client")
	}
	return s.t("notify.step.trace")
}

func firstFilled(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

func joinFilled(parts []string, sep string) string {
	return strings.Join(slices.DeleteFunc(parts, func(v string) bool { return v == "" }), sep)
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

// where names one alert in a list of several.
func where(state State) string {
	return joinFilled([]string{state.Service, state.Operation}, " · ")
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
	if len(services) > maxTitleServices {
		return strings.Join(services[:maxTitleServices], ", ") + fmt.Sprintf(" +%d", len(services)-maxTitleServices)
	}
	return strings.Join(services, ", ")
}

// maxTitleServices keeps a title on one line of a lock screen.
const maxTitleServices = 3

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

func alertURL(consoleURL, fingerprint string) string {
	if consoleURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/alerts?alert=%s", strings.TrimRight(consoleURL, "/"), url.QueryEscape(fingerprint))
}

// linkMargin is how much of the time around an alert its links open on.
const linkMargin = 30 * time.Minute

// scopeQuery keeps a link on the moment of the alert, so it still shows the
// problem to somebody who opens it the next morning.
func scopeQuery(state State) url.Values {
	q := url.Values{}
	if state.Environment != "" {
		q.Set("env", state.Environment)
	}
	if since := state.FiringSince; since != nil && !state.LastEvaluatedAt.IsZero() {
		q.Set("range", "abs")
		q.Set("from", since.Add(-linkMargin).UTC().Format(time.RFC3339))
		q.Set("to", state.LastEvaluatedAt.UTC().Format(time.RFC3339))
	}
	return q
}

func serviceURL(consoleURL string, state State) string {
	if state.Service == "" {
		return ""
	}
	return strings.TrimRight(consoleURL, "/") + "/services/" + url.PathEscape(state.Service) + "?" + scopeQuery(state).Encode()
}

func logsURL(consoleURL string, alert Alert) string {
	q := scopeQuery(alert.State)
	for name, value := range map[string]string{
		"service": alert.State.Service, "q": alert.Rule.Definition.Search, "level": alert.Rule.Definition.Level,
	} {
		if value != "" {
			q.Set(name, value)
		}
	}
	return strings.TrimRight(consoleURL, "/") + "/logs?" + q.Encode()
}

func traceURL(consoleURL string, e Evidence) string {
	id := ""
	switch {
	case e.Error != nil && !e.Error.SampleTrace.IsZero():
		id = e.Error.SampleTrace.String()
	case e.Slow != nil:
		id = e.Slow.Trace
	}
	if id == "" {
		return ""
	}
	return strings.TrimRight(consoleURL, "/") + "/traces/" + url.PathEscape(id)
}
