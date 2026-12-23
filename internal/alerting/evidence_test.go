package alerting

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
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

func TestLeadingCauseOnlyBlamesWhatCameFirstAndGotWorse(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	result := func(c model.RCACause) model.RCAResult {
		return model.RCAResult{Symptom: model.RCASymptom{Service: "orders"},
			ChangePoint: &model.ChangePoint{Direction: 1, Timestamp: at}, Causes: []model.RCACause{c}}
	}
	worse := model.RCAEvidence{Delta: 1}
	for name, tc := range map[string]struct {
		cause model.RCACause
		want  bool
	}{
		"another service got worse":  {model.RCACause{Service: "db", Score: 0.8, Evidence: worse}, true},
		"a weak lead":                {model.RCACause{Service: "db", Score: 0.3, Evidence: worse}, false},
		"it got better":              {model.RCACause{Service: "db", Score: 0.8, Evidence: model.RCAEvidence{Delta: -1}}, false},
		"the symptom itself":         {model.RCACause{Service: "orders", Score: 0.8, Evidence: worse}, false},
		"a deploy just before":       {model.RCACause{Service: "orders", Score: 0.8, Change: &model.ChangeEvent{OccurredAt: at.Add(-time.Minute)}}, true},
		"a deploy after the trouble": {model.RCACause{Service: "orders", Score: 0.8, Change: &model.ChangeEvent{OccurredAt: at.Add(time.Minute)}}, false},
	} {
		if got := leadingCause(result(tc.cause)) != nil; got != tc.want {
			t.Errorf("%s: blamed = %v, want %v", name, got, tc.want)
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
		"📊 Xato bergan soʻrovlar: 9,0%, 100 tadan 9 tasi (chegara 5,0%)",
		"❌ `POST /api/checkout` → 503, xizmat vaqtincha ishlamayapti (9 marta)",
		"🔗 storefront → orders:8410 `/internal/checkout` → 503",
		"🔎 Sabab: orders — shop-db:5432 ulanishni qabul qilmadi: bu portda hech qanday dastur ishlamayotgan edi.",
		"👉 orders loglarini koʻring: xato oʻsha yerdan kelyapti.",
		"🌍 prod",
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
	if m.Headline != "Requests are slow: 12 services" || !strings.HasSuffix(m.Title, "a, b, c +9") {
		t.Errorf("title = %q, headline = %q", m.Title, m.Headline)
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
	got := say{i18n.UZ}.measure(alert, NotifyFiring)
	if want := "Xato bergan soʻrovlar: 20% (chegara 10%); Soʻrovlar oqimi: 5,00/s (chegara 1,00/s)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
