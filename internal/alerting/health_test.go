package alerting_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
)

func red(calls, errors uint64, p95 time.Duration) model.RED {
	return model.RED{
		Calls: calls, Errors: errors, ErrorRate: model.ErrorRatio(errors, calls),
		CallsPerSec: float64(calls) / 300, Latency: model.Quantiles{P95: uint64(p95), P99: uint64(2 * p95)},
	}
}

func healthRule(scope alerting.Scope) alerting.Rule {
	return alerting.Rule{
		ID: 7, Name: "tier health", Kind: alerting.KindHealth, Enabled: true,
		Severity: alerting.SeverityWarning, ChannelIDs: []int64{1},
		Definition: alerting.Definition{
			Scope: scope,
			Critical: &alerting.Criteria{Match: alerting.MatchAny, Conditions: []alerting.Condition{
				{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.10},
			}},
			Warning: &alerting.Criteria{Match: alerting.MatchAll, Conditions: []alerting.Condition{
				{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.02},
				{Metric: alerting.MetricLatencyP95, Comparator: alerting.Above, Threshold: 2, Relative: true},
			}},
		},
	}
}

func TestEvaluateHealth_CriticalBeforeWarning(t *testing.T) {
	rule := healthRule(alerting.ScopeService)
	before := red(1000, 0, 100*time.Millisecond)

	critical := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(100, 20, 300*time.Millisecond), Before: &before})
	if critical.Level != alerting.SeverityCritical || !strings.Contains(critical.Summary, "Error rate is 20.0%") {
		t.Errorf("verdict = %+v, want critical on the error rate", critical)
	}

	// 5% errors and three times the hour before: both warning conditions hold.
	warning := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(100, 5, 300*time.Millisecond), Before: &before})
	if warning.Level != alerting.SeverityWarning || !strings.Contains(warning.Summary, "3.0× the hour before") {
		t.Errorf("verdict = %+v, want a warning naming both conditions", warning)
	}

	// The same errors with no hour before: the relative condition is
	// unmeasured, and an "all" cannot be confirmed by what nobody measured.
	unconfirmed := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(100, 5, 300*time.Millisecond)})
	if unconfirmed.Level != "" {
		t.Errorf("verdict = %+v, want nothing without the hour before", unconfirmed)
	}
}

func TestEvaluateHealth_TrafficThatStoppedIsAMeasurement(t *testing.T) {
	rule := alerting.Rule{Definition: alerting.Definition{
		Scope: alerting.ScopeService,
		Critical: &alerting.Criteria{Match: alerting.MatchAll, Conditions: []alerting.Condition{
			{Metric: alerting.MetricRate, Comparator: alerting.Below, Threshold: 0.1},
		}},
	}}
	if got := rule.EvaluateHealth(alerting.Subject{Service: "a"}); got.Level != alerting.SeverityCritical {
		t.Errorf("no calls at all = %+v, want critical on a rate floor", got)
	}
}

func TestEvaluateHealth_LowTrafficIsNotJudged(t *testing.T) {
	rule := healthRule(alerting.ScopeService)
	rule.Definition.MinCalls = 20
	if got := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(3, 3, time.Second)}); got.Level != "" {
		t.Errorf("three failed calls = %+v, want no verdict under min_calls", got)
	}
}

// A p95 over 12 calls is the slowest of them, whatever min_calls says.
func TestEvaluateHealth_APercentileOfTooFewCallsIsUnmeasured(t *testing.T) {
	rule := alerting.Rule{Definition: alerting.Definition{
		Scope: alerting.ScopeService,
		Critical: &alerting.Criteria{Match: alerting.MatchAll, Conditions: []alerting.Condition{
			{Metric: alerting.MetricLatencyP95, Comparator: alerting.Above, Threshold: float64(500 * time.Millisecond)},
		}},
	}}
	if got := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(12, 0, time.Second)}); got.Level != "" {
		t.Errorf("a p95 of 12 calls = %+v, want no verdict", got)
	}
	if got := rule.EvaluateHealth(alerting.Subject{Service: "a", Now: red(20, 0, time.Second)}); got.Level != alerting.SeverityCritical {
		t.Errorf("a p95 of 20 calls = %+v, want critical", got)
	}
}

