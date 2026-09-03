package alerting_test

import (
	"testing"

	"github.com/helios-io/helios/internal/alerting"
)

func alertFor(rule alerting.Rule, service string) alerting.Alert {
	return alerting.Alert{
		Rule:  rule,
		State: alerting.State{Service: service, Environment: "production", Phase: alerting.PhaseFiring},
	}
}

func TestGroupingDefaultsToOneGroupPerRule(t *testing.T) {
	first := alerting.Rule{ID: 1, Name: "p99"}
	second := alerting.Rule{ID: 2, Name: "errors"}

	groups := alerting.GroupAlerts([]alerting.Alert{
		alertFor(first, "checkout"),
		alertFor(first, "cart"),
		alertFor(second, "checkout"),
	})

	if len(groups) != 2 {
		t.Fatalf("%d groups, want one per rule", len(groups))
	}
	if len(groups[0].Alerts) != 2 {
		t.Errorf("the first group has %d alerts, want both of its rule's", len(groups[0].Alerts))
	}
}

func TestGroupingByServiceBundlesTheRulesThatBrokeTogether(t *testing.T) {
	rule := alerting.Rule{ID: 1, Name: "p99", Definition: alerting.Definition{GroupBy: []string{"service"}}}
	other := alerting.Rule{ID: 2, Name: "errors", Definition: alerting.Definition{GroupBy: []string{"service"}}}

	groups := alerting.GroupAlerts([]alerting.Alert{
		alertFor(rule, "checkout"),
		alertFor(other, "checkout"),
		alertFor(rule, "cart"),
	})

	if len(groups) != 2 {
		t.Fatalf("%d groups, want one per service", len(groups))
	}
	if len(groups[0].Alerts) != 2 {
		t.Errorf("checkout's group has %d alerts, want the two rules that broke together", len(groups[0].Alerts))
	}
}

func TestGroupKeyDoesNotDependOnLabelOrder(t *testing.T) {
	first := alerting.Rule{ID: 1, Name: "a", Definition: alerting.Definition{GroupBy: []string{"service", "environment"}}}
	second := alerting.Rule{ID: 2, Name: "b", Definition: alerting.Definition{GroupBy: []string{"environment", "service"}}}

	groups := alerting.GroupAlerts([]alerting.Alert{alertFor(first, "checkout"), alertFor(second, "checkout")})
	if len(groups) != 1 {
		t.Fatalf("%d groups; the same labels in another order made a second group", len(groups))
	}
}

func TestGroupSeverityIsItsWorstMember(t *testing.T) {
	warning := alerting.Rule{ID: 1, Name: "a", Severity: alerting.SeverityWarning,
		Definition: alerting.Definition{GroupBy: []string{"service"}}}
	critical := alerting.Rule{ID: 2, Name: "b", Severity: alerting.SeverityCritical,
		Definition: alerting.Definition{GroupBy: []string{"service"}}}

	groups := alerting.GroupAlerts([]alerting.Alert{alertFor(warning, "checkout"), alertFor(critical, "checkout")})
	if got := groups[0].Severity(); got != alerting.SeverityCritical {
		t.Errorf("severity = %q, want critical: one critical in a group makes the group critical", got)
	}
	if title := groups[0].Title(); title == "" {
		t.Error("a group with no title is a message with no subject")
	}
}
