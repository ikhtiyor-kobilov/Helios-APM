package alerting

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/intelligence/baseline"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
	"github.com/helios-io/helios/internal/slo"
)

// The loop. It ticks, reads what the span store says about every service,
// applies the rules, stores the new state and delivers what changed.
//
// It runs inside `helios serve` rather than as a second binary: it reads the
// same two stores the API does, and a separate deployable would double the
// operational surface for one goroutine. What that costs is the possibility of
// two replicas both evaluating, which the advisory lock removes.

// Series is the telemetry side of an evaluation.
type Series interface {
	Services(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error)
	RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error)
}

// BatchSeries reads one RED series per service in one query. Optional: the
// span store has it, and without it each baseline is read on its own.
type BatchSeries interface {
	REDPerService(ctx context.Context, f model.REDFilter) (map[string]model.REDSeries, error)
}

// Sightings is when telemetry last arrived for a service, as the control plane
// recorded it.
//
// A heartbeat rule cannot use the span store for this. The rollup is read over
// one evaluation window, so a service silent for longer than that window is not
// in the answer at all and its last sighting reads as zero — which is
// indistinguishable from a service that never reported, and leaves the rule
// quiet through exactly the outage it was written to catch. The registry has no
// window: the collector writes last_seen_at on every flush and it stays.
//
// Optional. Without it a heartbeat rule still works for a service inside the
// window, which is what it did before this interface existed.
type Sightings interface {
	Registry(ctx context.Context, environment string) ([]model.ServiceRegistryEntry, error)
}

// Objectives is the SLO half of the control plane. Optional: without it a
// slo_burn rule reports that it could not read its objective, which is visibly
// broken rather than quietly silent.
type Objectives interface {
	SLO(ctx context.Context, id int64) (slo.Objective, error)
}

// SLIWindows counts good and total events over one window. It is separate from
// Series because an SLI is not a RED series: it is a pair of counts against a
// threshold, read from a rollup built for exactly this question.
type SLIWindows interface {
	SLIWindow(ctx context.Context, objective slo.Objective, from, to time.Time) (slo.Counts, error)
}

// Analyzer produces the "likely cause" line. Optional: without it an alert
// still says what broke, just not what probably caused it.
type Analyzer interface {
	Analyze(ctx context.Context, req model.RCARequest) (model.RCAResult, error)
}

// LogVolumes counts log lines. Optional: without it a log_match rule reports
// that it cannot be evaluated rather than reading as zero lines.
type LogVolumes interface {
	LogVolume(ctx context.Context, f model.LogFilter, step time.Duration) (model.LogVolume, error)
}

// Policies supplies the routing policies. Optional: without it alerts go to
// their rules' channels only, which is how they went before policies existed.
type Policies interface {
	EnabledPolicies(ctx context.Context) ([]Policy, error)
}

// SyntheticAvailability counts a synthetic check's passing and total runs.
// Optional: without it a synthetic rule reports it cannot be evaluated.
type SyntheticAvailability interface {
	Availability(ctx context.Context, checkID int64, from, to time.Time) (ok, total int, err error)
}

// Channels supplies the delivery destinations.
type Channels interface {
	Channels(ctx context.Context) ([]notify.Channel, error)
}

// Runbooks is the service registry, used for the runbook link in a message.
// Optional.
type Runbooks interface {
	RegistryEntry(ctx context.Context, service, environment string) (model.ServiceRegistryEntry, error)
}

// Incidents records the outage an alert is part of. Optional: an instance with
// no control-plane incident tracking still alerts, it just keeps no story.
//
// It takes the tracker's own types rather than an alert, because deciding
// whether this alert joins an incident or starts one is a rule about incidents,
// not about evaluation.
type Incidents interface {
	Detected(ctx context.Context, d incident.Detection) (incident.Incident, error)
	Recovered(ctx context.Context, fingerprint string, at time.Time) (incident.Incident, error)
}