func TestEvaluateHealth_SlowShareReadsTheScorecard(t *testing.T) {
	rule := alerting.Rule{Definition: alerting.Definition{
		Scope: alerting.ScopeTransaction,
		Critical: &alerting.Criteria{Match: alerting.MatchAll, Conditions: []alerting.Condition{
			{Metric: alerting.MetricStalledShare, Comparator: alerting.Above, Threshold: 0.05},
		}},
	}}
	health := &model.TransactionHealth{Normal: 90, Slow: 2, VerySlow: 4, Stalled: 4, BaselineNs: 1e8}
	if got := rule.EvaluateHealth(alerting.Subject{Now: red(100, 0, time.Second), Health: health}); got.Level != alerting.SeverityCritical {
		t.Errorf("8%% stalled = %+v, want critical", got)
	}
}

func TestValidateHealth(t *testing.T) {
	good := healthRule(alerting.ScopeService).Definition
	if err := alerting.ValidateHealth(good); err != nil {
		t.Fatalf("a valid rule was refused: %v", err)
	}

	cases := map[string]func(d *alerting.Definition){
		"no scope":          func(d *alerting.Definition) { d.Scope = "" },
		"no criteria":       func(d *alerting.Definition) { d.Critical, d.Warning = nil, nil },
		"bad match":         func(d *alerting.Definition) { d.Critical.Match = "some" },
		"unknown metric":    func(d *alerting.Definition) { d.Critical.Conditions[0].Metric = "cpu" },
		"share on a tier":   func(d *alerting.Definition) { d.Critical.Conditions[0].Metric = alerting.MetricSlowShare },
		"zero relative":     func(d *alerting.Definition) { d.Warning.Conditions[1].Threshold = 0 },
		"no conditions":     func(d *alerting.Definition) { d.Critical.Conditions = nil },
		"negative min call": func(d *alerting.Definition) { d.MinCalls = -1 },
	}
	for name, mutate := range cases {
		d := healthRule(alerting.ScopeService).Definition
		mutate(&d)
		if err := alerting.ValidateHealth(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRunner_HealthRuleFansOutAndUpgradesWarningToCritical(t *testing.T) {
	rule := healthRule(alerting.ScopeService)
	rule.Definition.Warning = &alerting.Criteria{Match: alerting.MatchAny, Conditions: []alerting.Condition{
		{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.02},
	}}
	h := newHarness(t, []alerting.Rule{rule}, nil)
	h.series.services = []model.ServiceSummary{
		{Name: "checkout", LastSeen: *h.clock, RED: red(100, 5, 0)},
		{Name: "cart", LastSeen: *h.clock, RED: red(100, 0, 0)},
	}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	warn := alerting.HealthFingerprint(7, "checkout", "", "", alerting.SeverityWarning)
	crit := alerting.HealthFingerprint(7, "checkout", "", "", alerting.SeverityCritical)
	if h.store.states[warn].Phase != alerting.PhaseFiring {
		t.Fatalf("checkout warning = %+v, want firing", h.store.states[warn])
	}
	// A healthy tier that never fired leaves no row behind.
	for _, state := range h.store.states {
		if state.Service == "cart" {
			t.Errorf("a quiet tier was stored: %+v", state)
		}
	}
	if messages := h.sender.all(); len(messages) != 1 {
		t.Fatalf("messages = %d, want the warning", len(messages))
	}

	// Now 20%: the warning resolves and the critical fires.
	h.series.services[0].RED = red(100, 20, 0)
	*h.clock = h.clock.Add(time.Minute)
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if h.store.states[warn].Phase != alerting.PhaseResolved || h.store.states[crit].Phase != alerting.PhaseFiring {
		t.Errorf("warning = %s, critical = %s; want resolved and firing",
			h.store.states[warn].Phase, h.store.states[crit].Phase)
	}
}

func TestRunner_HealthRuleResolvesASubjectThatLeftTheScope(t *testing.T) {
	rule := healthRule(alerting.ScopeService)
	h := newHarness(t, []alerting.Rule{rule}, nil)
	h.series.services = []model.ServiceSummary{{Name: "checkout", LastSeen: *h.clock, RED: red(100, 50, 0)}}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	crit := alerting.HealthFingerprint(7, "checkout", "", "", alerting.SeverityCritical)
	if h.store.states[crit].Phase != alerting.PhaseFiring {
		t.Fatalf("critical = %+v", h.store.states[crit])
	}

	h.series.services = nil
	*h.clock = h.clock.Add(time.Minute)
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if h.store.states[crit].Phase != alerting.PhaseResolved {
		t.Errorf("a vanished tier stayed %s", h.store.states[crit].Phase)
	}
}

type fakeTransactions struct {
	txs     []model.BusinessTransaction
	filters []model.TransactionFilter
}

func (f *fakeTransactions) Transactions(_ context.Context, filter model.TransactionFilter) ([]model.BusinessTransaction, error) {
	f.filters = append(f.filters, filter)
	return f.txs, nil
}

type fakeTransactionRules []model.TransactionRule

func (f fakeTransactionRules) TransactionRules(context.Context) ([]model.TransactionRule, error) {
	return f, nil
}

// An excluded transaction is out of the list, and a health rule over "every
// transaction" is a rule over the list: a health check nobody wants paged on
// is the reason the exclusion was written.
func TestRunner_HealthRuleSkipsExcludedTransactions(t *testing.T) {
	rule := healthRule(alerting.ScopeTransaction)
	txs := &fakeTransactions{}
	excluded := fakeTransactionRules{{Pattern: "GET /api/health"}}
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) {
		o.Transactions = txs
		o.TransactionRules = excluded
	})
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(txs.filters) == 0 {
		t.Fatal("transactions were never read")
	}
	for _, filter := range txs.filters {
		if len(filter.Exclude) != 1 || filter.Exclude[0].Pattern != "GET /api/health" {
			t.Errorf("read with exclusions %+v, want the detection rule", filter.Exclude)
		}
	}
}

func TestRunner_HealthRuleOverTransactions(t *testing.T) {
	rule := healthRule(alerting.ScopeTransaction)
	rule.Service = "gateway"
	txs := &fakeTransactions{txs: []model.BusinessTransaction{
		{Service: "gateway", Name: "POST /checkout", RED: red(100, 30, time.Second)},
		{Service: "gateway", Name: "GET /health", RED: red(100, 0, time.Millisecond)},
		{Service: "other", Name: "POST /x", RED: red(100, 90, time.Second)},
	}}
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) { o.Transactions = txs })

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	crit := alerting.HealthFingerprint(7, "gateway", "", "POST /checkout", alerting.SeverityCritical)
	if h.store.states[crit].Phase != alerting.PhaseFiring {
		t.Errorf("checkout = %+v, want critical firing", h.store.states[crit])
	}
	for _, state := range h.store.states {
		if state.Service == "other" {
			t.Errorf("a transaction outside the rule's service was judged: %+v", state)
		}
	}
	messages := h.sender.all()
	if len(messages) != 1 || !strings.Contains(messages[0].Title+messages[0].Body, "POST /checkout") {
		t.Errorf("messages = %+v", messages)
	}
}

