package alerting_test

import (
	"context"
	"testing"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

func TestPolicyMatchesOnEveryFieldItNames(t *testing.T) {
	alert := alerting.Alert{
		Rule:  alerting.Rule{Kind: alerting.KindThreshold, Severity: alerting.SeverityCritical},
		State: alerting.State{Service: "checkout", Environment: "production"},
	}
	cases := map[string]struct {
		policy alerting.Policy
		want   bool
	}{
		"empty matches everything":  {alerting.Policy{Enabled: true}, true},
		"disabled matches nothing":  {alerting.Policy{}, false},
		"severity in the list":      {alerting.Policy{Enabled: true, Severities: []alerting.Severity{"critical"}}, true},
		"severity not in the list":  {alerting.Policy{Enabled: true, Severities: []alerting.Severity{"warning"}}, false},
		"service glob":              {alerting.Policy{Enabled: true, Services: []string{"check*"}}, true},
		"other service":             {alerting.Policy{Enabled: true, Services: []string{"payments"}}, false},
		"environment":               {alerting.Policy{Enabled: true, Environments: []string{"staging"}}, false},
		"kind":                      {alerting.Policy{Enabled: true, Kinds: []alerting.Kind{"threshold", "log_match"}}, true},
		"all fields, all satisfied": {alerting.Policy{Enabled: true, Severities: []alerting.Severity{"critical"}, Services: []string{"checkout"}, Environments: []string{"production"}, Kinds: []alerting.Kind{"threshold"}}, true},
	}
	for name, c := range cases {
		if got := c.policy.Matches(alert); got != c.want {
			t.Errorf("%s: Matches = %v, want %v", name, got, c.want)
		}
	}
}

type fakePolicies struct{ policies []alerting.Policy }

func (f *fakePolicies) EnabledPolicies(context.Context) ([]alerting.Policy, error) {
	return f.policies, nil
}

func TestRunnerRoutesThroughAPolicyARuleWithNoChannel(t *testing.T) {
	rule := latencyRule()
	rule.ChannelIDs = nil
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) {
		o.Policies = &fakePolicies{policies: []alerting.Policy{{
			Name: "critical to ops", Enabled: true, Severities: []alerting.Severity{"critical"}, ChannelIDs: []int64{1},
		}}}
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900_000_000, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 1 {
		t.Fatalf("%d messages, want the policy's channel to deliver one", got)
	}
}

func TestRunnerSendsOnceWhenARuleAndAPolicyNameTheSameChannel(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Policies = &fakePolicies{policies: []alerting.Policy{{Name: "all", Enabled: true, ChannelIDs: []int64{1, 2}}}}
	})
	h.channels.channels = append(h.channels.channels, notify.Channel{ID: 2, Name: "pager", Kind: "telegram", Enabled: true})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900_000_000, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 2 {
		t.Fatalf("%d messages, want one per distinct channel (1 from both, 2 from the policy)", got)
	}
}