// Lock is the guarantee that exactly one process evaluates.
type Lock interface {
	// Acquire reports whether this process now holds the lock. It is called
	// every tick: a process that lost it must stop evaluating, and one that
	// starts while another holds it must be able to take over later.
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// Writer is the write half of the store the runner needs on top of Store,
// separated so the read-only fake in a test stays small.
type Writer interface {
	AcknowledgeAlert(ctx context.Context, fingerprint, by string, at time.Time) (State, error)
	CreateSilence(ctx context.Context, s Silence, authorUserID int64) (Silence, error)
}

// RunnerOptions configures the loop.
type RunnerOptions struct {
	Store    Store
	Writer   Writer
	Series   Series
	Channels Channels
	Policies Policies
	// Sightings answers "when did this service last send anything" without a
	// window. Heartbeat rules read it; nothing else does.
	Sightings Sightings
	Dispatch  *notify.Dispatcher
	RCA       Analyzer
	Runbooks  Runbooks
	// Objectives and SLI are what slo_burn rules need. Both nil is a valid
	// deployment — one with no SLOs — and the rules say so rather than
	// pretending nothing is burning.
	Objectives Objectives
	SLI        SLIWindows
	// Transactions is what transaction-scoped health rules read. Optional:
	// without it those rules log that they cannot be evaluated.
	Transactions HealthTransactions
	// TransactionRules are the transactions the list leaves out, which a rule
	// over every transaction leaves out too. Optional.
	TransactionRules TransactionRules
	// Thresholds are the static thresholds set per transaction, which the
	// slow and stalled shares are measured against when there are some.
	Thresholds TransactionThresholdSource
	// Backends is what database-scoped health rules read. Optional, the same
	// way Transactions is.
	Backends HealthBackends
	// Logs is what log_match rules count.
	Logs LogVolumes
	// Synthetics is what synthetic rules read.
	Synthetics SyntheticAvailability
	Incidents  Incidents
	Lock       Lock
	Logger     *slog.Logger
	// Observe, when set, is told how each tick went: when it started,
	// whether this process held the lock, and its error. It is how the
	// system health page knows a loop has stopped succeeding.
	Observe func(started time.Time, held bool, err error)
	// ConsoleURL resolves the address the Open button points at. It is a
	// function because the setting behind it is editable at runtime, and a
	// value captured at start-up would send people to the old address until
	// somebody restarted the process. Nil, or an empty answer, drops the
	// button rather than rendering a dead link.
	ConsoleURL func(context.Context) string
	// Language resolves the language messages are written in (an instance
	// setting, editable at runtime like ConsoleURL). Nil is English.
	Language func(context.Context) string
	// Interval is how often rules are evaluated. Thirty seconds is a
	// compromise: fast enough that a `for` of two minutes means what it says,
	// slow enough that the span store is queried twice a minute rather than
	// per second.
	Interval time.Duration
	// Window is how much history each evaluation reads. It is wider than the
	// interval so a rollup that has not finished merging does not read as a
	// service falling silent.
	Window time.Duration
	Now    func() time.Time
}

const (
	defaultInterval = 30 * time.Second
	defaultWindow   = 5 * time.Minute
	// baselineWindow is how much history a deviation rule fits against, and
	// baselineStep is its resolution. Twelve hours at five minutes is 144
	// points: enough for the daily shape to appear, small enough to fit and
	// forecast in microseconds.
	baselineWindow = 12 * time.Hour
	baselineStep   = 5 * time.Minute
)

// Runner evaluates rules and delivers what changed.
type Runner struct {
	opts   RunnerOptions
	logger *slog.Logger
	now    func() time.Time

	// baselines holds the series deviation rules fit against, for one
	// baselineStep: a twelve-hour series at five-minute resolution changes
	// one point per step, and refetching it every thirty-second tick for
	// every rule was, at estate scale, most of ClickHouse's work.
	baselineMu sync.Mutex
	baselines  baselineCache

	mu        sync.Mutex
	holdsLock bool
}

func NewRunner(opts RunnerOptions) *Runner {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Interval <= 0 {
		opts.Interval = defaultInterval
	}
	if opts.Window <= 0 {
		opts.Window = defaultWindow
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Runner{opts: opts, logger: opts.Logger, now: func() time.Time { return opts.Now().UTC() }}
}

// Run evaluates until the context ends.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.opts.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if r.opts.Lock != nil && r.heldLock() {
				if err := r.opts.Lock.Release(context.WithoutCancel(ctx)); err != nil {
					r.logger.Warn("evaluator lock could not be released", "error", err)
				}
			}
			return
		case <-ticker.C:
			started := time.Now()
			err := r.Tick(ctx)
			if err != nil {
				r.logger.Error("alert evaluation failed", "error", err)
			}
			if r.opts.Observe != nil {
				r.opts.Observe(started, r.opts.Lock == nil || r.heldLock(), err)
			}
		}
	}
}

