package alerting_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
)

func TestSilenceMatchesOnEveryFieldItNames(t *testing.T) {
	state := alerting.State{Service: "checkout", Environment: "production", Operation: "POST /pay"}
	rule := alerting.Rule{ID: 7, Severity: alerting.SeverityCritical}

	cases := []struct {
		name    string
		silence alerting.Silence
		want    bool
	}{
		{"empty matches everything", alerting.Silence{}, true},
		{"service", alerting.Silence{Service: "checkout"}, true},
		{"another service", alerting.Silence{Service: "cart"}, false},
		{"case-insensitive", alerting.Silence{Service: "Checkout"}, true},
		{"rule", alerting.Silence{RuleID: 7}, true},
		{"another rule", alerting.Silence{RuleID: 8}, false},
		{"severity", alerting.Silence{Severity: alerting.SeverityCritical}, true},
		{"another severity", alerting.Silence{Severity: alerting.SeverityInfo}, false},
		{"operation", alerting.Silence{Operation: "POST /pay"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.silence.Matches(state, rule); got != tc.want {
				t.Errorf("Matches() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSilenceWindow(t *testing.T) {
	silence := alerting.Silence{StartsAt: at(0), EndsAt: at(60)}

	if silence.Active(at(-1)) {
		t.Error("active before it starts")
	}
	if !silence.Active(at(30)) {
		t.Error("not active inside its window")
	}
	if silence.Active(at(60)) {
		t.Error("still active at its end: a silence that outlives its expiry is how an outage goes unnoticed")
	}
}

func TestWeeklyMaintenanceWindow(t *testing.T) {
	// 2026-09-03 is a Thursday.
	silence := alerting.Silence{
		Recurrence: alerting.RecurrenceWeekly,
		Weekdays:   []time.Weekday{time.Thursday},
		DailyStart: "02:00",
		DailyEnd:   "03:30",
	}

	thursday := func(hour, minute int) time.Time {
		return time.Date(2026, 9, 3, hour, minute, 0, 0, time.UTC)
	}
	if !silence.Active(thursday(2, 30)) {
		t.Error("not active inside the maintenance window")
	}
	if silence.Active(thursday(4, 0)) {
		t.Error("active after the window closed")
	}
	// Friday, same hour.
	if silence.Active(thursday(2, 30).Add(24 * time.Hour)) {
		t.Error("active on a day it does not cover")
	}
}

func TestWeeklyWindowCrossingMidnight(t *testing.T) {
	silence := alerting.Silence{
		Recurrence: alerting.RecurrenceWeekly,
		DailyStart: "23:00",
		DailyEnd:   "01:00",
	}
	night := time.Date(2026, 9, 3, 23, 30, 0, 0, time.UTC)
	if !silence.Active(night) {
		t.Error("not active before midnight in a window that crosses it")
	}
	if !silence.Active(night.Add(60 * time.Minute)) {
		t.Error("not active after midnight in a window that crosses it")
	}
	// The end is exclusive, like every other window here.
	if silence.Active(night.Add(90 * time.Minute)) {
		t.Error("still active at 01:00, the moment the window closes")
	}
	if silence.Active(night.Add(4 * time.Hour)) {
		t.Error("active outside the window")
	}
}

func TestAnUnreadableRecurrenceSilencesNothing(t *testing.T) {
	silence := alerting.Silence{Recurrence: alerting.RecurrenceWeekly, DailyStart: "half two", DailyEnd: ""}
	if silence.Active(at(0)) {
		t.Error("a window nobody can parse must fail open: an unnoticed silence is worse than an extra page")
	}
}

func TestFirstSilencingReturnsTheReasonToShow(t *testing.T) {
	state := alerting.State{Service: "checkout"}
	rule := alerting.Rule{ID: 1, Severity: alerting.SeverityWarning}
	silences := []alerting.Silence{
		{ID: 1, Service: "cart", Reason: "not this one", StartsAt: at(0), EndsAt: at(60)},
		{ID: 2, Service: "checkout", Reason: "migrating the database", StartsAt: at(0), EndsAt: at(60)},
	}

	silence, ok := alerting.FirstSilencing(silences, state, rule, at(10))
	if !ok || silence.ID != 2 {
		t.Fatalf("silence = %+v ok = %v, want the checkout one", silence, ok)
	}
	if silence.Reason == "" {
		t.Error("the notification says why it was suppressed, so the reason has to come back with it")
	}
}

func TestWeeklyWindowReadsInItsOwnZone(t *testing.T) {
	// 02:00–03:00 in Tashkent (UTC+5) is 21:00–22:00 UTC the day before.
	window := alerting.Silence{Recurrence: alerting.RecurrenceWeekly, DailyStart: "02:00", DailyEnd: "03:00", TimeZone: "Asia/Tashkent"}
	if !window.Active(time.Date(2026, 12, 20, 21, 30, 0, 0, time.UTC)) {
		t.Error("21:30 UTC is 02:30 in Tashkent, inside the window")
	}
	if window.Active(time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC)) {
		t.Error("02:30 UTC is 07:30 in Tashkent, outside the window")
	}
}

func TestInMaintenanceOnlyCountsMaintenanceWindows(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	quiet := alerting.Silence{Service: "orders", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour)}
	state := alerting.State{Service: "orders"}
	if alerting.InMaintenance([]alerting.Silence{quiet}, state, alerting.Rule{}, now) {
		t.Error("a plain silence keeps quiet; it does not stop the rule")
	}
	quiet.Maintenance = true
	if !alerting.InMaintenance([]alerting.Silence{quiet}, state, alerting.Rule{}, now) {
		t.Error("a maintenance window over orders should hold its rules")
	}
	if alerting.InMaintenance([]alerting.Silence{quiet}, alerting.State{Service: "payments"}, alerting.Rule{}, now) {
		t.Error("the window covers orders only")
	}
}
