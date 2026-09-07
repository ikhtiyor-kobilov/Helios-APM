package code

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTimeoutHintMS(t *testing.T) {
	cases := []struct {
		name string
		line string
		want float64
		ok   bool
	}{
		{"go duration product", "ctx, cancel := context.WithTimeout(ctx, 2*time.Second)", 2000, true},
		{"go duration reversed", "ctx, cancel := context.WithTimeout(ctx, time.Millisecond*250)", 250, true},
		{"go duration bare unit", "ctx, cancel := context.WithTimeout(ctx, time.Second)", 1000, true},
		{"go struct field", "client := &http.Client{Timeout: 5 * time.Second}", 5000, true},
		{"duration string", "readTimeout: '30s'", 30000, true},
		{"duration literal ms", "await client.get(url, {timeout: 1500ms})", 1500, true},
		{"keyed millis", "connect_timeout_ms = 3000", 3000, true},
		{"keyed seconds", "socketTimeoutSeconds: 4", 4000, true},
		{"unitless number is never read", "requests.get(url, timeout=3)", 0, false},
		{"no timeout at all", "rows, err := db.Query(ctx, statement)", 0, false},
		{"largest of several", "cfg{ConnectTimeout: 1 * time.Second, ReadTimeout: 30 * time.Second}", 30000, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := TimeoutHintMS(tc.line)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (got %v)", ok, tc.ok, got)
			}
			if got != tc.want {
				t.Fatalf("ms = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestParsedTimeoutBudget checks the budget reaches the call sites, from both
// parsers: Go's function-scoped context deadline, and a duration written at
// the call in a scanned language.
func TestParsedTimeoutBudget(t *testing.T) {
	goFacts := factsFor(t, "internal/pay/client.go", goSource)
	do, ok := findCall(goFacts, "c.http.Do")
	if !ok {
		t.Fatalf("http call not recorded: %+v", goFacts.Calls)
	}
	// The deadline is on the context two lines above, not on the call. That is
	// how Go bounds a dependency, so the budget has to travel with it.
	if !do.HasTimeout || do.TimeoutMS != 3000 {
		t.Fatalf("go call = %+v", do)
	}

	query, ok := findCall(goFacts, "db.Query")
	if !ok {
		t.Fatalf("db call not recorded: %+v", goFacts.Calls)
	}
	// Nothing bounds this one, and an unbounded call reports no budget rather
	// than a zero that reads like an instant timeout.
	if query.TimeoutMS != 0 {
		t.Fatalf("unbounded call claimed a budget: %+v", query)
	}

	const tsTimeout = `export class PayClient {
  async charge(body) {
    return await axios.post('https://payments/charge', body, { timeout: 250ms });
  }
}
`
	tsFacts := factsFor(t, "src/pay.client.ts", tsTimeout)
	post, ok := findCall(tsFacts, "axios.post")
	if !ok {
		t.Fatalf("axios call not recorded: %+v", tsFacts.Calls)
	}
	if !post.HasTimeout || post.TimeoutMS != 250 {
		t.Fatalf("ts call = %+v", post)
	}
}

// TestIndexerCollectsBudgets checks the budgets survive the indexer and the
// lookup, which is the path the investigation engine reads them through.
func TestIndexerCollectsBudgets(t *testing.T) {
	git := testTree()
	git.files["internal/pay/client.go"] = `package pay

func Charge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_, err := http.Post("https://payments/charge", nil)
	return err
}
`
	index, err := NewIndexer(git).Index(context.Background(), validRepo(), "")
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if len(index.Budgets) != 1 {
		t.Fatalf("budgets = %+v", index.Budgets)
	}
	budget := index.Budgets[0]
	if budget.File != "internal/pay/client.go" || budget.TimeoutMS != 4000 || budget.Kind != CallHTTP {
		t.Fatalf("budget = %+v", budget)
	}

	lookup := NewLookup(index)
	// By line inside the call's own function: a hotspot points at a line in a
	// body, not at the line the timeout was written on.
	if ms, ok := lookup.BudgetAt("internal/pay/client.go", budget.Line); !ok || ms != 4000 {
		t.Fatalf("BudgetAt = %v, %v", ms, ok)
	}
	if ms, ok := lookup.MaxBudgetMS(CallHTTP); !ok || ms != 4000 {
		t.Fatalf("MaxBudgetMS(http) = %v, %v", ms, ok)
	}
	if _, ok := lookup.MaxBudgetMS(CallDatabase); ok {
		t.Fatalf("a database budget was invented")
	}
}

// TestServiceTimeoutBudget is the port the investigation engine calls.
func TestServiceTimeoutBudget(t *testing.T) {
	store := newMemoryStore()
	git := testTree()
	git.files["internal/pay/client.go"] = `package pay

func Charge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	_, err := http.Post("https://payments/charge", nil)
	return err
}
`
	service := NewService(store).WithGit(func(Repository) Git { return git })
	if _, err := service.Index(context.Background(), 1, true); err != nil {
		t.Fatalf("index: %v", err)
	}

	ms, ok, err := service.TimeoutBudgetMS(context.Background(), "orders-api", "http")
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	if !ok || ms != 2500 {
		t.Fatalf("budget = %v, %v", ms, ok)
	}

	// A service with no repository behind it is the normal case, and it
	// answers "unknown" rather than an error the engine would have to swallow.
	if _, ok, err := service.TimeoutBudgetMS(context.Background(), "unmapped", "http"); err != nil || ok {
		t.Fatalf("unmapped service = %v, %v", ok, err)
	}
}

// TestProveLocationReadsTheIndexedBudget closes the half of the gap the code
// layer owns: a caller that does not know the timeout gets the one the source
// states, rather than a proof with the strongest measurement missing.
func TestProveLocationReadsTheIndexedBudget(t *testing.T) {
	store := newMemoryStore()
	git := testTree()
	git.files["internal/pay/client.go"] = `package pay

func Charge(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := http.Post("https://payments/charge", nil)
	return err
}
`
	runtime := &fakeRuntime{proof: ProofInput{
		Executions: 1000, Failures: 920, Timeouts: 920,
		DependencyP99MS: 4100, FailedTraceShare: 0.92,
	}}
	service := NewService(store).WithGit(func(Repository) Git { return git }).WithRuntime(runtime)
	if _, err := service.Index(context.Background(), 1, true); err != nil {
		t.Fatalf("index: %v", err)
	}

	proof, err := service.ProveLocation(context.Background(), ProveRequest{
		Service: "orders-api", File: "internal/pay/client.go", Line: 6,
		From: time.Now().Add(-time.Hour), To: time.Now(),
	})
	if err != nil {
		t.Fatalf("ProveLocation: %v", err)
	}
	if proof.LocalTimeoutMS != 3000 {
		t.Fatalf("budget = %v, want the 3s the source configures", proof.LocalTimeoutMS)
	}
	if !proof.Proven || !strings.Contains(proof.Conclusion, "exceeds the local timeout") {
		t.Fatalf("proof = %+v", proof)
	}
}