// Tick is one evaluation round. It is exported so a test drives it directly
// rather than waiting for a ticker.
func (r *Runner) Tick(ctx context.Context) error {
	if !r.claim(ctx) {
		return nil
	}
	now := r.now()

	rules, err := r.opts.Store.EnabledRules(ctx)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return nil
	}
	states, err := r.opts.Store.AlertStates(ctx)
	if err != nil {
		return err
	}
	silences, err := r.opts.Store.ActiveSilences(ctx, now)
	if err != nil {
		return err
	}

	// One query for every service, reused by every rule that names one. A
	// query per rule would make an instance with fifty rules issue fifty
	// identical reads a minute.
	summaries, err := r.opts.Series.Services(ctx, model.ServiceFilter{
		Range: model.TimeRange{From: now.Add(-r.opts.Window), To: now},
	})
	if err != nil {
		return err
	}
	byService := make(map[string]model.ServiceSummary, len(summaries))
	for _, summary := range summaries {
		byService[summary.Name] = summary
	}

	// Every deviation rule's history in one read per environment, once per
	// baseline step.
	r.prefetchBaselines(ctx, rules, now)

	// One registry read per tick, and only when a heartbeat rule is enabled:
	// an instance without one should not pay for the query.
	sightings := r.sightings(ctx, rules)

	// One evaluation per objective, not per rule: two rules watching the same
	// SLO would otherwise issue the same seven window queries twice.
	burns := r.burnStates(ctx, rules, now)

	// Every series' verdict first, then one pass through the state machine.
	// A health rule is many series — one per subject in its scope and level —
	// and every other kind is one.
	var evaluations []evaluation
	health := r.newHealthData(byService, now)
	for _, rule := range rules {
		if rule.Kind == KindHealth {
			evaluations = append(evaluations, r.healthEvaluations(ctx, rule, health, states, now)...)
			continue
		}
		sample := r.sample(ctx, rule, byService, sightings, now)
		switch rule.Kind {
		case KindLogMatch:
			sample = r.logSample(ctx, rule, now)
		case KindSynthetic:
			sample = r.syntheticSample(ctx, rule, now)
		}
		if rule.Kind == KindSLOBurn {
			sample.Burn = burns[rule.SLOID]
			if state, ok := burns[rule.SLOID]; ok && state != nil {
				// A burn rule is about a promise, and the promise names the
				// service. Attributing the alert to the rule's own (often
				// empty) service would produce a fingerprint nobody can group
				// or scope.
				sample.Service, sample.Environment = state.service, state.environment
				sample.Operation = state.operation
				sample.Missing = false
			}
		}
		breach := rule.Evaluate(sample, now)
		if breach.Err != nil {
			// A rule that cannot be evaluated is visibly broken rather than
			// quietly never firing.
			r.logger.Warn("rule could not be evaluated", "rule", rule.Name, "error", breach.Err)
			continue
		}

		evaluations = append(evaluations, evaluation{
			rule: rule, sample: sample, breach: breach,
			fingerprint: Fingerprint(rule.ID, sample.Service, sample.Environment, sample.Operation),
		})
	}

	var (
		firing     []Alert
		resolved   []Alert
		escalating []Alert
	)
	for _, ev := range evaluations {
		rule, sample, breach, fingerprint := ev.rule, ev.sample, ev.breach, ev.fingerprint
		previous, known := states[fingerprint]
		if ev.sparse && !known && !breach.Firing {
			continue
		}
		previous.Fingerprint = fingerprint
		previous.Service, previous.Environment, previous.Operation = sample.Service, sample.Environment, sample.Operation

		decision := rule.Step(previous, breach, now)
		alert := Alert{State: decision.State, Rule: rule}

		var snapshot []byte
		if decision.Notify == NotifyFiring {
			// Taken at the moment it fires, and frozen: the telemetry this was
			// computed from ages out, and a postmortem read next month still
			// needs the evidence.
			snapshot, alert.Cause, alert.CausePhrase = r.analyze(ctx, rule, sample, now)
		}
		if err := r.opts.Store.SaveAlertState(ctx, decision.State, snapshot); err != nil {
			r.logger.Error("alert state could not be stored", "rule", rule.Name, "error", err)
			continue
		}
		if decision.Notify == NotifyNone {
			continue
		}

		// Before the silence check, deliberately: a silence says do not tell
		// anybody, not do not record it. An outage that happened during a
		// maintenance window is still an outage with a postmortem to write.
		r.track(ctx, rule, alert, decision.Notify, snapshot, now)

		if silence, ok := FirstSilencing(silences, decision.State, rule, now); ok {
			r.logger.Info("notification suppressed by a silence",
				"rule", rule.Name, "service", sample.Service, "reason", silence.Reason)
			continue
		}
		alert.Runbook = r.runbook(ctx, sample)

		switch decision.Notify {
		case NotifyFiring:
			firing = append(firing, alert)
		case NotifyResolved:
			resolved = append(resolved, alert)
		case NotifyEscalation:
			escalating = append(escalating, alert)
		}
	}

	r.deliver(ctx, firing, NotifyFiring, now)
	r.deliver(ctx, resolved, NotifyResolved, now)
	r.deliver(ctx, escalating, NotifyEscalation, now)
	return nil
}

