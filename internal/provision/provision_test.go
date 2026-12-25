package provision_test

import (
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/provision"
)

func TestDefaultsWatchesSilenceErrorsAndLatency(t *testing.T) {
	rules := provision.Defaults("checkout", "production").Rules
	if len(rules) != 3 {
		t.Fatalf("want three rules, got %d", len(rules))
	}

	byKind := map[alerting.Kind]alerting.Rule{}
	for _, rule := range rules {
		byKind[rule.Kind] = rule
		if !rule.Enabled {
			t.Errorf("rule %q is disabled, so nothing would be watched", rule.Name)
		}
		if rule.Service != "checkout" || rule.Environment != "production" {
			t.Errorf("rule %q watches %s/%s, want checkout/production",
				rule.Name, rule.Service, rule.Environment)
		}
	}

	heartbeat, ok := byKind[alerting.KindHeartbeat]
	if !ok {
		t.Fatal("no heartbeat rule: a service that stops sending would be silent")
	}
	if heartbeat.Definition.StaleAfterSeconds != 600 {
		t.Errorf("heartbeat patience = %ds, want 600", heartbeat.Definition.StaleAfterSeconds)
	}

	errors, ok := byKind[alerting.KindThreshold]
	if !ok {
		t.Fatal("no threshold rule: errors would go unwatched")
	}
	if errors.Definition.Metric != alerting.MetricErrorRate {
		t.Errorf("threshold rule watches %q, want error_rate", errors.Definition.Metric)
	}
	// The sample is a 0..1 fraction, so five percent is 0.05 and not 5.
	if errors.Definition.Threshold != 0.05 {
		t.Errorf("threshold = %v, want 0.05", errors.Definition.Threshold)
	}
	if errors.Definition.Comparator != alerting.Above {
		t.Errorf("comparator = %q, want >", errors.Definition.Comparator)
	}
	if errors.Severity != alerting.SeverityCritical {
		t.Errorf("severity = %q, want critical", errors.Severity)
	}
	if errors.For != 5*time.Minute {
		t.Errorf("for = %v, want 5m", errors.For)
	}

	latency, ok := byKind[alerting.KindBaselineDeviation]
	if !ok {
		t.Fatal("no baseline rule: a slowdown would need somebody to pick a threshold first")
	}
	if latency.Definition.Metric != alerting.MetricLatencyP99 {
		t.Errorf("baseline rule watches %q, want latency_p99", latency.Definition.Metric)
	}
	if latency.Definition.Sigma != 3 {
		t.Errorf("sigma = %v, want 3", latency.Definition.Sigma)
	}
}

// Every default is provisioned as automatic, which is what lets the console
// label it and what the partial unique index keys on.
func TestDefaultsAreMarkedAutomatic(t *testing.T) {
	plan := provision.Defaults("checkout", "production")
	for _, rule := range plan.Rules {
		if rule.Origin != alerting.OriginAutomatic {
			t.Errorf("rule %q has origin %q, want automatic", rule.Name, rule.Origin)
		}
	}
}

// A rule bound to no channel still fires and still shows in the console; it
// simply pages nobody. That is deliberate — a fresh instance has no channels.
func TestDefaultsBindNoChannels(t *testing.T) {
	for _, rule := range provision.Defaults("checkout", "production").Rules {
		if len(rule.ChannelIDs) != 0 || len(rule.EscalationChannelIDs) != 0 {
			t.Errorf("rule %q was bound to a channel nobody chose", rule.Name)
		}
	}
}

func TestDefaultsRefusesAnEmptyService(t *testing.T) {
	plan := provision.Defaults("", "production")
	if len(plan.Rules) != 0 {
		t.Fatal("a nameless service was given defaults")
	}
	if !plan.Empty() {
		t.Error("Empty() disagrees with a plan that has nothing in it")
	}
}

// "unknown_service" is what an SDK sends when nobody named the service —
// "unknown_service:java" from some — and what the receiver fills in for a
// resource with no name. It is the nameless case under another spelling.
func TestDefaultsRefusesTheSDKsPlaceholderName(t *testing.T) {
	for _, name := range []string{"unknown_service", "unknown_service:java", "unknown_service:node"} {
		if plan := provision.Defaults(name, "production"); !plan.Empty() {
			t.Errorf("%q was given defaults: it is an agent nobody named, not a service", name)
		}
	}
}

func TestDefaultsHoldTheirRecoveryAndRepeatWhatNobodyTook(t *testing.T) {
	for _, rule := range provision.Defaults("checkout", "production").Rules {
		if rule.ResolveAfter != 5*time.Minute {
			t.Errorf("%s: resolve after %v, want 5m so a flap is one alert", rule.Name, rule.ResolveAfter)
		}
		want := 24 * time.Hour
		if rule.Severity == alerting.SeverityCritical {
			want = 4 * time.Hour
		}
		if rule.RepeatEvery != want {
			t.Errorf("%s (%s): repeat every %v, want %v", rule.Name, rule.Severity, rule.RepeatEvery, want)
		}
	}
}
