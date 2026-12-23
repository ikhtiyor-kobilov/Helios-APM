package alerting

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
)

// The first step follows from what the telemetry recorded. Where it recorded
// nothing that decides one, the message says so and sends the reader to the
// console: a guess in a page is followed as if it were known.
func TestTheFirstStepFollowsFromTheEvidence(t *testing.T) {
	const console = "No exact cause was found. Open the console and check there."
	caller := &model.ErrorTransaction{Service: "web", Name: "POST /api/checkout"}
	own := func(change func(*model.ErrorClass)) Evidence {
		c := model.ErrorClass{Kind: "server", Operation: "POST /orders", Occurrences: 9}
		change(&c)
		return Evidence{Error: &c}
	}
	hop := func(entry int, change func(*model.ErrorClass)) Evidence {
		e := own(func(c *model.ErrorClass) { c.HTTPStatuses = []int{entry} })
		e.Hop = &model.ErrorClass{Kind: "client", Operation: "POST", Target: "payments:7000/charge", Occurrences: 9}
		change(e.Hop)
		return e
	}
	slow := func(c SlowCall) Evidence { return Evidence{Slow: &c} }

	for name, tc := range map[string]struct {
		e    Evidence
		want string
	}{
		"nothing recorded":                 {Evidence{}, console},
		"a 500 with no text, call or line": {own(func(c *model.ErrorClass) { c.HTTPStatuses = []int{500} }), console},
		"an exception of the application's own, with its line": {own(func(c *model.ErrorClass) {
			c.Type, c.Advice, c.Location = "MoonPhaseError", "unknown", "Moon.java:7 · rise"
		}), "Check the code at the line above."},
		"a line inside a library is nobody's to fix": {own(func(c *model.ErrorClass) {
			c.Type, c.Location, c.InLibrary = "MoonPhaseError", "node:net:2083", true
		}), console},
		"a kind of failure the text names": {own(func(c *model.ErrorClass) { c.Advice = "deadlock" }),
			"Open the database log, it names both statements that blocked each other."},
		"a refused request of a known caller": {own(func(c *model.ErrorClass) { c.HTTPStatuses, c.Transaction = []int{400, 422}, caller }),
			"Check the data web sends, orders refuses it."},
		"401 is about rights, not data": {own(func(c *model.ErrorClass) { c.HTTPStatuses, c.Transaction = []int{401}, caller }),
			"Check the token and rights web uses, orders denies it access."},
		"429 is about how often": {own(func(c *model.ErrorClass) { c.HTTPStatuses = []int{429} }),
			"orders refuses requests because there are too many: find who sends them and make them fewer."},
		"404 says what was asked for": {own(func(c *model.ErrorClass) {
			c.HTTPStatuses, c.Transaction, c.URL = []int{404}, caller, "/orders/999"
		}), "orders found nothing at `/orders/999`. Check where web got this address or ID."},
		"mixed refusals decide nothing": {own(func(c *model.ErrorClass) { c.HTTPStatuses = []int{401, 422} }), console},
		"the called service failed":     {hop(500, func(c *model.ErrorClass) { c.HTTPStatuses = []int{503} }), "Look at the logs of payments:7000."},
		// The endpoint's own 500 is not what the called service answered.
		"the called service answered 404": {hop(500, func(c *model.ErrorClass) { c.HTTPStatuses, c.URL = []int{404}, "http://payments:7000/charge" }),
			"payments:7000 found nothing at `/charge`. Check where orders got this address or ID."},
		"the called service never answered": {hop(500, func(c *model.ErrorClass) { c.Advice = "timeout" }), "Check why payments:7000 did not answer in time."},
		"nothing says how the call failed":  {hop(500, func(*model.ErrorClass) {}), console},
		"a failure further down": {own(func(c *model.ErrorClass) {
			c.CausedBy = &model.ErrorCause{Service: "stock", Type: "PSQLException",
				SampleMessage: "Connection to shop-db:5432 refused. Check that the hostname and port are correct and that the postmaster is accepting TCP/IP connections."}
		}), "Check that what stock connects to is running and reachable."},
		"a failure further down of no known kind": {own(func(c *model.ErrorClass) {
			c.CausedBy = &model.ErrorCause{Service: "stock", Message: "shelf fell"}
		}), "Look at the logs of stock."},
		"the same query many times": {slow(SlowCall{To: "db", DBSystem: "postgresql", Statement: "SELECT 1", PerRequest: 61}),
			"Join these queries into one (JOIN or IN)."},
		"a write is not joined": {slow(SlowCall{To: "db", DBSystem: "postgresql", Statement: "insert into a values (?)", PerRequest: 61}),
			"Send these writes in one batch."},
		"one slow statement": {slow(SlowCall{To: "db", DBSystem: "postgresql", Statement: "SELECT 1", P95: time.Second}),
			"Run EXPLAIN on this SQL, it shows how the database runs it."},
		"a call that waited 90 seconds": {slow(SlowCall{To: "partner", P95: 90 * time.Second}),
			"Give this call a shorter timeout and check why partner is slow."},
		"a call of one second": {slow(SlowCall{To: "partner", P95: time.Second}), "Check why partner is slow."},
		"only a deploy is known": {Evidence{Change: &model.ChangeEvent{Service: "orders", Version: "2"}},
			"Compare before and after this change in the console, and roll it back if that confirms it."},
		"a proven failure beats a deploy": {func() Evidence {
			e := own(func(c *model.ErrorClass) { c.Advice = "deadlock" })
			e.Change = &model.ChangeEvent{Service: "orders", Version: "2"}
			return e
		}(), "Open the database log, it names both statements that blocked each other."},
	} {
		alert := Alert{Rule: Rule{Kind: KindThreshold, Definition: Definition{Metric: MetricErrorRate, Comparator: Above}},
			State: State{Service: "orders"}, Evidence: tc.e}
		if got := (say{i18n.EN}).firstStep(alert); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}

// Every kind of failure the playbook can name has its step, in every language.
func TestEveryAdviceIsWrittenInEveryLanguage(t *testing.T) {
	for id, key := range adviceSteps {
		for _, lang := range []i18n.Locale{i18n.EN, i18n.UZ, i18n.RU} {
			for _, k := range []string{key, key + ".target"} {
				if strings.HasSuffix(k, ".target") && key != "notify.step.timeout" {
					continue
				}
				got := i18n.Text(lang, k, "service", "S", "target", "T")
				if got == k || strings.Contains(got, "{") {
					t.Errorf("%s %s = %q", id, lang, got)
				}
			}
		}
	}
}

// Two services that got worse together prove nothing about each other.
func TestAMessageNeverNamesACoincidenceAsTheCause(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	change := &model.ChangeEvent{Service: "orders", Version: "1.4.2", OccurredAt: at.Add(-3 * time.Minute)}
	alert := Alert{Rule: Rule{Kind: KindThreshold, Definition: Definition{Metric: MetricLatencyP99, Comparator: Above, Threshold: 1}},
		State: State{Service: "orders", Value: 2}, Evidence: Evidence{Metric: MetricLatencyP99, Change: change, ChangeGap: 3 * time.Minute}}
	got := strings.Join(say{i18n.EN}.evidence(alert), "\n")
	if got != "It started 3m after this change: orders@1.4.2." {
		t.Errorf("a change is said as what was seen, not as the cause: %q", got)
	}
	for _, lang := range []i18n.Locale{i18n.EN, i18n.UZ, i18n.RU} {
		for _, word := range []string{"ikely", "htimol", "ероятн", "озможн", "may be"} {
			for _, key := range []string{"notify.cause.change", "notify.step.change", "notify.step.statement", "notify.slow.repeated", "notify.step.console"} {
				if text := i18n.Text(lang, key); strings.Contains(text, word) {
					t.Errorf("%s %s guesses: %q", key, lang, text)
				}
			}
		}
	}
}
