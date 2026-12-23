package alerting_test

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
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

	message := alerting.Render(singleAlert(rule, state), alerting.NotifyFiring,
		alerting.RenderOptions{ConsoleURL: "https://apm.example"})

	if message.Title != "🔴 CRITICAL · webshop" {
		t.Errorf("title = %q", message.Title)
	}
	if message.Headline != "Errors are up" {
		t.Errorf("headline = %q", message.Headline)
	}
	for _, want := range []string{
		"📊 Failed requests: 12% (limit 5.0%)",
		"🌍 production · GET /api/lesson · for 7m",
		"Rule: Error rate above 5%",
	} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}
	if strings.Contains(message.Body, "🔎") {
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

	group := singleAlert(rule, state)
	group.Alerts[0].Evidence.Cause = &model.RCACause{Change: &model.ChangeEvent{Service: "webshop", Version: "2"}}
	message := alerting.Render(group, alerting.NotifyResolved, alerting.RenderOptions{})

	if message.Title != "✅ RESOLVED · webshop" || message.Headline != "Back to normal" {
		t.Errorf("title = %q, headline = %q", message.Title, message.Headline)
	}
	for _, want := range []string{"⏱ Lasted 1h5m", "Data is arriving again"} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}
	if strings.Contains(message.Body, "🔎") {
		t.Errorf("a recovery repeated the cause:\n%s", message.Body)
	}
	if len(message.Buttons) != 0 {
		t.Errorf("a recovery with no console URL carries buttons: %+v", message.Buttons)
	}
}

func TestRenderSpeaksTheInstancesLanguage(t *testing.T) {
	firing := time.Date(2026, 10, 6, 17, 13, 0, 0, time.UTC)
	rule := alerting.Rule{
		Name: "checkout p99", Kind: alerting.KindBaselineDeviation, Severity: alerting.SeverityWarning,
		Definition: alerting.Definition{Metric: alerting.MetricLatencyP99, Comparator: alerting.Above},
	}
	state := alerting.State{
		Fingerprint: "abcd", Service: "checkout", Operation: "POST /pay",
		Summary:       "p99 latency is 1.2 s, usually 300 ms at this time (4.1σ)",
		SummaryPhrase: model.Say("alert.baseline", "metric", "@alert.metric.latency_p99", "value_ns", 1.2e9, "expected_ns", 300e6, "sigma", 4.1),
		FiringSince:   &firing, LastEvaluatedAt: firing.Add(65 * time.Minute),
	}
	group := singleAlert(rule, state)
	group.Alerts[0].Evidence.Cause = &model.RCACause{Service: "payments", Kind: model.CauseService,
		MetricLabel: model.MetricKind(alerting.MetricLatencyP99), Evidence: model.RCAEvidence{Before: 151e6, After: 546e6}}

	message := alerting.Render(group, alerting.NotifyFiring, alerting.RenderOptions{
		ConsoleURL: "https://apm.example", OnCall: []string{"Ikhtiyor"}, Language: i18n.UZ,
	})

	if message.Title != "⚠️ OGOHLANTIRISH · checkout" {
		t.Errorf("title = %q", message.Title)
	}
	if message.Headline != "Odatdagidan sekin" {
		t.Errorf("headline = %q", message.Headline)
	}
	for _, want := range []string{
		"📊 Eng sekin 1% soʻrov: 1,2 s, odatda 300 ms",
		"🌍 POST /pay · 1 soat 5 daqiqadan beri",
		"🔎 Ehtimoliy sabab: payments ham sekinlashdi, 151 ms → 546 ms",
		"👤 Navbatchi: Ikhtiyor",
		"Qoida: checkout p99",
	} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}
	labels := make([]string, 0, len(message.Buttons))
	for _, b := range message.Buttons {
		labels = append(labels, b.Label)
	}
	if got := strings.Join(labels, ", "); got != "Men koʻryapman, 1 soat ovozsiz, Boshqaruv paneli, Ochish" {
		t.Errorf("buttons = %s", got)
	}
}