type fakeBackends struct{ backends []model.Backend }

func (f *fakeBackends) Backends(context.Context, model.BackendFilter) ([]model.Backend, error) {
	return f.backends, nil
}

// A database is judged the way a classic APM judges one: by how it answers the
// services that call it. A messaging or HTTP backend is not a database.
func TestRunner_HealthRuleOverDatabases(t *testing.T) {
	rule := healthRule(alerting.ScopeDatabase)
	backends := &fakeBackends{backends: []model.Backend{
		{Name: "orders-db", ConnectionType: "db", RED: red(100, 20, 50*time.Millisecond), Callers: []string{"checkout"}},
		{Name: "cache", ConnectionType: "db", RED: red(100, 0, time.Millisecond), Callers: []string{"checkout"}},
		{Name: "events", ConnectionType: "messaging", RED: red(100, 90, time.Second), Callers: []string{"checkout"}},
	}}
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) { o.Backends = backends })
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	crit := alerting.HealthFingerprint(7, "orders-db", "", "", alerting.SeverityCritical)
	if h.store.states[crit].Phase != alerting.PhaseFiring {
		t.Errorf("orders-db = %+v, want critical firing", h.store.states[crit])
	}
	for _, state := range h.store.states {
		if state.Service == "events" {
			t.Errorf("a messaging backend was judged as a database: %+v", state)
		}
	}
}

func TestValidateHealth_DatabaseScope(t *testing.T) {
	rule := healthRule(alerting.ScopeDatabase)
	if err := alerting.ValidateHealth(rule.Definition); err != nil {
		t.Errorf("a database rule was refused: %v", err)
	}
	rule.Definition.Critical.Conditions[0].Metric = alerting.MetricSlowShare
	if err := alerting.ValidateHealth(rule.Definition); err == nil {
		t.Error("a database rule over a transaction-only metric was accepted")
	}
}
