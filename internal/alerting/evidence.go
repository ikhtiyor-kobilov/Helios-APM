package alerting

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

// Evidence is what a message says beyond the number that broke the limit:
// which request fails and how, which call it fails on, which query or
// dependency is slow, and what probably caused it. Every part is optional and
// read from telemetry; a part nothing recorded is left out, never guessed.
type Evidence struct {
	// Metric is the one that broke the limit, and Calls what it was measured on.
	Metric Metric
	Calls  uint64
	// Window is the stretch of time the rule was evaluated over.
	Window time.Duration
	// Error is the most frequent failure, as the service's own endpoint
	// answered it; Hop is the outgoing call that failure came from.
	Error *model.ErrorClass
	Hop   *model.ErrorClass
	Slow  *SlowCall
	// LogLine is the latest line a log rule matched.
	LogLine string
	// Cause is the root cause analysis' first answer, when it is one.
	Cause *model.RCACause
}

// SlowCall is the outgoing call or statement a slow service waits on longest.
type SlowCall struct {
	From, To string
	// Statement is empty for a call to another service.
	Statement string
	DBSystem  string
	P95       time.Duration
	// Usual is its p95 over the hour before, set only when it got slower.
	Usual time.Duration
	// PerRequest is set when one request makes the same call over and over.
	PerRequest float64
	Trace      string
}

// LogLines reads the lines themselves. Optional: a log store that only counts
// leaves the message without one.
type LogLines interface {
	Logs(ctx context.Context, f model.LogFilter) ([]model.LogLine, error)
}

// SlowCalls is what a latency alert reads to name the slow query or service.
// Optional: without it the alert says how slow, not what on.
type SlowCalls interface {
	StatementShifts(ctx context.Context, f model.StatementFilter) ([]model.StatementShift, error)
	Service(ctx context.Context, name string, f model.ServiceFilter) (model.ServiceDetail, error)
}

const (
	// evidenceWindow is how far back an alert looks for the slow call: wider
	// than the evaluation, for enough calls to compare. Failures are read over
	// the evaluation window itself, so their count agrees with the rate.
	evidenceWindow = 15 * time.Minute
	// evidenceMinCalls keeps one slow call from being named the slow thing.
	evidenceMinCalls = 5
	// slowShare is the part of the measured latency a call has to reach to be
	// worth naming: a 20ms query explains nothing about a 5s request.
	slowShare = 0.2
	// causeMinScore is the RCA score under which its answer stays in the
	// console: a weak lead in a page sends people the wrong way.
	causeMinScore = 0.5
)

func (r *Runner) evidence(ctx context.Context, rule Rule, sample Sample, breach Breach, cause *model.RCACause, now time.Time) Evidence {
	metric := breach.Metric
	if metric == "" {
		metric = rule.Definition.primaryMetric()
	}
	e := Evidence{Metric: metric, Calls: sample.Calls, Window: r.opts.Window}
	// An alert about something being unusually good has nothing to explain.
	if sample.Service == "" || rule.Definition.Comparator == Below {
		return e
	}
	if rule.Kind == KindLogMatch {
		e.LogLine = r.latestLine(ctx, rule, now)
		return e
	}
	switch metric {
	case MetricErrorRate:
		e.Error, e.Hop = pickErrors(r.errorClasses(ctx, rule, sample, now))
	case MetricLatencyP50, MetricLatencyP95, MetricLatencyP99, MetricSlowShare, MetricStalledShare:
		e.Slow = r.slowCall(ctx, rule, sample, metric, breach.Value, now)
	default:
		return e
	}
	e.Cause = cause
	return e
}

