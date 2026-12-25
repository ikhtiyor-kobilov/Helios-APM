package alerting

import (
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/i18n"
	"github.com/sirius-io/sirius/internal/model"
)

func failing(kind, operation, target string, n uint64, statuses ...int) model.ErrorClass {
	return model.ErrorClass{Kind: kind, Operation: operation, Target: target, Occurrences: n, HTTPStatuses: statuses,
		Transaction: &model.ErrorTransaction{Service: "storefront", Name: "POST /api/checkout"}}
}

func TestPickErrorsNamesTheEndpointAndTheCallBehindIt(t *testing.T) {
	other := failing("server", "GET /health", "", 5, 503)
	other.Transaction = &model.ErrorTransaction{Service: "storefront", Name: "GET /health"}
	// Retried three times, so the client span outnumbers the endpoint's own.
	entry, hop := pickErrors([]model.ErrorClass{other,
		failing("client", "POST", "orders:8410/internal/checkout", 30, 422),
		failing("server", "POST /api/checkout", "", 10, 422)})
	if entry == nil || entry.Operation != "POST /api/checkout" {
		t.Fatalf("entry = %+v, want the service's own endpoint", entry)
	}
	if hop == nil || hop.Target != "orders:8410/internal/checkout" {
		t.Fatalf("hop = %+v, want the outgoing call of the same request", hop)
	}

	if entry, hop := pickErrors([]model.ErrorClass{other}); entry == nil || hop != nil {
		t.Errorf("entry = %+v, hop = %+v; a failure with no outgoing call has no hop", entry, hop)
	}
	// One failed call does not explain ten failed requests.
	if _, hop := pickErrors([]model.ErrorClass{failing("server", "POST /api/checkout", "", 10, 500),
		failing("client", "POST", "orders:8410", 1, 503)}); hop != nil {
		t.Errorf("hop = %+v, blamed for far more failures than it had", hop)
	}
	if entry, hop := pickErrors(nil); entry != nil || hop != nil {
		t.Error("no failures named one")
	}
}

func shift(statement string, calls, traces uint64, p95, usual time.Duration) model.StatementShift {
	return model.StatementShift{Service: "orders", Dependency: "shop-db", DBSystem: "postgresql", Statement: statement,
		Calls: calls, Traces: traces, P95NS: uint64(p95),
		BaselineCalls: calls, BaselineTraces: traces, BaselineP95NS: uint64(usual)}
}