func TestRenderCountsAlertsInTheLanguagesOwnPlural(t *testing.T) {
	rule := alerting.Rule{Name: "errors", Kind: alerting.KindThreshold, Severity: alerting.SeverityWarning}
	group := alerting.Group{}
	for _, service := range []string{"a", "b", "c", "d", "e"} {
		group.Alerts = append(group.Alerts, alerting.Alert{Rule: rule, State: alerting.State{Service: service, Summary: "x"}})
	}
	for locale, want := range map[i18n.Locale]string{
		i18n.EN: "5 alerts", i18n.RU: "5 алертов", i18n.UZ: "5 ta ogohlantirish",
	} {
		if got := alerting.Render(group, alerting.NotifyFiring, alerting.RenderOptions{Language: locale}).Headline; got != want {
			t.Errorf("%s headline = %q, want %q", locale, got, want)
		}
	}
}

func TestRenderNamesTheMostFrequentError(t *testing.T) {
	firing := time.Date(2026, 12, 11, 13, 20, 0, 0, time.UTC)
	rule := alerting.Rule{
		Name: "Error rate above 5%", Kind: alerting.KindThreshold, Severity: alerting.SeverityCritical,
		Definition: alerting.Definition{Metric: alerting.MetricErrorRate, Comparator: alerting.Above, Threshold: 0.05},
	}
	state := alerting.State{Fingerprint: "abcd", Service: "fulfilment", Value: 0.846, FiringSince: &firing, LastEvaluatedAt: firing}
	group := singleAlert(rule, state)
	group.Alerts[0].Evidence = alerting.Evidence{Metric: alerting.MetricErrorRate, Calls: 50, Error: &model.ErrorClass{
		Operation: "POST /ship", Type: "IllegalStateException", Message: "carrier down",
		Occurrences: 42, Location: "ShipService.java:88 · ship",
	}}

	message := alerting.Render(group, alerting.NotifyFiring, alerting.RenderOptions{})
	for _, want := range []string{
		"📊 Failed requests: 85%, 42 of 50 (limit 5.0%)",
		"❌ `POST /ship` → IllegalStateException (42 times)",
		"💬 IllegalStateException: carrier down",
		"📍 `ShipService.java:88 · ship`",
	} {
		if !strings.Contains(message.Body, want) {
			t.Errorf("body is missing %q:\n%s", want, message.Body)
		}
	}

	// A resolved alert is over: the error that caused it is history.
	if resolved := alerting.Render(group, alerting.NotifyResolved, alerting.RenderOptions{}); strings.Contains(resolved.Body, "❌") {
		t.Errorf("a resolution named the error:\n%s", resolved.Body)
	}
}

func TestRenderReminderSaysItIsStillFiringAndUntaken(t *testing.T) {
	firing := time.Date(2026, 10, 6, 13, 0, 0, 0, time.UTC)
	rule := alerting.Rule{
		Name: "No telemetry", Kind: alerting.KindHeartbeat, Severity: alerting.SeverityWarning,
		Definition: alerting.Definition{StaleAfterSeconds: 600},
	}
	state := alerting.State{
		Fingerprint: "abcd", Service: "webshop", Value: 4 * 3600,
		FiringSince: &firing, LastEvaluatedAt: firing.Add(4 * time.Hour),
	}

	message := alerting.Render(singleAlert(rule, state), alerting.NotifyReminder, alerting.RenderOptions{})

	if message.Title != "⚠️ WARNING · STILL FIRING · webshop" {
		t.Errorf("title = %q", message.Title)
	}
	if !strings.Contains(message.Body, "Nobody has taken this yet.") {
		t.Errorf("a reminder must say why it came again:\n%s", message.Body)
	}
	if len(message.Buttons) == 0 {
		t.Error("a reminder is for somebody to take it: it needs the acknowledge button")
	}
}