func (r *Runner) errorClasses(ctx context.Context, rule Rule, sample Sample, now time.Time) []model.ErrorClass {
	if r.opts.Errors == nil {
		return nil
	}
	classes, err := r.opts.Errors.Errors(ctx, model.ErrorFilter{
		Range:   model.TimeRange{From: now.Add(-r.opts.Window), To: now},
		Service: sample.Service, Environment: sample.Environment, Limit: 20,
	})
	if err != nil {
		r.logger.Warn("the error list could not be read for an alert", "rule", rule.Name, "error", err)
	}
	if sample.Operation == "" {
		return classes
	}
	// A rule about one endpoint is not explained by another one's failures.
	var own []model.ErrorClass
	for _, c := range classes {
		if c.Operation == sample.Operation || (c.Transaction != nil && c.Transaction.Name == sample.Operation) {
			own = append(own, c)
		}
	}
	return own
}

func (r *Runner) latestLine(ctx context.Context, rule Rule, now time.Time) string {
	store, ok := r.opts.Logs.(LogLines)
	if !ok {
		return ""
	}
	filter := r.logFilter(rule, now)
	filter.Limit = 1
	lines, err := store.Logs(ctx, filter)
	if err != nil {
		r.logger.Warn("the matching log line could not be read for an alert", "rule", rule.Name, "error", err)
	}
	if len(lines) == 0 {
		return ""
	}
	return causal.RedactText(lines[0].Body)
}

// pickErrors chooses the failure to name and the outgoing call behind it. The
// service's own endpoint is what a reader recognises; the client span of the
// same request says who it was calling.
func pickErrors(classes []model.ErrorClass) (entry, hop *model.ErrorClass) {
	outgoing := func(c *model.ErrorClass) bool { return c.Kind == "client" || c.Kind == "producer" }
	var top *model.ErrorClass
	// Picked here, not trusted from the order: merged and log-only rows are
	// appended after the query's ORDER BY.
	for i := range classes {
		c := &classes[i]
		if top == nil || c.Occurrences > top.Occurrences ||
			(c.Occurrences == top.Occurrences && outgoing(top) && !outgoing(c)) {
			top = c
		}
	}
	if top == nil {
		return nil, nil
	}
	entry = top
	for i := range classes {
		c := &classes[i]
		if !sameRequest(c, top) || outgoing(c) == outgoing(top) {
			continue
		}
		if outgoing(top) {
			if entry == top || c.Occurrences > entry.Occurrences {
				entry, hop = c, top
			}
		} else if c.Target != "" && (hop == nil || c.Occurrences > hop.Occurrences) {
			hop = c
		}
	}
	if hop == nil && outgoing(entry) && entry.Target != "" {
		hop = entry
	}
	return entry, hop
}

func sameRequest(a, b *model.ErrorClass) bool {
	if !a.SampleTrace.IsZero() && a.SampleTrace == b.SampleTrace {
		return true
	}
	return a.Transaction != nil && b.Transaction != nil && *a.Transaction == *b.Transaction
}

func (r *Runner) slowCall(ctx context.Context, rule Rule, sample Sample, metric Metric, value float64, now time.Time) *SlowCall {
	if r.opts.SlowCalls == nil {
		return nil
	}
	window := model.TimeRange{From: now.Add(-evidenceWindow), To: now}
	shifts, err := r.opts.SlowCalls.StatementShifts(ctx, model.StatementFilter{
		Range:       window,
		Baseline:    model.TimeRange{From: window.From.Add(-time.Hour), To: window.From},
		Environment: sample.Environment, Services: []string{sample.Service},
		SlowFactor: causal.StatementSlowFactor, Limit: 50,
	})
	if err != nil {
		r.logger.Warn("the statements could not be read for an alert", "rule", rule.Name, "error", err)
	}
	detail, err := r.opts.SlowCalls.Service(ctx, sample.Service, model.ServiceFilter{Range: window, Environment: sample.Environment})
	if err != nil {
		r.logger.Warn("the dependencies could not be read for an alert", "rule", rule.Name, "error", err)
	}
	// A share is not a time, so nothing can be measured against it.
	floor := time.Duration(0)
	if metric != MetricSlowShare && metric != MetricStalledShare {
		floor = time.Duration(value * slowShare)
	}
	return pickSlow(sample.Service, shifts, detail.Downstreams, floor)
}