func TestPickSlowNamesWhatARequestWaitsOnLongest(t *testing.T) {
	dep := func(name, kind string, p95 time.Duration) model.Dependency {
		return model.Dependency{Service: name, ConnectionType: kind, RED: model.RED{Calls: 100, Latency: model.Quantiles{P95: uint64(p95)}}}
	}
	for name, tc := range map[string]struct {
		shifts []model.StatementShift
		deps   []model.Dependency
		floor  time.Duration
		check  func(*SlowCall) bool
	}{
		"a query that got slower says what it was": {
			shifts: []model.StatementShift{shift("select a", 100, 100, time.Second, 50*time.Millisecond), shift("select b", 100, 100, 20*time.Millisecond, 20*time.Millisecond)},
			check:  func(c *SlowCall) bool { return c != nil && c.Statement == "select a" && c.Usual == 50*time.Millisecond },
		},
		"a loop of quick queries beats one slower query": {
			shifts: []model.StatementShift{shift("select loop", 5000, 100, 16*time.Millisecond, 16*time.Millisecond), shift("select once", 100, 100, 300*time.Millisecond, 300*time.Millisecond)},
			check:  func(c *SlowCall) bool { return c != nil && c.Statement == "select loop" && c.PerRequest == 50 },
		},
		"a slow service is named when no query is": {
			shifts: []model.StatementShift{shift("select a", 100, 100, 20*time.Millisecond, 20*time.Millisecond)},
			deps:   []model.Dependency{dep("partner", "http", 90*time.Second), dep("shop-db", "db", 100*time.Second), dep("queue", "messaging", 200*time.Second)},
			check:  func(c *SlowCall) bool { return c != nil && c.To == "partner" && c.Statement == "" },
		},
		"nothing near the measured latency is not blamed": {
			shifts: []model.StatementShift{shift("select a", 100, 100, 20*time.Millisecond, 20*time.Millisecond)},
			floor:  time.Second,
			check:  func(c *SlowCall) bool { return c == nil },
		},
	} {
		if got := pickSlow("orders", tc.shifts, tc.deps, tc.floor); !tc.check(got) {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestPrecedingChangeIsOneThatCameBeforeTheTrouble(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	cause := func(score float64, before time.Duration) model.RCACause {
		return model.RCACause{Service: "orders", Score: score, Change: &model.ChangeEvent{OccurredAt: at.Add(-before)}}
	}
	for name, tc := range map[string]struct {
		cause     model.RCACause
		direction int
		want      bool
	}{
		"a deploy just before":       {cause(0.8, time.Minute), 1, true},
		"a deploy after the trouble": {cause(0.8, -time.Minute), 1, false},
		"a weak lead":                {cause(0.3, time.Minute), 1, false},
		"the symptom got better":     {cause(0.8, time.Minute), -1, false},
		"another service got worse":  {model.RCACause{Service: "db", Score: 0.9, Evidence: model.RCAEvidence{Delta: 1}}, 1, false},
	} {
		change, gap := precedingChange(model.RCAResult{
			ChangePoint: &model.ChangePoint{Direction: tc.direction, Timestamp: at}, Causes: []model.RCACause{tc.cause}})
		if got := change != nil; got != tc.want || (got && gap != time.Minute) {
			t.Errorf("%s: change = %v after %v, want %v", name, got, gap, tc.want)
		}
	}
}

func TestShortStatementDropsTheColumnList(t *testing.T) {
	got := shortStatement("select p.id,p.code,p.name,p.price,p.stock,\n p.created_at from products p\n where p.id=?")
	if got != "select … from products p where p.id=?" {
		t.Errorf("got %q", got)
	}
	if got := shortStatement("SELECT count(*) FROM orders WHERE user_id = ?"); got != "SELECT count(*) FROM orders WHERE user_id = ?" {
		t.Errorf("a short column list was dropped: %q", got)
	}
	if got := shortStatement("SELECT p.name, (select max(x) from y) AS m, sum(oi.qty * oi.price) AS revenue FROM order_items oi"); got != "SELECT … FROM order_items oi" {
		t.Errorf("a subquery's FROM was taken for the query's own: %q", got)
	}
	if got := []rune(shortStatement(strings.Repeat("ў`", 300))); len(got) != 140 || strings.Contains(string(got), "`") {
		t.Errorf("%d characters, or a backtick left in", len(got))
	}
}

// What the user asked an alert to say: which endpoint, its status, who calls
// whom, the error, the cause and the first step, each once and short.
func TestAnErrorAlertAnswersEveryQuestionOnce(t *testing.T) {
	entry := failing("server", "POST /api/checkout", "", 9, 503)
	entry.SampleTrace = model.TraceID{1}
	entry.CausedBy = &model.ErrorCause{Service: "orders", Plain: model.Say("say.failure.refused", "target", "shop-db:5432"), Share: 1}
	hop := failing("client", "POST", "orders:8410", 9, 503)
	hop.URL = "http://orders:8410/internal/checkout"
	since := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	alert := Alert{
		Rule: Rule{Name: "Error rate above 5%", Origin: OriginAutomatic, Kind: KindThreshold, Severity: SeverityCritical,
			Definition: Definition{Metric: MetricErrorRate, Comparator: Above, Threshold: 0.05}},
		State:    State{Fingerprint: "ab", Service: "storefront", Environment: "prod", Value: 0.09, FiringSince: &since, LastEvaluatedAt: since},
		Evidence: Evidence{Metric: MetricErrorRate, Calls: 100, Error: &entry, Hop: &hop},
	}
	m := Render(Group{Alerts: []Alert{alert}}, NotifyFiring, RenderOptions{Language: i18n.UZ, ConsoleURL: "https://apm.example/"})

	want := strings.Join([]string{
		"Kritik",
		"",
		"100 ta soʻrovdan 9 tasi xato bilan tugadi (9%).",
		"Chegara: 5%",
		"",
		"> Eng koʻp xato: `POST /api/checkout`, 9 marta",
		"> Status kodi: 503, xizmat vaqtincha ishlamayapti",
		"> Xato bergan chaqiruv: storefront → orders:8410 `/internal/checkout`, status kodi 503",
		"> Sabab (orders): shop-db:5432 ulanishni qabul qilmadi: bu portda hech qanday dastur ishlamayotgan edi.",
		"",
		"orders ulanadigan manzil ishlayaptimi va unga ulanib boʻladimi, tekshiring.",
		"",
		"Muhit: prod",
	}, "\n")
	if m.Body != want {
		t.Errorf("body:\n%s\nwant:\n%s", m.Body, want)
	}
	links := map[string]string{}
	for _, b := range m.Buttons {
		links[b.Label] = b.Data
	}
	if links["Trace"] != "https://apm.example/traces/"+entry.SampleTrace.String() {
		t.Errorf("trace link = %q", links["Trace"])
	}
	if got := links["Boshqaruv paneli"]; !strings.HasPrefix(got, "https://apm.example/services/storefront?env=prod&from=2026-12-23T08%3A30") {
		t.Errorf("service link = %q, want it to open on the alert's own time", got)
	}
}

func TestAGroupSaysTheProblemOnceAndStaysShort(t *testing.T) {
	group := Group{}
	for i := range 12 {
		group.Alerts = append(group.Alerts, Alert{
			Rule:  Rule{Name: "slow", Kind: KindThreshold, Severity: SeverityWarning, Definition: Definition{Metric: MetricLatencyP99, Threshold: 1e9}},
			State: State{Service: string(rune('a' + i)), Value: 2e9},
		})
	}
	m := Render(group, NotifyFiring, RenderOptions{})
	if m.Title != "⚠️ a, b, c +9: requests are slow" {
		t.Errorf("title = %q", m.Title)
	}
	if !strings.Contains(m.Body, "• a: response time (p99) 2 s, limit 1 s\n") {
		t.Errorf("each member says its number:\n%s", m.Body)
	}
	if !strings.Contains(m.Body, "and 4 more") || strings.Contains(m.Body, "• j") {
		t.Errorf("a long group must be cut:\n%s", m.Body)
	}
}

func TestAHealthRuleSaysItsSentenceInTheReadersLanguage(t *testing.T) {
	rule := Rule{Kind: KindHealth, Definition: Definition{Scope: ScopeService, Critical: &Criteria{Match: MatchAll, Conditions: []Condition{
		{Metric: MetricErrorRate, Comparator: Above, Threshold: 0.1}, {Metric: MetricRate, Comparator: Above, Threshold: 1}}}}}
	verdict := rule.EvaluateHealth(Subject{Now: model.RED{Calls: 100, ErrorRate: 0.2, CallsPerSec: 5}})
	if verdict.Metric != MetricErrorRate {
		t.Errorf("metric = %q", verdict.Metric)
	}
	alert := Alert{Rule: rule, State: State{Summary: verdict.Summary, SummaryPhrase: verdict.Phrase}}
	got := strings.Join(say{i18n.UZ}.measure(alert), "\n")
	want := "Soʻrovlarning 20% qismi xato bilan tugadi.\nChegara: 10%\nHozir daqiqasiga 300 ta soʻrov kelyapti.\nChegara: daqiqasiga 60 ta"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if title := (say{i18n.UZ}).title(Group{Alerts: []Alert{alert}}, false); title != "Xatolar koʻpaydi" {
		t.Errorf("title = %q, want what is wrong, not that health is bad", title)
	}
}

// Two numbers a reader compares are in one unit, and which way the limit works
// is said: "1.85/s, usually 44/min" and "2/s (limit 50/s)" answered neither.
func TestNumbersInAMessageCanBeCompared(t *testing.T) {
	s := say{i18n.UZ}
	if a, b := s.rates(1.85, 44.0/60); a != "daqiqasiga 111 ta" || b != "daqiqasiga 44 ta" {
		t.Errorf("rates = %q, %q", a, b)
	}
	if a, b := s.rates(0, 50); a != "sekundiga 0 ta" || b != "sekundiga 50 ta" {
		t.Errorf("rates = %q, %q", a, b)
	}
	floor := Alert{Rule: Rule{Kind: KindThreshold, Definition: Definition{Metric: MetricRate, Comparator: Below, Threshold: 50}}, State: State{Value: 2}}
	if got := strings.Join(s.measure(floor), " "); got != "Hozir sekundiga 2 ta soʻrov kelyapti. Kamida sekundiga 50 ta boʻlishi kerak." {
		t.Errorf("floor = %q", got)
	}
	for ns, want := range map[float64]string{4.83e9: "4,8 s", 91.1e6: "91 ms", 546e6: "546 ms", 90e9: "1 daqiqa 30 soniya"} {
		if got := s.time(brief(ns)); got != want {
			t.Errorf("brief(%v) = %q, want %q", ns, got, want)
		}
	}
	if a, b := s.rates(49.7, 50); a == b {
		t.Errorf("%q under a limit of %q reads as equal", a, b)
	}
	tenth := 0.1
	if value, against := s.said(reading{metric: MetricErrorRate, value: 0.104, limit: &tenth}); value != "10,4%" || against != "10%" {
		t.Errorf("%q over a limit of %q", value, against)
	}
	limit := 1e9
	if value, against := s.said(reading{metric: MetricLatencyP99, value: 1.04e9, limit: &limit}); value == against {
		t.Errorf("%q over a limit of %q reads as equal", value, against)
	}
}
