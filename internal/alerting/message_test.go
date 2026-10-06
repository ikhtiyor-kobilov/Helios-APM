package alerting_test

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
)

func singleAlert(rule alerting.Rule, state alerting.State) alerting.Group {
	return alerting.Group{Alerts: []alerting.Alert{{Rule: rule, State: state}}}
}

func TestRenderPutsTheProblemBeforeTheNumbers(t *testing.T) {
	firing := time.Date(2026, 10, 6, 17, 13, 0, 0, time.UTC)
	rule := alerting.Rule{
		Name: "Error rate above 5%", Kind: alerting.KindThreshold, Severity: alerting.SeverityCritical,
		Definition: alerting.Definition{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.05},
	}
	state := alerting.State{
		Fingerprint: "abcd", Service: "webshop", Environment: "production", Operation: "GET /api/lesson",
		Value: 0.124, FiringSince: &firing, LastEvaluatedAt: firing.Add(7 * time.Minute),
	}

	message := alerting.Render(singleAlert(rule, state), alerting.NotifyFiring, "https://apm.example", nil, "")

	if message.Title != "🔴 CRITICAL · webshop" {
		t.Errorf("title = %q", message.Title)
	}
	if message.Headline != "Errors are up" {
		t.Errorf("headline = %q", message.Headline)
	}
	for _, want := range []string{
		"📊 Error rate: 12.4%",
		"🎯 Limit: must stay below 5.0%",
		"⏱ Ongoing for 7m · since 17:13 UTC",
		"🌍 production · GET /api/lesson",
		"Rule: Error rate above 5%",
	} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}
	if strings.Contains(message.Body, "Likely cause") {
		t.Errorf("an alert with no cause printed a cause line:\n%s", message.Body)
	}
}

func TestRenderResolvedSaysHowLongItLasted(t *testing.T) {
	firing := time.Date(2026, 10, 6, 17, 0, 0, 0, time.UTC)
	rule := alerting.Rule{
		Name: "No telemetry", Kind: alerting.KindHeartbeat, Severity: alerting.SeverityWarning,
		Definition: alerting.Definition{StaleAfterSeconds: 600},
	}
	state := alerting.State{
		Fingerprint: "abcd", Service: "webshop", Value: 3,
		FiringSince: &firing, Since: firing.Add(time.Hour + 5*time.Minute),
	}

	message := alerting.Render(singleAlert(rule, state), alerting.NotifyResolved, "", nil, "ignored on recovery")

	if message.Title != "✅ RESOLVED · webshop" || message.Headline != "Back to normal" {
		t.Errorf("title = %q, headline = %q", message.Title, message.Headline)
	}
	for _, want := range []string{"⏱ Lasted 1h5m", "at most 10m without data"} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}
	if strings.Contains(message.Body, "Likely cause") {
		t.Errorf("a recovery repeated the cause:\n%s", message.Body)
	}
	if len(message.Buttons) != 0 {
		t.Errorf("a recovery with no console URL carries buttons: %+v", message.Buttons)
	}
}