// pickSlow is the call that costs one request the most time, or nil when none
// reaches the floor.
func pickSlow(service string, shifts []model.StatementShift, downstreams []model.Dependency, floor time.Duration) *SlowCall {
	var (
		best *SlowCall
		most time.Duration
		// A database is named by its statement; its edge would say less.
		named = map[string]bool{}
	)
	consider := func(c SlowCall, cost time.Duration) {
		if cost > 0 && cost >= floor && cost > most {
			best, most = &c, cost
		}
	}
	for _, s := range shifts {
		named[s.Dependency] = true
		if s.Calls < evidenceMinCalls {
			continue
		}
		c := SlowCall{From: s.Service, To: s.Dependency, Statement: s.Statement, DBSystem: s.DBSystem,
			P95: time.Duration(s.P95NS), Trace: s.SampleTrace}
		cost := c.P95
		for _, f := range causal.GradeStatements([]model.StatementShift{s}) {
			if f.Has(model.StatementAmplified) || f.Has(model.StatementRepeated) {
				c.PerRequest = float64(s.Calls) / float64(s.Traces)
				cost = time.Duration(float64(c.P95) * c.PerRequest)
			}
			if f.Has(model.StatementSlower) {
				c.Usual = time.Duration(s.BaselineP95NS)
			}
		}
		consider(c, cost)
	}
	for _, d := range downstreams {
		// A producer does not wait for the consumer, so a queue is never what
		// made the request slow.
		if named[d.Service] || d.ConnectionType == "messaging" || d.Calls < evidenceMinCalls {
			continue
		}
		consider(SlowCall{From: service, To: d.Service, P95: time.Duration(d.Latency.P95)}, time.Duration(d.Latency.P95))
	}
	return best
}

// leadingCause is the analysis' first answer when it is worth a line: the
// symptom got worse, and either a change came just before it or another service
// got worse with it.
func leadingCause(result model.RCAResult) *model.RCACause {
	if result.ChangePoint == nil || result.ChangePoint.Direction < 0 || len(result.Causes) == 0 {
		return nil
	}
	c := result.Causes[0]
	if c.Change != nil && c.Change.OccurredAt.After(result.ChangePoint.Timestamp) {
		c.Change = nil // a deploy after the trouble began did not begin it
	}
	if c.Score < causeMinScore {
		return nil
	}
	if c.Change == nil && (c.Service == result.Symptom.Service || c.Evidence.Delta <= 0) {
		return nil
	}
	return &c
}

var (
	spaces     = regexp.MustCompile(`\s+`)
	sqlSystems = map[string]bool{"postgresql": true, "mysql": true, "mariadb": true, "mssql": true, "oracle": true,
		"clickhouse": true, "sqlite": true, "db2": true, "cockroachdb": true, "h2": true}
)

// shortStatement is a statement cut to what fits on a phone.
func shortStatement(statement string) string {
	text := spaces.ReplaceAllString(strings.TrimSpace(statement), " ")
	return clip(dropColumns(text), 140)
}

// dropColumns replaces a query's column list with an ellipsis when it is long:
// it is most of the text and none of what makes the query slow, which is the
// tables and the conditions after it.
func dropColumns(text string) string {
	const verb = "select "
	if len(text) < len(verb) || !strings.EqualFold(text[:len(verb)], verb) {
		return text
	}
	depth := 0
	for i := len(verb); i+6 <= len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ' ':
			if depth == 0 && strings.EqualFold(text[i:i+6], " from ") {
				if i-len(verb) < 40 {
					return text
				}
				return text[:len(verb)] + "…" + text[i:]
			}
		}
	}
	return text
}

// clip cuts on a character, not a byte, and drops the backticks a message
// uses to mark code.
func clip(text string, limit int) string {
	text = strings.ReplaceAll(strings.TrimSpace(spaces.ReplaceAllString(text, " ")), "`", "'")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}
