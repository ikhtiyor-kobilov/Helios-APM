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
	"unicode"
	"unicode/utf8"

	"github.com/sirius-io/sirius/internal/i18n"
	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/notify"
	"github.com/sirius-io/sirius/internal/playbook"
)

// Rendering. One message per group, assembled here rather than in each channel,
// so what an operator reads on Telegram and what arrives on a webhook say the
// same thing.
//
// A message is read once, on a phone, by somebody who may not know the service.
// So the title says where and what is wrong, and the body answers one question
// a line, in blocks: how bad and since when, how much, which request and call,
// why, what to do first. A question the telemetry did not answer has no line,
// and nothing here is a guess: what was only seen together is not called a cause.
// The rest is one tap away: the buttons open the trace and the service's page.
//
// The title's icon is the only one: lines are named in words, so nobody has to
// learn what a pictogram stands for.
//
// Backticks mark code (an endpoint, a query) and "> " the lines read from
// telemetry; Telegram and Slack set both apart, and a mail still reads well.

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

	resolved := notification == NotifyResolved
	lead := leadAlert(group)
	message := notify.Message{
		Severity: string(group.Severity()),
		Title:    icon(group.Severity(), resolved) + " " + s.title(group, resolved),
		DedupKey: group.Key,
		Resolved: resolved,
	}

	var b blocks
	unmeasured := resolved && group.Alerts[0].Unmeasured
	if unmeasured {
		message.Title = icon(SeverityWarning, false) + " " + s.title(group, resolved)
		b.add(s.t("notify.unmeasured"))
	} else if resolved {
		if lasted := longestFiring(group); lasted > 0 {
			key := "notify.lasted"
			if len(group.Alerts) > 1 {
				key = "notify.lastedUpTo"
			}
			b.add(s.t(key, "duration", s.duration(lasted)))
		}
	} else {
		b.add(s.status(group.Severity(), lead.State))
	}

	switch {
	case len(group.Alerts) > 1:
		b.add(s.list(group, resolved)...)
	case !resolved:
		b.add(s.measure(lead)...)
	}
	if !resolved {
		found := notify.Quote(s.evidence(lead))
		if len(group.Alerts) > 1 && len(found) > 0 {
			found = append([]string{s.t("notify.group.details", "service", lead.State.Service)}, found...)
		}
		b.add(found...)
		next := []string{s.firstStep(lead)}
		if lead.Runbook != "" {
			next = append(next, s.t("notify.runbook", "url", lead.Runbook))
		}
		b.add(next...)
	}

	var about []string
	if len(group.Alerts) == 1 && lead.State.Environment != "" {
		about = append(about, s.t("notify.environment", "name", lead.State.Environment))
	}
	if len(opts.OnCall) > 0 {
		about = append(about, s.t("notify.onCall", "people", strings.Join(opts.OnCall, ", ")))
	}
	// A name somebody gave their rule is worth reading back to them. The
	// automatic ones only repeat the title.
	if name := ruleName(group); name != "" && lead.Rule.Origin != OriginAutomatic {
		about = append(about, s.t("notify.rule", "name", name))
	}
	if notification == NotifyEscalation || notification == NotifyReminder {
		about = append(about, s.t("notify.unacknowledged"))
	}
	b.add(about...)
	message.Body = b.String()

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
		if e.Change != nil {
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

// blocks is a message body: lines that belong together, and an empty line
// between one subject and the next.
type blocks struct{ strings.Builder }

func (b *blocks) add(lines ...string) {
	text := joinFilled(lines, "\n")
	if text == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(text)
}

// title is "order-api: requests are slow": where, then what, so a lock screen
// already tells the whole story.
func (s say) title(group Group, resolved bool) string {
	what := s.headline(group.Alerts[0], resolved)
	for _, alert := range group.Alerts[1:] {
		if s.headline(alert, resolved) != what {
			what = s.t("notify.alerts", "count", len(group.Alerts))
			if resolved {
				what = s.t("notify.resolved.other")
			}
			break
		}
	}
	at := subject(group)
	if len(group.Alerts) == 1 {
		at = where(group.Alerts[0].State)
	}
	if at == "" { // a log rule may watch every service
		first, size := utf8.DecodeRuneInString(what)
		return string(unicode.ToUpper(first)) + what[size:]
	}
	return at + ": " + what
}

// status is "Critical, ongoing for 20m". No clock: the message carries its
// own, in the reader's time zone.
func (s say) status(severity Severity, state State) string {
	since := ""
	if state.FiringSince != nil {
		if ongoing := state.LastEvaluatedAt.Sub(*state.FiringSince); ongoing >= time.Minute {
			since = s.t("notify.since", "duration", s.duration(ongoing))
		}
	}
	return joinFilled([]string{s.t("notify.prefix." + string(severity)), since}, ", ")
}

// list names a group's alerts, one a line. A recovery needs it only for what
// the title could not name.
func (s say) list(group Group, resolved bool) []string {
	if resolved && len(group.Alerts) <= maxTitleServices &&
		!slices.ContainsFunc(group.Alerts, func(a Alert) bool { return a.State.Operation != "" }) {
		return nil
	}
	var lines []string
	for i, alert := range group.Alerts {
		if i == maxGroupLines {
			return append(lines, "• "+s.t("notify.group.more", "count", len(group.Alerts)-i))
		}
		text := where(alert.State)
		if !resolved {
			text = joinFilled([]string{text, s.short(alert)}, ": ")
		}
		lines = append(lines, "• "+text)
	}
	return lines
}

// reading is one measured number and what it is held against.
type reading struct {
	metric Metric
	below  bool
	value  float64
	// One of the three: a limit, the usual value, or a multiple of the hour
	// before with its own limit.
	limit, usual      *float64
	ratio, ratioLimit *float64
}

// readings are the numbers behind an alert: one for most rules, one a condition
// for a health rule, none for the kinds that measure no request metric.
func readings(alert Alert) []reading {
	rule, state := alert.Rule, alert.State
	own := reading{metric: rule.Definition.Metric, below: rule.Definition.Comparator == Below, value: state.Value}
	switch rule.Kind {
	case KindThreshold:
		own.limit = &rule.Definition.Threshold
		return []reading{own}
	case KindBaselineDeviation:
		own.usual = phraseNumber(state.SummaryPhrase, "expected")
		return []reading{own}
	case KindHealth:
		return phraseReadings(state.SummaryPhrase)
	}
	return nil
}

func phraseReadings(p *model.Phrase) []reading {
	if p == nil {
		return nil
	}
	if parts, ok := p.Args["parts"].([]*model.Phrase); ok {
		var all []reading
		for _, part := range parts {
			all = append(all, phraseReadings(part)...)
		}
		return all
	}
	term, _ := p.Args["metric"].(string)
	value := phraseNumber(p, "value")
	if value == nil {
		return nil
	}
	r := reading{metric: Metric(strings.TrimPrefix(term, "@alert.metric.")), value: *value,
		below: p.Args["side"] == "@alert.side.below"}
	if r.ratio = phraseNumber(p, "ratio"); r.ratio != nil {
		r.ratioLimit = phraseNumber(p, "threshold")
	} else {
		r.limit = phraseNumber(p, "threshold")
	}
	return []reading{r}
}

// phraseNumber reads an argument whatever unit its name ends in (metricArg).
func phraseNumber(p *model.Phrase, name string) *float64 {
	if p == nil {
		return nil
	}
	for _, unit := range []string{"_ns", "_ratio", "_rate", "_x"} {
		if v, ok := p.Args[name+unit].(float64); ok {
			return &v
		}
	}
	return nil
}

// measure is the number that broke the limit as a sentence, and the limit or
// the usual value under it: "12%" means nothing alone.
func (s say) measure(alert Alert) []string {
	rule, state := alert.Rule, alert.State
	switch rule.Kind {
	case KindHeartbeat:
		stale := time.Duration(rule.Definition.StaleAfterSeconds) * time.Second
		if stale <= 0 {
			stale = 5 * time.Minute
		}
		return []string{
			s.t("notify.heartbeat.last", "ago", s.duration(time.Duration(state.Value*float64(time.Second)))),
			s.t("notify.heartbeat.allowed", "allowed_ns", float64(stale)),
		}
	case KindLogMatch:
		window := alert.Evidence.Window
		if window <= 0 {
			window = defaultWindow
		}
		return []string{
			s.t("notify.logs.count", "window", s.duration(window), "count", state.Value),
			s.limit(rule.Definition.Comparator == Below, s.t("notify.logs.lines", "count", rule.Definition.Threshold)),
			s.t("notify.logs.query", "query", s.logQuery(rule.Definition)),
		}
	case KindSynthetic:
		floor := rule.Definition.Threshold
		if floor <= 0 {
			floor = 1
		}
		return []string{
			s.t("notify.synthetic.passed", "passed_ratio", state.Value),
			s.limit(true, i18n.Value(s.lang, "_ratio", floor)),
		}
	}
	all := readings(alert)
	if len(all) == 0 {
		return []string{i18n.Say(s.lang, state.SummaryPhrase, state.Summary)}
	}
	var lines []string
	for _, r := range all {
		value, against := s.said(r)
		if calls := alert.Evidence.Calls; r.metric == MetricErrorRate && calls > 0 {
			lines = append(lines, s.t("notify.measure.error_rate.counted",
				"value", value, "calls", calls, "failed", math.Round(r.value*float64(calls))))
		} else {
			lines = append(lines, s.t("notify.measure."+string(r.metric), "value", value))
		}
		switch {
		case r.limit != nil:
			lines = append(lines, s.limit(r.below, against))
		case r.usual != nil:
			lines = append(lines, s.t("notify.usual", "value", against))
		case r.ratio != nil && r.ratioLimit != nil:
			lines = append(lines, s.t("notify.limit.relative", "ratio_x", *r.ratio, "threshold_x", *r.ratioLimit))
		}
	}
	return lines
}

// limit says which way the limit works: a floor and a ceiling read the same as
// a bare number.
func (s say) limit(below bool, value string) string {
	if below {
		return s.t("notify.limit.below", "value", value)
	}
	return s.t("notify.limit.above", "value", value)
}

// short is a measure for one line of a list: "response time (p99) 2.6 s,
// limit 500 ms".
func (s say) short(alert Alert) string {
	all := readings(alert)
	if len(all) == 0 {
		return strings.TrimRight(s.measure(alert)[0], ".")
	}
	r := all[0]
	value, against := s.said(r)
	text := s.t("notify.metric."+string(r.metric)) + " " + value
	switch {
	case r.limit != nil && r.below:
		return text + ", " + s.t("notify.short.below", "value", against)
	case r.limit != nil:
		return text + ", " + s.t("notify.short.above", "value", against)
	case r.usual != nil:
		return text + ", " + s.t("notify.short.usual", "value", against)
	}
	return text
}

// said writes a reading's value and what it is held against in one unit, so
// the two can be compared: "1.85/s, usually 44/min" could not.
func (s say) said(r reading) (value, against string) {
	other := r.limit
	if other == nil {
		other = r.usual
	}
	switch r.metric {
	case MetricRate:
		if other == nil {
			return s.rates(r.value, r.value)
		}
		return s.rates(r.value, *other)
	case MetricLatencyP50, MetricLatencyP95, MetricLatencyP99:
		if other == nil {
			return s.time(brief(r.value)), ""
		}
		short := brief(r.value)
		if short == *other { // just over the limit must not read as the limit
			short = r.value
		}
		if r.usual != nil {
			return s.time(short), s.time(brief(*other))
		}
		return s.time(short), s.time(*other)
	}
	value = i18n.Value(s.lang, "_ratio", r.value)
	if other != nil {
		against = i18n.Value(s.lang, "_ratio", *other)
		if value == against && r.value != *other { // 10.4% over a limit of 10%
			value = i18n.Value(s.lang, "count", r.value*100) + "%"
		}
	}
	return value, against
}

func (s say) time(ns float64) string { return i18n.Value(s.lang, "_ns", ns) }

// rates writes two rates in one unit, as whole requests: per second for a busy
// service, per minute or hour for one too quiet for that.
func (s say) rates(a, b float64) (string, string) {
	least, most := min(a, b), max(a, b)
	if least == 0 {
		least = most
	}
	key, per := "notify.rate.minute", 60.0
	switch {
	case least >= 1 && most >= 10:
		key, per = "notify.rate.second", 1
	case least > 0 && least < 1.0/60:
		key, per = "notify.rate.hour", 3600
	}
	a, b = a*per, b*per
	if math.Round(a) != math.Round(b) { // else the decimal is the difference
		a, b = math.Round(a), math.Round(b)
	}
	return s.t(key, "count", a), s.t(key, "count", b)
}

// brief drops the digits of a measured time nobody acts on: 4.83 s is 4.8 s,
// 91.1 ms is 91 ms. A limit is never cut: it is what somebody configured.
func brief(ns float64) float64 {
	unit := float64(time.Microsecond)
	for _, u := range []time.Duration{time.Millisecond, time.Second} {
		if ns >= float64(u) {
			unit = float64(u)
		}
	}
	if ns < 10*unit {
		return math.Round(ns/unit*10) / 10 * unit
	}
	return math.Round(ns/unit) * unit
}

// logQuery is what a log rule looks for, in the reader's words.
func (s say) logQuery(d Definition) string {
	var parts []string
	if d.Search != "" {
		parts = append(parts, s.t("notify.logs.text", "text", clip(d.Search, 100)))
	}
	if d.Level != "" {
		parts = append(parts, s.t("notify.logs.level", "level", d.Level))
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

// evidence is the middle of the message: which request, which call or query,
// and why.
func (s say) evidence(alert Alert) []string {
	e := alert.Evidence
	var lines []string
	line := func(key, text string) {
		if text != "" { // a question with no answer has no line
			lines = append(lines, s.t(key, "text", text))
		}
	}
	said := ""
	if e.Error != nil {
		lines = append(lines, s.t("notify.error", "operation", clip(e.Error.Operation, 80), "count", e.Error.Occurrences))
		line("notify.error.status", s.statuses(e.Error.HTTPStatuses, true))
		if tx := e.Error.Transaction; tx != nil && tx.Service != alert.State.Service {
			line("notify.error.caller", tx.Service+", `"+clip(tx.Name, 60)+"`")
		}
		line("notify.error.call", s.hop(alert.State.Service, e.Hop))
		for _, class := range []*model.ErrorClass{e.Hop, e.Error} {
			if class == nil {
				continue
			}
			if said = s.errorText(class.Plain, class.Type, firstFilled(class.SampleMessage, class.Message, class.LogMessage)); said != "" {
				line("notify.error.text", said)
				break
			}
		}
		if said == "" && len(e.Error.HTTPStatuses) == 0 {
			line("notify.error.text", clip(e.Error.Type, 80))
		}
	}
	if e.Slow != nil {
		lines = append(lines, s.slow(*e.Slow))
		if e.Slow.Statement != "" {
			lines = append(lines, "`"+shortStatement(e.Slow.Statement)+"`")
		}
	}
	line("notify.logs.latest", clip(e.LogLine, 160))
	line("notify.error.text", clip(e.CheckError, 160))
	lines = append(lines, s.cause(e, said))
	if at, _ := thrownAt(e.Error); at != "" {
		line("notify.error.location", "`"+clip(at, 100)+"`")
	}
	return lines
}

// thrownAt is the line of code a failure came from, and whether it is one of the
// application's own: the failure further down when there is one, since the row's
// own line is then only where that arrived.
func thrownAt(class *model.ErrorClass) (location string, own bool) {
	switch {
	case class == nil:
		return "", false
	case class.CausedBy != nil && class.CausedBy.Location != "":
		return class.CausedBy.Location, !class.CausedBy.InLibrary
	}
	return class.Location, class.Location != "" && !class.InLibrary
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

// hop is the outgoing call that failed: "storefront → orders:8410 `/checkout`,
// status 503".
func (s say) hop(service string, hop *model.ErrorClass) string {
	if hop == nil {
		return ""
	}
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
		text += ", " + s.t("notify.error.call.status", "codes", codes)
	}
	return text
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
	p95 := s.time(brief(float64(c.P95)))
	switch {
	case c.PerRequest > 0:
		return s.t("notify.slow.repeated", "target", c.To, "times", math.Round(c.PerRequest), "p95", p95)
	case c.Usual > 0:
		return s.t("notify.slow.slower", "target", c.To, "usual", s.time(brief(float64(c.Usual))), "p95", p95)
	case c.Statement != "":
		return s.t("notify.slow.statement", "target", c.To, "p95", p95)
	}
	return s.t("notify.slow.call", "target", c.To, "p95", p95)
}

// cause is the failure further down that these requests end in, read from their
// own traces, else the change recorded just before it began. said is the error
// already printed, which is not repeated as its own cause.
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
		return s.t("notify.cause", "service", by.Service, "cause", text)
	}
	if e.Change != nil {
		return s.t("notify.cause.change", "change", e.Change.Label(), "gap", s.duration(e.ChangeGap))
	}
	return ""
}

// firstStep is the one thing to do first. It follows from what the message
// shows, and where that decides nothing it says so and points at the console: a
// guess in a page is followed as if it were known.
func (s say) firstStep(alert Alert) string {
	e := alert.Evidence
	if step := s.errorStep(alert.State.Service, e); step != "" {
		return step
	}
	if e.Slow != nil {
		return s.slowStep(*e.Slow)
	}
	if e.Change != nil {
		return s.t("notify.step.change")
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
	if metric, below := problem(alert); below && metric != MetricRate { // unusually good
		return ""
	}
	return s.t("notify.step.console")
}

// adviceSteps is what to do about each kind of failure the playbook recognises
// by its type or text. Kinds that say only that something failed have no step.
var adviceSteps = map[string]string{
	playbook.AdviceCacheWrongType:    "notify.step.cacheType",
	playbook.AdviceConnectionsFull:   "notify.step.connectionsFull",
	playbook.AdviceDivisionByZero:    "notify.step.divisionByZero",
	playbook.AdviceNullReference:     "notify.step.nullReference",
	playbook.AdviceMissingKey:        "notify.step.missingKey",
	playbook.AdviceTimeout:           "notify.step.timeout",
	playbook.AdviceConnectionRefused: "notify.step.unreachable",
	playbook.AdviceRequestFailed:     "notify.step.unreachable",
	playbook.AdviceDuplicateKey:      "notify.step.duplicateKey",
	playbook.AdviceSchemaMismatch:    "notify.step.schema",
	playbook.AdviceDeadlock:          "notify.step.deadlock",
	playbook.AdviceOutOfMemory:       "notify.step.outOfMemory",
	playbook.AdviceAuthFailed:        "notify.step.auth",
	playbook.AdviceBadInput:          "notify.step.badInput",
	playbook.AdviceTLSFailed:         "notify.step.tls",
	playbook.AdviceDiskFull:          "notify.step.diskFull",
	playbook.AdviceTooManyFiles:      "notify.step.tooManyFiles",
	playbook.AdviceRateLimited:       "notify.step.rateLimited",
	playbook.AdviceCircuitOpen:       "notify.step.circuitOpen",
	playbook.AdviceLockTimeout:       "notify.step.lockTimeout",
	playbook.AdviceWriteConflict:     "notify.step.writeConflict",
	playbook.AdviceReadOnlyStore:     "notify.step.readOnly",
	playbook.AdviceStackOverflow:     "notify.step.stackOverflow",
	playbook.AdviceThreadsExhausted:  "notify.step.threads",
	playbook.AdviceConcurrentAccess:  "notify.step.concurrent",
	playbook.AdviceMissingDependency: "notify.step.missingDependency",
}

func (s say) adviceStep(advice, service string) string {
	if key := adviceSteps[advice]; key != "" {
		return s.t(key, "service", service)
	}
	return ""
}

// errorStep is the step a failure decides, most certain first: the failure
// further down, the call that failed, then the service's own. Empty when none
// of them says what to do.
func (s say) errorStep(service string, e Evidence) string {
	if e.Error == nil {
		return ""
	}
	_, ownCode := thrownAt(e.Error)
	if by := e.Error.CausedBy; by != nil {
		advice := playbook.AdviceFor(by.Type, by.Text())
		if by.Plain != nil {
			advice = playbook.AdviceConnectionRefused
		}
		if step := s.adviceStep(advice, by.Service); step != "" {
			return step
		}
		if by.Location != "" && ownCode {
			return s.t("notify.step.code")
		}
		return s.t("notify.step.callee", "target", by.Service)
	}
	if e.Hop != nil && e.Hop.Target != "" {
		if step := s.hopStep(service, e.Hop); step != "" {
			return step
		}
	}
	if step := s.adviceStep(e.Error.Advice, service); step != "" {
		return step
	}
	caller := ""
	if tx := e.Error.Transaction; tx != nil && tx.Service != service {
		caller = tx.Service
	}
	if step := s.refusedStep(caller, service, e.Error); step != "" {
		return step
	}
	if ownCode {
		return s.t("notify.step.code")
	}
	return ""
}

// hopStep reads only what the call itself recorded: the endpoint's own status
// says nothing about what the called service answered.
func (s say) hopStep(service string, hop *model.ErrorClass) string {
	target, _, _ := strings.Cut(hop.Target, "/")
	advice := hop.Advice
	if hop.Plain != nil {
		advice = playbook.AdviceConnectionRefused
	}
	switch advice {
	case playbook.AdviceConnectionRefused, playbook.AdviceRequestFailed:
		return s.t("notify.step.connection", "target", target)
	case playbook.AdviceTimeout:
		return s.t("notify.step.timeout.target", "target", target)
	}
	if len(hop.HTTPStatuses) > 0 && slices.Min(hop.HTTPStatuses) >= 500 {
		return s.t("notify.step.callee", "target", target)
	}
	if step := s.refusedStep(service, target, hop); step != "" {
		return step
	}
	return s.adviceStep(advice, service)
}

// refusedStep is for a request the service answered with a 4xx: the one to look
// at is whoever sent it. Statuses that ask for different things decide nothing.
func (s say) refusedStep(caller, service string, class *model.ErrorClass) string {
	key := ""
	for _, code := range class.HTTPStatuses {
		next := ""
		switch code {
		case 400, 415, 422:
			next = "notify.step.client"
		case 401, 403:
			next = "notify.step.denied"
		case 404:
			next = "notify.step.notFound"
		case 429:
			next = "notify.step.tooMany"
		}
		if next == "" || (key != "" && key != next) {
			return ""
		}
		key = next
	}
	if key == "" {
		return ""
	}
	if caller == "" {
		key += "Unknown"
	}
	asked := class.Operation
	if u, err := url.Parse(class.URL); err == nil && u.Path != "" {
		asked = u.Path
	}
	return s.t(key, "caller", caller, "service", service, "asked", clip(asked, 80))
}

// longWait is the wait past which a call needs a shorter timeout whatever made
// the other side slow: nobody waits that long for a page.
const longWait = 10 * time.Second

func (s say) slowStep(c SlowCall) string {
	sql := sqlSystems[strings.ToLower(c.DBSystem)]
	verb, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(c.Statement)), " ")
	switch {
	case c.PerRequest > 0 && sql && verb == "select":
		return s.t("notify.step.repeated")
	case c.PerRequest > 0 && sql && (verb == "insert" || verb == "update" || verb == "delete"):
		return s.t("notify.step.repeatedWrite")
	case c.PerRequest > 0:
		return s.t("notify.step.repeatedCommand")
	case sql && c.Statement != "":
		return s.t("notify.step.statement")
	case c.P95 >= longWait:
		return s.t("notify.step.slowCallLong", "target", c.To)
	}
	return s.t("notify.step.slowCall", "target", c.To)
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

// problem is the metric an alert is about and which way it went.
func problem(alert Alert) (Metric, bool) {
	if all := readings(alert); len(all) > 0 {
		return all[0].metric, all[0].below
	}
	return "", false
}

// headline says what is wrong without a number or a metric name in it, so the
// person who reads only one line still knows whether to get up.
func (s say) headline(alert Alert, resolved bool) string {
	rule := alert.Rule
	metric, below := problem(alert)
	pick := func(low, high string) string {
		if below {
			return s.t("notify.headline." + low)
		}
		return s.t("notify.headline." + high)
	}
	if resolved {
		switch {
		case alert.Unmeasured:
			return s.t("notify.resolved.unmeasured")
		case rule.Kind == KindHeartbeat:
			return s.t("notify.resolved.heartbeat")
		case rule.Kind == KindSynthetic:
			return s.t("notify.resolved.synthetic")
		case metric == MetricErrorRate:
			return s.t("notify.resolved.errors")
		case metric == MetricRate:
			return s.t("notify.resolved.traffic")
		case metric != "":
			return s.t("notify.resolved.latency")
		}
		return s.t("notify.resolved.other")
	}
	switch rule.Kind {
	case KindHeartbeat:
		return s.t("notify.headline.heartbeat")
	case KindSynthetic:
		if alert.State.Value > 0 {
			return s.t("notify.headline.syntheticSome")
		}
		return s.t("notify.headline.synthetic")
	case KindLogMatch:
		below = rule.Definition.Comparator == Below
		return pick("logStopped", "logRepeats")
	case KindBaselineDeviation:
		switch metric {
		case MetricErrorRate:
			return pick("fewerErrors", "moreErrors")
		case MetricRate:
			return pick("lessTraffic", "moreTraffic")
		case "":
		default:
			return pick("faster", "slower")
		}
	case KindThreshold, KindHealth:
		// The level is the news of a health rule: its two series share a name,
		// and "very" tells the reader the warning just got worse.
		worse := rule.Kind == KindHealth && rule.Severity == SeverityCritical
		switch {
		case metric == MetricErrorRate && worse:
			return pick("errorsLow", "errorsVery")
		case metric == MetricErrorRate:
			return pick("errorsLow", "errorsUp")
		case metric == MetricRate:
			return pick("trafficDropped", "trafficHigh")
		case metric != "" && worse:
			return pick("fast", "slowVery")
		case metric != "":
			return pick("fast", "slow")
		}
	}
	return rule.Name
}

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

// metricLabel is the name a person uses for a metric, not the column name.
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

// where names what one alert is about: the service, and the operation if it has one.
func where(state State) string {
	return joinFilled([]string{state.Service, clip(state.Operation, 60)}, " ")
}

// subject is the service, or the services, a group is about.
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

// icon is how bad it is at a glance, before a word is read.
func icon(severity Severity, resolved bool) string {
	switch {
	case resolved:
		return "✅"
	case severity == SeverityCritical:
		return "🔴"
	case severity == SeverityInfo:
		return "ℹ️"
	}
	return "⚠️"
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
