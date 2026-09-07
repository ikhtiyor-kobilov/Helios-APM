package code

import (
	"sort"
	"strings"
	"testing"
)

func analyzeSource(t *testing.T, file, src string) []Finding {
	t.Helper()
	return Analyze(factsFor(t, file, src), DefaultRuleConfig())
}

func ruleIDs(findings []Finding) []string {
	ids := map[string]struct{}{}
	for _, finding := range findings {
		ids[finding.RuleID] = struct{}{}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func hasRule(findings []Finding, ruleID string) bool {
	for _, finding := range findings {
		if finding.RuleID == ruleID {
			return true
		}
	}
	return false
}

func TestRulesFireOnTheirOwnShapes(t *testing.T) {
	const src = `package pay

import "net/http"

type Client struct{}

func (c *Client) Charge(id string) error {
	resp, err := http.Post("https://payments/charge", body)
	if err != nil {
		return err
	}
	return resp.Close()
}

func (c *Client) InTransaction() error {
	tx, _ := db.Begin()
	_, _ = http.Get("https://payments/status")
	return tx.Commit()
}

func (c *Client) NPlusOne(ids []string) {
	rows, _ := db.Query("SELECT id FROM orders")
	for _, id := range ids {
		_, _ = db.Query("SELECT * FROM items WHERE id = ?", id)
	}
	_ = rows
}

func Leak() {
	conn, _ := pool.GetConnection()
	_ = conn
}

func Swallow() {
	if err := do(); err != nil {
	}
}

func Broad() {
	if err := do(); err != nil {
		log.Info("ignored")
	}
}
`
	findings := analyzeSource(t, "internal/pay/client.go", src)
	for _, want := range []string{"RULE-001", "RULE-002", "RULE-003", "RULE-004", "RULE-007", "RULE-009", "RULE-012", "RULE-013"} {
		if !hasRule(findings, want) {
			t.Fatalf("%s did not fire; got %v", want, ruleIDs(findings))
		}
	}

	// Every finding must carry the four fields an operator acts on.
	for _, finding := range findings {
		if finding.ID == "" || finding.File == "" || finding.Line == 0 {
			t.Fatalf("incomplete finding: %+v", finding)
		}
		if finding.Explanation == "" || finding.Recommendation == "" {
			t.Fatalf("finding with no advice: %+v", finding)
		}
	}
}

// A finding's identity has to survive a re-index, or "new since the deploy"
// cannot be answered.
func TestFindingIDsAreStable(t *testing.T) {
	const src = `package pay

func Charge() { _, _ = http.Get("https://payments") }
`
	first := analyzeSource(t, "a.go", src)
	second := analyzeSource(t, "a.go", src)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("findings differ in count: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ID != second[i].ID {
			t.Fatalf("finding id changed between runs: %s vs %s", first[i].ID, second[i].ID)
		}
	}
}

func TestTimeoutSuppressesRule001(t *testing.T) {
	const src = `package pay

import (
	"context"
	"time"
)

func Charge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := http.Get(ctx, "https://payments")
	return err
}
`
	if findings := analyzeSource(t, "a.go", src); hasRule(findings, "RULE-001") {
		t.Fatalf("a bounded call was flagged: %+v", findings)
	}
}

func TestRetryRules(t *testing.T) {
	const src = `package pay

func Charge() {
	for attempt := 0; attempt < 3; attempt++ {
		retries := 3
		_ = retries
		_, _ = http.Get("https://payments")
	}
}

func Excessive() {
	maxAttempts := 12
	_ = maxAttempts
	_, _ = http.Post("https://payments", nil)
}
`
	findings := analyzeSource(t, "a.go", src)
	if !hasRule(findings, "RULE-005") {
		t.Fatalf("retry without backoff did not fire: %v", ruleIDs(findings))
	}
	if !hasRule(findings, "RULE-006") {
		t.Fatalf("excessive retries did not fire: %v", ruleIDs(findings))
	}
}

func TestBlockingCallOnAsyncPath(t *testing.T) {
	const src = `export class Worker {
  async handle(job) {
    lock.acquire(job.id);
    await this.run(job);
  }
}
`
	findings := analyzeSource(t, "worker.ts", src)
	if !hasRule(findings, "RULE-008") {
		t.Fatalf("blocking call on an async path did not fire: %v", ruleIDs(findings))
	}
}

func TestRuleConfigIsHonoured(t *testing.T) {
	const src = `package pay

func Charge() { _, _ = http.Get("https://payments") }
`
	facts := factsFor(t, "a.go", src)

	cfg := DefaultRuleConfig()
	if !cfg.Disable("RULE-001") {
		t.Fatal("RULE-001 could not be disabled")
	}
	if cfg.Disable("RULE-999") {
		t.Fatal("an unknown rule was accepted")
	}
	if findings := Analyze(facts, cfg); hasRule(findings, "RULE-001") {
		t.Fatalf("a disabled rule fired: %+v", findings)
	}

	severe := DefaultRuleConfig()
	if !severe.SetSeverity("RULE-001", SeverityCritical) {
		t.Fatal("severity override rejected")
	}
	if severe.SetSeverity("RULE-001", "catastrophic") {
		t.Fatal("an invalid severity was accepted")
	}
	for _, finding := range Analyze(facts, severe) {
		if finding.RuleID == "RULE-001" && finding.Severity != SeverityCritical {
			t.Fatalf("severity override ignored: %+v", finding)
		}
	}
}

func TestFindingsAreOrderedByLocation(t *testing.T) {
	const src = `package pay

func A() { _, _ = http.Get("a") }
func B() { _, _ = http.Get("b") }
func C() { _, _ = http.Get("c") }
`
	findings := analyzeSource(t, "a.go", src)
	for i := 1; i < len(findings); i++ {
		if findings[i-1].File == findings[i].File && findings[i-1].Line > findings[i].Line {
			t.Fatalf("findings out of order: %+v", findings)
		}
	}
}

func TestSeverityOrdering(t *testing.T) {
	if !SeverityHigh.AtLeast(SeverityMedium) || SeverityLow.AtLeast(SeverityHigh) {
		t.Fatal("severity ordering is wrong")
	}
	if !strings.EqualFold(string(SeverityCritical), "critical") {
		t.Fatal("severity value changed")
	}
}