// track opens or closes the incident behind an alert.
//
// A failure here is logged and not returned: the incident is the story of the
// outage, and losing the story must not stop the notification that says the
// outage is happening.
func (r *Runner) track(ctx context.Context, rule Rule, alert Alert, notification Notification, snapshot []byte, now time.Time) {
	if r.opts.Incidents == nil {
		return
	}
	state := alert.State
	switch notification {
	case NotifyFiring:
		_, err := r.opts.Incidents.Detected(ctx, incident.Detection{
			Fingerprint: state.Fingerprint,
			RuleID:      rule.ID,
			// The rule's name is the title an operator recognises; the state's
			// summary is the numbers, and it changes every evaluation.
			Title:       rule.Name,
			Summary:     state.Summary,
			Service:     state.Service,
			Environment: state.Environment,
			Severity:    incident.Severity(rule.Severity),
			Snapshot:    snapshot,
			At:          now,
		})
		if err != nil {
			r.logger.Error("incident could not be opened", "rule", rule.Name, "error", err)
		}
	case NotifyResolved:
		if _, err := r.opts.Incidents.Recovered(ctx, state.Fingerprint, now); err != nil {
			r.logger.Error("incident could not be resolved", "rule", rule.Name, "error", err)
		}
	}
}

// burnStates evaluates every objective a slo_burn rule in this tick watches.
//
// The budget and the burn rates deliberately come from different windows: the
// budget is the objective's own window to date, and the rates are the pairs.
// Reading both from one window would be circular — see slo.Exhaustion.
func (r *Runner) burnStates(ctx context.Context, rules []Rule, now time.Time) map[int64]*BurnState {
	wanted := make(map[int64]bool)
	for _, rule := range rules {
		if rule.Kind == KindSLOBurn && rule.SLOID > 0 {
			wanted[rule.SLOID] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	if r.opts.Objectives == nil || r.opts.SLI == nil {
		r.logger.Warn("slo_burn rules exist but this process has no SLO source",
			"objectives", len(wanted))
		return nil
	}

	objectives := r.objectives(ctx, wanted)
	// Every objective's burn windows and budget in one read (per subject
	// kind) where the store can: with an objective on every discovered
	// service, a read per objective could not finish inside a tick.
	counts := slo.ReadWindowsMany(ctx, r.opts.SLI, objectives, now, slo.Durations())
	states := make(map[int64]*BurnState, len(objectives))
	for _, objective := range objectives {
		read, ok := counts[objective.ID]
		if !ok {
			r.logger.Warn("sli windows could not be read", "slo", objective.ID)
			continue
		}
		states[objective.ID] = burnStateOf(objective, read)
	}
	return states
}

// objectives reads the objectives the rules watch: all at once when the
// control plane can list them, one by one otherwise.
func (r *Runner) objectives(ctx context.Context, wanted map[int64]bool) []slo.Objective {
	if lister, ok := r.opts.Objectives.(interface {
		SLOs(ctx context.Context) ([]slo.Objective, error)
	}); ok {
		if all, err := lister.SLOs(ctx); err == nil {
			out := make([]slo.Objective, 0, len(wanted))
			for _, objective := range all {
				if wanted[objective.ID] {
					out = append(out, objective)
				}
			}
			return out
		}
	}
	out := make([]slo.Objective, 0, len(wanted))
	for id := range wanted {
		objective, err := r.opts.Objectives.SLO(ctx, id)
		if err != nil {
			r.logger.Warn("objective could not be read", "slo", id, "error", err)
			continue
		}
		out = append(out, objective)
	}
	return out
}

// burnStateOf evaluates one objective from its windows: its burn-rate
// pairs and its budget to date.
func burnStateOf(objective slo.Objective, read map[time.Duration]slo.Counts) *BurnState {
	counts := make(map[time.Duration]slo.Counts, len(slo.Durations()))
	for _, window := range slo.Durations() {
		counts[window] = read[window]
	}
	full := read[objective.Window()]
	budget := slo.Compute(objective, full)

	results := slo.Evaluate(objective, counts)
	state := &BurnState{
		Objective:   objective.Name,
		service:     objective.Service,
		environment: objective.Environment,
		operation:   objective.Operation,
	}
	if worst, ok := slo.Worst(results); ok {
		state.Breached = true
		state.Rate = worst.LongRate
		state.Summary = slo.Describe(objective, worst, budget)
		state.Phrase = slo.DescribePhrase(objective, worst, budget)
		state.Pair = fmt.Sprintf("%s %.1fx", worst.Window.Severity, worst.Window.Factor)
	} else {
		for _, result := range results {
			if result.LongRate > state.Rate {
				state.Rate = result.LongRate
			}
		}
		state.Summary = slo.FormatBudget(budget, state.Rate)
	}
	return state
}

// sightings reads the registry when a heartbeat rule needs it, keyed by service
// and environment. A failure is logged and returns nothing: the heartbeat then
// falls back to the window, which is what it read before this existed.
func (r *Runner) sightings(ctx context.Context, rules []Rule) map[string]time.Time {
	if r.opts.Sightings == nil {
		return nil
	}
	wanted := false
	for _, rule := range rules {
		if rule.Kind == KindHeartbeat {
			wanted = true
			break
		}
	}
	if !wanted {
		return nil
	}
	entries, err := r.opts.Sightings.Registry(ctx, "")
	if err != nil {
		r.logger.Warn("the registry could not be read, so heartbeats fall back to the evaluation window",
			"error", err)
		return nil
	}
	seen := make(map[string]time.Time, len(entries))
	for _, entry := range entries {
		seen[sightingKey(entry.Service, entry.Environment)] = entry.LastSeenAt
	}
	return seen
}

// sightingKey pairs a service with its environment. A rule that names no
// environment matches the service under the empty one, which is how a rule
// written before environments were filled in keeps working.
func sightingKey(service, environment string) string {
	return service + "\x00" + environment
}

// sample assembles what one rule needs to be evaluated.
func (r *Runner) sample(ctx context.Context, rule Rule, byService map[string]model.ServiceSummary,
	sightings map[string]time.Time, now time.Time) Sample {
	sample := Sample{
		Service:     rule.Service,
		Environment: rule.Environment,
		Operation:   rule.Operation,
		At:          now,
	}

	summary, ok := byService[rule.Service]
	if !ok {
		sample.Missing = true
		// The window has nothing, which for a heartbeat is the interesting
		// case rather than the uninformative one: the service may have been
		// silent for hours. The registry is asked before giving up.
		sample.LastSeen = lastSighting(sightings, rule)
		return sample
	}
	sample.LastSeen = summary.LastSeen
	if seen := lastSighting(sightings, rule); seen.After(sample.LastSeen) {
		// The registry is written by the collector on every flush, so it is
		// never behind the rollup, which waits on a merge.
		sample.LastSeen = seen
	}
	sample.Value = metricValue(rule.Definition.Metric, summary.RED)
	// A rollup with no calls in the window has no latency and no error rate;
	// reading its zeroes as measurements is how a quiet service pages somebody.
	sample.Missing = summary.Calls == 0

	if rule.Kind == KindBaselineDeviation && !sample.Missing {
		sample.Baseline = r.fitBaseline(ctx, rule, now)
	}
	return sample
}

// logSample counts the lines a log_match rule matches over the window, as one
// bucket the width of the window so the store's histogram query answers it.
func (r *Runner) logSample(ctx context.Context, rule Rule, now time.Time) Sample {
	sample := Sample{Service: rule.Service, Environment: rule.Environment, At: now}
	if r.opts.Logs == nil {
		r.logger.Warn("log rule has no log store to count from", "rule", rule.Name)
		sample.Missing = true
		return sample
	}
	d := rule.Definition
	filter := model.LogFilter{
		Range:       model.TimeRange{From: now.Add(-r.opts.Window), To: now},
		Service:     rule.Service,
		Environment: rule.Environment,
		Search:      d.Search,
		Attributes:  d.Attributes,
	}
	if d.Level != "" {
		filter.MinSeverity, _ = model.SeverityFromLevel(d.Level)
	}
	volume, err := r.opts.Logs.LogVolume(ctx, filter, r.opts.Window)
	if err != nil {
		// Not zero: a Below rule would page on a database that is down.
		r.logger.Warn("log rule could not count lines", "rule", rule.Name, "error", err)
		sample.Missing = true
		return sample
	}
	for _, point := range volume.Points {
		sample.Value += float64(point.Total)
	}
	return sample
}

// syntheticSample is the share of a check's runs in the window that passed.
func (r *Runner) syntheticSample(ctx context.Context, rule Rule, now time.Time) Sample {
	sample := Sample{Service: rule.Service, Environment: rule.Environment, At: now, Missing: true}
	if r.opts.Synthetics == nil {
		return sample
	}
	ok, total, err := r.opts.Synthetics.Availability(ctx, rule.Definition.CheckID, now.Add(-r.opts.Window), now)
	if err != nil {
		r.logger.Warn("synthetic rule could not read its check", "rule", rule.Name, "error", err)
		return sample
	}
	if total > 0 {
		sample.Missing = false
		sample.Value = float64(ok) / float64(total)
	}
	return sample
}

func metricValue(metric Metric, red model.RED) float64 {
	switch metric {
	case MetricLatencyP99:
		return float64(red.Latency.P99)
	case MetricLatencyP50:
		return float64(red.Latency.P50)
	case MetricErrorRate:
		return red.ErrorRate
	case MetricRate:
		return red.CallsPerSec
	default:
		return 0
	}
}

// fitBaseline fits a seasonal model to the recent series.
//
// It is fitted per evaluation rather than stored, which costs one query and a
// linear fit per deviation rule per tick. The alternative — the baseline_models
// table — is a background refit job and a staleness question, and phase 12 does
// not need one to answer "is this abnormal now".
func (r *Runner) fitBaseline(ctx context.Context, rule Rule, now time.Time) *Band {
	series, err := r.baselineSeries(ctx, rule, now)
	if err != nil {
		r.logger.Warn("baseline series could not be read", "rule", rule.Name, "error", err)
		return nil
	}

	values := make([]float64, 0, len(series.Points))
	for _, point := range series.Points {
		if point.Calls == 0 {
			continue
		}
		values = append(values, metricValue(rule.Definition.Metric, point.RED))
	}
	// A day's shape needs a day's points. Fewer than two seasons and the fit
	// describes noise, so no band is reported and the rule stays quiet.
	seasonLength := int(time.Hour / baselineStep)
	if len(values) < 2*seasonLength {
		return nil
	}

	// Named fitted, not model: the model package is imported here under that
	// name and shadowing it is how the next edit to this function breaks.
	fitted, err := baseline.Fit(values, seasonLength)
	if err != nil {
		return nil
	}
	forecast := fitted.Forecast(1)
	if len(forecast) == 0 {
		return nil
	}
	return &Band{Expected: forecast[0], StdDev: fitted.ResidualStdDev}
}

func (r *Runner) analyze(ctx context.Context, rule Rule, sample Sample, now time.Time) ([]byte, string, *model.Phrase) {
	if r.opts.RCA == nil || sample.Service == "" {
		return nil, "", nil
	}

	result, err := r.opts.RCA.Analyze(ctx, model.RCARequest{
		Symptom: model.RCASymptom{
			Service:   sample.Service,
			Operation: sample.Operation,
			Metric:    rcaMetric(rule.Definition.primaryMetric()),
		},
		Environment: sample.Environment,
		Range:       model.TimeRange{From: now.Add(-time.Hour), To: now},
	})
	if err != nil {
		r.logger.Warn("root cause analysis failed for an alert", "rule", rule.Name, "error", err)
		return nil, "", nil
	}

	// With no change point the narrative says there is nothing to explain.
	// That is worth keeping in the snapshot, but not worth a line in a page:
	// "no cause to find" under every alert teaches people to skip the line.
	narrative, phrase := result.Narrative, result.NarrativePhrase
	if result.ChangePoint == nil {
		narrative, phrase = "", nil
	}
	snapshot, err := json.Marshal(result)
	if err != nil {
		return nil, narrative, phrase
	}
	return snapshot, narrative, phrase
}

// rcaMetric maps a rule's metric onto the analyzer's vocabulary. A heartbeat
// has no metric of its own, so it asks about error rate — the question "what
// else changed when this went quiet" is the useful one.
func rcaMetric(metric Metric) model.MetricKind {
	switch metric {
	case "":
		return model.MetricKind(MetricErrorRate)
	case MetricLatencyP95, MetricSlowShare, MetricStalledShare:
		// The analyzer reads the percentiles the rollups keep; a slow tail is
		// asked about as the tail it is.
		return model.MetricKind(MetricLatencyP99)
	}
	return model.MetricKind(metric)
}

func (r *Runner) runbook(ctx context.Context, sample Sample) string {
	if r.opts.Runbooks == nil || sample.Service == "" {
		return ""
	}
	entry, err := r.opts.Runbooks.RegistryEntry(ctx, sample.Service, sample.Environment)
	if err != nil {
		return ""
	}
	return entry.RunbookURL
}

// deliver groups what changed and sends one message per group.
func (r *Runner) deliver(ctx context.Context, alerts []Alert, notification Notification, now time.Time) {
	if len(alerts) == 0 || r.opts.Dispatch == nil || r.opts.Channels == nil {
		return
	}

	channels, err := r.opts.Channels.Channels(ctx)
	if err != nil {
		r.logger.Error("channels could not be read", "error", err)
		return
	}
	byID := make(map[int64]notify.Channel, len(channels))
	for _, channel := range channels {
		byID[channel.ID] = channel
	}

	var onCall []string
	if names, err := r.opts.Store.OnCallAt(ctx, now); err == nil {
		onCall = names
	}

	var policies []Policy
	if r.opts.Policies != nil {
		// A policy store that cannot be read still leaves the rules' own
		// channels: losing the routing must not lose the page.
		if policies, err = r.opts.Policies.EnabledPolicies(ctx); err != nil {
			r.logger.Error("alert policies could not be read", "error", err)
		}
	}

	for _, group := range GroupAlerts(alerts) {
		targets := r.targets(group, byID, notification, policies)
		if len(targets) == 0 {
			// A rule with no channel is a rule that fires into nothing. It is
			// worth saying out loud, because the state is stored and the
			// console will show it firing while nobody was told.
			r.logger.Warn("an alert fired with no channel to deliver it",
				"group", group.Title(), "notification", notification)
			continue
		}
		message := Render(group, notification, RenderOptions{
			ConsoleURL: r.consoleURL(ctx), OnCall: onCall, Language: r.language(ctx),
		})
		if err := r.opts.Dispatch.Dispatch(ctx, targets, message, string(notification), group.Key); err != nil {
			r.logger.Warn("alert notification failed", "group", group.Title(), "error", err)
		}
	}
}

// targets is the union of the channels every rule in the group names.
// Escalation goes to the escalation channels instead: escalating to the chat
// that already ignored the alert is not escalation.
func (r *Runner) targets(group Group, byID map[int64]notify.Channel, notification Notification, policies []Policy) []notify.Channel {
	seen := make(map[int64]struct{}, 4)
	targets := make([]notify.Channel, 0, 4)

	for _, alert := range group.Alerts {
		ids := alert.Rule.ChannelIDs
		if notification == NotifyEscalation && len(alert.Rule.EscalationChannelIDs) > 0 {
			ids = alert.Rule.EscalationChannelIDs
		} else {
			// Policies route the firing and the resolution, so whoever was
			// paged hears the all-clear; escalation stays the rule's own.
			for _, policy := range policies {
				if policy.Matches(alert) {
					ids = append(slices.Clone(ids), policy.ChannelIDs...)
				}
			}
		}
		for _, id := range ids {
			if _, ok := seen[id]; ok {
				continue
			}
			channel, ok := byID[id]
			if !ok {
				continue
			}
			seen[id] = struct{}{}
			targets = append(targets, channel)
		}
	}
	return targets
}

func (r *Runner) consoleURL(ctx context.Context) string {
	if r.opts.ConsoleURL == nil {
		return ""
	}
	return r.opts.ConsoleURL(ctx)
}

// language is the instance's notification language; anything it does not
// know is English.
func (r *Runner) language(ctx context.Context) i18n.Locale {
	if r.opts.Language == nil {
		return i18n.EN
	}
	if l, ok := i18n.Parse(r.opts.Language(ctx)); ok {
		return l
	}
	return i18n.EN
}

func causeOf(group Group) (string, *model.Phrase) {
	for _, alert := range group.Alerts {
		if alert.Cause != "" {
			return alert.Cause, alert.CausePhrase
		}
	}
	return "", nil
}

// claim reports whether this process may evaluate this tick.
func (r *Runner) claim(ctx context.Context) bool {
	if r.opts.Lock == nil {
		return true
	}

	held, err := r.opts.Lock.Acquire(ctx)
	if err != nil {
		r.logger.Warn("evaluator lock could not be taken", "error", err)
		return false
	}

	r.mu.Lock()
	was := r.holdsLock
	r.holdsLock = held
	r.mu.Unlock()

	// Logged on the edge only. Another replica holding the lock is the system
	// working as designed, and saying so every thirty seconds would bury the
	// lines that matter.
	if was != held {
		if held {
			r.logger.Info("this process is now the alert evaluator")
		} else {
			r.logger.Info("another process is the alert evaluator; not evaluating here")
		}
	}
	return held
}

func (r *Runner) heldLock() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.holdsLock
}

// --- callbacks ----------------------------------------------------------------

var _ notify.CallbackHandler = (*Runner)(nil)

// Acknowledge is the Telegram button. The actor is whatever the channel could
// prove, which for Telegram is a Telegram name.
func (r *Runner) Acknowledge(ctx context.Context, fingerprint, by string) error {
	if r.opts.Writer == nil {
		return nil
	}
	_, err := r.opts.Writer.AcknowledgeAlert(ctx, fingerprint, by, r.now())
	return err
}

// Silence suppresses an alert's own series for a while. It is deliberately
// narrow — this rule, this service — because a button pressed on a phone should
// not be able to silence an instance.
func (r *Runner) Silence(ctx context.Context, fingerprint, by string, d time.Duration) error {
	if r.opts.Writer == nil {
		return nil
	}

	states, err := r.opts.Store.AlertStates(ctx)
	if err != nil {
		return err
	}
	state, ok := states[fingerprint]
	if !ok {
		return model.ErrNotFound
	}

	now := r.now()
	_, err = r.opts.Writer.CreateSilence(ctx, Silence{
		Reason:      "silenced from a notification",
		Author:      by,
		Service:     state.Service,
		Environment: state.Environment,
		Operation:   state.Operation,
		RuleID:      state.RuleID,
		StartsAt:    now,
		EndsAt:      now.Add(d),
		Recurrence:  RecurrenceNone,
	}, 0)
	return err
}

// lastSighting finds a rule's service in the registry, preferring the exact
// environment and falling back to any row with the same name.
func lastSighting(sightings map[string]time.Time, rule Rule) time.Time {
	if len(sightings) == 0 {
		return time.Time{}
	}
	if seen, ok := sightings[sightingKey(rule.Service, rule.Environment)]; ok {
		return seen
	}
	var newest time.Time
	for key, seen := range sightings {
		name, _, found := strings.Cut(key, "\x00")
		if found && name == rule.Service && seen.After(newest) {
			newest = seen
		}
	}
	return newest
}
