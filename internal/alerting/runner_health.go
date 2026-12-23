package alerting

import (
	"context"
	"slices"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The runner's half of health rules: what is in a rule's scope this tick, and
// the two series each subject becomes.

// HealthTransactions is the business transaction read a transaction-scoped
// health rule needs. Optional: a runner without it skips those rules and says
// so, rather than reading their silence as health.
type HealthTransactions interface {
	Transactions(ctx context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error)
}

// HealthBackends is what database-scoped health rules read.
type HealthBackends interface {
	Backends(ctx context.Context, f model.BackendFilter) ([]model.Backend, error)
}

// TransactionThresholdSource is where the static thresholds come from.
type TransactionThresholdSource interface {
	TransactionThresholds(ctx context.Context) ([]model.TransactionThresholds, error)
}

// TransactionRules is transaction detection: what the transaction list leaves
// out, which the health rules judging that list leave out with it.
type TransactionRules interface {
	TransactionRules(ctx context.Context) ([]model.TransactionRule, error)
}

const (
	// maxHealthSubjects bounds one rule's fan-out. A rule over every
	// transaction of a large estate would otherwise be thousands of series,
	// and the busiest two hundred are the ones a customer notices.
	maxHealthSubjects = 200
	// healthBeforeWindow is what a relative condition is relative to: the
	// hour immediately before the evaluation window.
	healthBeforeWindow = time.Hour
)

// evaluation is one series' verdict this tick, before the state machine.
type evaluation struct {
	rule        Rule
	sample      Sample
	breach      Breach
	fingerprint string
	// sparse marks a fan-out series: one that has never fired and is not
	// firing now is not worth a row per tick, and is not stored.
	sparse bool
}

// healthData is what every health rule in a tick reads, each part fetched at
// most once and only when some rule needs it.
type healthData struct {
	window    model.TimeRange
	before    model.TimeRange
	byService map[string]model.ServiceSummary

	servicesBefore map[string]model.RED
	transactions   []model.BusinessTransaction
	txBefore       map[[2]string]model.RED
	txRules        []model.TransactionRule
	txThresholds   []model.TransactionThresholds
	databases      []model.Backend
	dbBefore       map[string]model.RED
	appOf          map[string]string
	loaded         map[string]bool
}

func (r *Runner) newHealthData(byService map[string]model.ServiceSummary, now time.Time) *healthData {
	window := model.TimeRange{From: now.Add(-r.opts.Window), To: now}
	return &healthData{
		window:    window,
		before:    model.TimeRange{From: window.From.Add(-healthBeforeWindow), To: window.From},
		byService: byService,
		loaded:    map[string]bool{},
	}
}

func (r *Runner) healthServicesBefore(ctx context.Context, d *healthData) map[string]model.RED {
	if !d.loaded["servicesBefore"] {
		d.loaded["servicesBefore"] = true
		d.servicesBefore = map[string]model.RED{}
		summaries, err := r.opts.Series.Services(ctx, model.ServiceFilter{Range: d.before})
		if err != nil {
			r.logger.Warn("health rules: the hour before could not be read", "error", err)
		}
		for _, summary := range summaries {
			d.servicesBefore[summary.Name] = summary.RED
		}
	}
	return d.servicesBefore
}

func (r *Runner) healthTransactions(ctx context.Context, d *healthData) []model.BusinessTransaction {
	if !d.loaded["transactions"] {
		d.loaded["transactions"] = true
		if r.opts.Transactions == nil {
			return nil
		}
		txs, err := r.opts.Transactions.Transactions(ctx, model.TransactionFilter{
			Range: d.window, Limit: maxHealthSubjects, Exclude: r.excludedTransactions(ctx, d),
			Thresholds: r.staticThresholds(ctx, d),
		})
		if err != nil {
			r.logger.Warn("health rules: transactions could not be read", "error", err)
		}
		d.transactions = txs
	}
	return d.transactions
}

// excludedTransactions reads the detection rules once per tick. A failure is
// logged and evaluated through: paging on a health check is a smaller wrong
// than not paging on checkout.
func (r *Runner) excludedTransactions(ctx context.Context, d *healthData) []model.TransactionRule {
	if !d.loaded["txRules"] {
		d.loaded["txRules"] = true
		if r.opts.TransactionRules == nil {
			return nil
		}
		rules, err := r.opts.TransactionRules.TransactionRules(ctx)
		if err != nil {
			r.logger.Warn("health rules: transaction detection rules could not be read", "error", err)
		}
		d.txRules = rules
	}
	return d.txRules
}

// staticThresholds reads the per-transaction thresholds once per tick; on a
// failure the transactions are graded against their baselines, and it is
// logged.
func (r *Runner) staticThresholds(ctx context.Context, d *healthData) []model.TransactionThresholds {
	if !d.loaded["txThresholds"] {
		d.loaded["txThresholds"] = true
		if r.opts.Thresholds == nil {
			return nil
		}
		thresholds, err := r.opts.Thresholds.TransactionThresholds(ctx)
		if err != nil {
			r.logger.Warn("health rules: transaction thresholds could not be read", "error", err)
		}
		d.txThresholds = thresholds
	}
	return d.txThresholds
}

func (r *Runner) healthTransactionsBefore(ctx context.Context, d *healthData) map[[2]string]model.RED {
	if !d.loaded["txBefore"] {
		d.loaded["txBefore"] = true
		d.txBefore = map[[2]string]model.RED{}
		if r.opts.Transactions == nil {
			return d.txBefore
		}
		txs, err := r.opts.Transactions.Transactions(ctx, model.TransactionFilter{
			Range: d.before, Limit: maxHealthSubjects, Exclude: r.excludedTransactions(ctx, d),
		})
		if err != nil {
			r.logger.Warn("health rules: the hour before could not be read", "error", err)
		}
		for _, tx := range txs {
			d.txBefore[[2]string{tx.Service, tx.Name}] = tx.RED
		}
	}
	return d.txBefore
}

// healthDatabases are the backends called as databases over the window.
func (r *Runner) healthDatabases(ctx context.Context, d *healthData) []model.Backend {
	if !d.loaded["databases"] {
		d.loaded["databases"] = true
		if r.opts.Backends == nil {
			return nil
		}
		backends, err := r.opts.Backends.Backends(ctx, model.BackendFilter{Range: d.window, Limit: maxHealthSubjects})
		if err != nil {
			r.logger.Warn("health rules: databases could not be read", "error", err)
		}
		for _, backend := range backends {
			if backend.ConnectionType == "db" {
				d.databases = append(d.databases, backend)
			}
		}
	}
	return d.databases
}

func (r *Runner) healthDatabasesBefore(ctx context.Context, d *healthData) map[string]model.RED {
	if !d.loaded["dbBefore"] {
		d.loaded["dbBefore"] = true
		d.dbBefore = map[string]model.RED{}
		if r.opts.Backends == nil {
			return d.dbBefore
		}
		backends, err := r.opts.Backends.Backends(ctx, model.BackendFilter{Range: d.before, Limit: maxHealthSubjects})
		if err != nil {
			r.logger.Warn("health rules: the hour before could not be read", "error", err)
		}
		for _, backend := range backends {
			d.dbBefore[backend.Name] = backend.RED
		}
	}
	return d.dbBefore
}

func (r *Runner) healthApplications(ctx context.Context, d *healthData) map[string]string {
	if !d.loaded["apps"] {
		d.loaded["apps"] = true
		d.appOf = map[string]string{}
		if r.opts.Sightings == nil {
			return d.appOf
		}
		entries, err := r.opts.Sightings.Registry(ctx, "")
		if err != nil {
			r.logger.Warn("health rules: the registry could not be read", "error", err)
		}
		for _, entry := range entries {
			if name := entry.AppName(); name != "" && entry.RetiredAt == nil {
				if _, set := d.appOf[entry.Service]; !set {
					d.appOf[entry.Service] = name
				}
			}
		}
	}
	return d.appOf
}

// healthSubjects lists what a rule is applied to this tick.
func (r *Runner) healthSubjects(ctx context.Context, rule Rule, d *healthData) []Subject {
	def := rule.Definition
	relative := def.relative()
	var appOf map[string]string
	if def.Application != "" {
		appOf = r.healthApplications(ctx, d)
	}
	inApp := func(service string) bool { return def.Application == "" || appOf[service] == def.Application }

	var subjects []Subject
	switch def.Scope {
	case ScopeTransaction:
		var before map[[2]string]model.RED
		if relative {
			before = r.healthTransactionsBefore(ctx, d)
		}
		for _, tx := range r.healthTransactions(ctx, d) {
			if (rule.Service != "" && tx.Service != rule.Service) ||
				(rule.Operation != "" && tx.Name != rule.Operation) || !inApp(tx.Service) {
				continue
			}
			subject := Subject{Service: tx.Service, Operation: tx.Name, Now: tx.RED, Health: tx.Health}
			if red, ok := before[[2]string{tx.Service, tx.Name}]; ok {
				subject.Before = &red
			}
			subjects = append(subjects, subject)
		}

	case ScopeDatabase:
		var before map[string]model.RED
		if relative {
			before = r.healthDatabasesBefore(ctx, d)
		}
		for _, db := range r.healthDatabases(ctx, d) {
			if rule.Service != "" && db.Name != rule.Service {
				continue
			}
			// A database belongs to an application when one of the
			// application's services calls it.
			if def.Application != "" && !slices.ContainsFunc(db.Callers, inApp) {
				continue
			}
			subject := Subject{Service: db.Name, Now: db.RED}
			if red, ok := before[db.Name]; ok {
				subject.Before = &red
			}
			subjects = append(subjects, subject)
		}

	default:
		var before map[string]model.RED
		if relative {
			before = r.healthServicesBefore(ctx, d)
		}
		add := func(service string) {
			subject := Subject{Service: service, Now: d.byService[service].RED}
			if red, ok := before[service]; ok {
				subject.Before = &red
			}
			subjects = append(subjects, subject)
		}
		if rule.Service != "" {
			// A named service is judged even when it sent nothing: a
			// "traffic below" condition is written for exactly that window.
			add(rule.Service)
		} else {
			for service := range d.byService {
				if inApp(service) {
					add(service)
				}
			}
		}
	}

	if len(subjects) > maxHealthSubjects {
		subjects = subjects[:maxHealthSubjects]
	}
	return subjects
}

// healthEvaluations turns a health rule into its series for this tick.
func (r *Runner) healthEvaluations(ctx context.Context, rule Rule, d *healthData, states map[string]State, now time.Time) []evaluation {
	if rule.Definition.Scope == ScopeTransaction && r.opts.Transactions == nil {
		r.logger.Warn("rule could not be evaluated", "rule", rule.Name,
			"error", "this instance cannot read business transactions")
		return nil
	}
	if rule.Definition.Scope == ScopeDatabase && r.opts.Backends == nil {
		r.logger.Warn("rule could not be evaluated", "rule", rule.Name,
			"error", "this instance cannot read databases")
		return nil
	}

	levels := rule.levels()
	out := make([]evaluation, 0, 8)
	seen := map[string]struct{}{}
	for _, subject := range r.healthSubjects(ctx, rule, d) {
		verdict := rule.EvaluateHealth(subject)
		for _, level := range levels {
			levelRule := rule
			levelRule.Severity = level
			fingerprint := HealthFingerprint(rule.ID, subject.Service, rule.Environment, subject.Operation, level)
			seen[fingerprint] = struct{}{}
			breach := Breach{Firing: verdict.Level == level,
				Unmeasured: subject.Now.Calls == 0 || subject.Now.Calls < uint64(rule.Definition.MinCalls)}
			if breach.Firing {
				breach.Summary, breach.Phrase, breach.Metric = verdict.Summary, verdict.Phrase, verdict.Metric
			}
			out = append(out, evaluation{
				rule: levelRule,
				sample: Sample{
					Service: subject.Service, Environment: rule.Environment,
					Operation: subject.Operation, At: now, Calls: subject.Now.Calls,
				},
				breach:      breach,
				fingerprint: fingerprint,
				sparse:      true,
			})
		}
	}

	// A subject that left the scope while it was firing — a transaction
	// nobody calls any more, a service that was retired — is resolved rather
	// than left firing forever with nothing to evaluate it against.
	for fingerprint, state := range states {
		if state.RuleID != rule.ID || (state.Phase != PhaseFiring && state.Phase != PhasePending) {
			continue
		}
		if _, ok := seen[fingerprint]; ok {
			continue
		}
		levelRule := rule
		levelRule.Severity = SeverityWarning
		if HealthFingerprint(rule.ID, state.Service, state.Environment, state.Operation, SeverityCritical) == fingerprint {
			levelRule.Severity = SeverityCritical
		}
		out = append(out, evaluation{
			rule: levelRule,
			sample: Sample{
				Service: state.Service, Environment: state.Environment, Operation: state.Operation, At: now,
			},
			breach:      Breach{Unmeasured: true, Summary: "no longer in the rule's scope"},
			fingerprint: fingerprint,
			sparse:      true,
		})
	}
	return out
}

// levels are the series a health rule has per subject, critical first.
func (r Rule) levels() []Severity {
	var levels []Severity
	if r.Definition.Critical != nil {
		levels = append(levels, SeverityCritical)
	}
	if r.Definition.Warning != nil {
		levels = append(levels, SeverityWarning)
	}
	return levels
}

// relative reports whether any condition is relative to the hour before, which
// is the only reason to read it.
func (d Definition) relative() bool {
	for _, criteria := range []*Criteria{d.Critical, d.Warning} {
		if criteria == nil {
			continue
		}
		for _, condition := range criteria.Conditions {
			if condition.Relative {
				return true
			}
		}
	}
	return false
}

// primaryMetric is the metric the root cause analysis is asked about: the
// first critical condition's, else the first warning condition's.
func (d Definition) primaryMetric() Metric {
	for _, criteria := range []*Criteria{d.Critical, d.Warning} {
		if criteria != nil && len(criteria.Conditions) > 0 {
			return criteria.Conditions[0].Metric
		}
	}
	return d.Metric
}
