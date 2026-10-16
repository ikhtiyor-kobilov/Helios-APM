package playbook

import (
	"fmt"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func matched(books []Playbook, id string) (Playbook, bool) {
	for _, b := range books {
		if b.ID == id {
			return b, true
		}
	}
	return Playbook{}, false
}

func TestRegistryCoversTheSpecsList(t *testing.T) {
	want := []string{
		DBPoolExhaustion, DependencyTimeout, CacheLatency, QueueLag, HTTP5xxSpike,
		ConnectionRefused, HighP99Latency, MemoryPressure, CPUSaturation, CPUThrottling,
		DiskPressure, RetryStorm, SlowQuery, DeployRegression, QueryAmplification,
	}
	have := map[string]bool{}
	for _, id := range IDs() {
		have[id] = true
	}
	for _, id := range want {
		if !have[id] {
			t.Errorf("no playbook for %s", id)
		}
	}
}

// The pattern the spec opens with: pool above 95%, requests waiting, and the
// database itself is not slow.
func TestPoolExhaustionMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 1.0, WaitingConnections: 27,
		EventCounts:  map[model.EventType]int{model.EventPoolExhaustion: 3},
		LatencyRatio: 1.1,
	})

	book, ok := matched(books, DBPoolExhaustion)
	if !ok {
		t.Fatalf("pool exhaustion did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f with every condition met", book.Confidence)
	}
	if len(book.Diagnostics) < 5 {
		t.Fatalf("%d diagnostic steps, want the five the spec lists", len(book.Diagnostics))
	}
	if book.Diagnostics[0].Order != 1 {
		t.Fatal("steps are not numbered")
	}
	if books[0].ID != DBPoolExhaustion {
		t.Fatalf("best match is %s", books[0].ID)
	}
}

// The discriminator that matters: a pool full because every query is slow is a
// slow-query problem, and the fix is in the other playbook.
func TestPoolExhaustionYieldsToSlowQueries(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "postgres", ConnectionType: "db",
		PoolUtilisation: 0.6, WaitingConnections: 0,
		LatencyRatio: 6, SlowQueries: 12,
		EventCounts: map[model.EventType]int{model.EventDBSlowQuery: 12},
	})

	if _, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatal("pool exhaustion matched with an unsaturated pool")
	}
	if book, ok := matched(books, SlowQuery); !ok || book.Confidence < 0.9 {
		t.Fatalf("slow query did not match cleanly: %#v", books)
	}
}

func TestDependencyTimeoutMatches(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", ConnectionType: "http",
		LatencyRatio: 8, P99NS: 2_900_000_000, TimeoutNS: 2_000_000_000,
		EventCounts: map[model.EventType]int{model.EventTimeout: 40},
	})

	book, ok := matched(books, DependencyTimeout)
	if !ok {
		t.Fatalf("dependency timeout did not match: %#v", books)
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f", book.Confidence)
	}
	var mentionsTimeoutConfig bool
	for _, step := range book.Diagnostics {
		if strings.Contains(strings.ToLower(step.Action), "timeout configuration") {
			mentionsTimeoutConfig = true
		}
	}
	if !mentionsTimeoutConfig {
		t.Fatal("the timeout playbook does not mention the timeout configuration")
	}
}

// Refused connections fail immediately: the latency does not rise at all,
// which is what separates them from a timeout.
func TestConnectionRefusedMatchesOnFlatLatency(t *testing.T) {
	books := Match(Signals{
		Service: "order", Dependency: "payment", LatencyRatio: 1.0,
		EventCounts: map[model.EventType]int{model.EventDependencyFailure: 30},
	})

	if _, ok := matched(books, ConnectionRefused); !ok {
		t.Fatalf("connection refused did not match: %#v", books)
	}
	if _, ok := matched(books, DependencyTimeout); ok {
		t.Fatal("a timeout playbook matched a failure with no latency increase")
	}
}

func TestRetryStormMatches(t *testing.T) {
	books := Match(Signals{
		Service: "gateway", Dependency: "order",
		RetryRatio: 2.4, ErrorRate: 0.2, BaselineErrorRate: 0.004,
		EventCounts: map[model.EventType]int{model.EventTimeout: 100},
	})
	if book, ok := matched(books, RetryStorm); !ok || book.Confidence != 1 {
		t.Fatalf("retry storm did not match: %#v", books)
	}
}

// A pattern that barely matched is a guess, and a wrong playbook costs more
// time than no playbook.
func TestMatchDropsWeakMatches(t *testing.T) {
	books := Match(Signals{Service: "order", PoolUtilisation: 0.96})
	if book, ok := matched(books, DBPoolExhaustion); ok {
		t.Fatalf("a single matched condition produced a playbook at %.2f", book.Confidence)
	}
}

func TestMatchOfNothing(t *testing.T) {
	if books := Match(Signals{}); len(books) != 0 {
		t.Fatalf("empty signals produced %#v", books)
	}
}

// The regression pattern. What makes it one is the ordering: a deploy landed,
// and then the numbers moved. The same numbers with the deploy afterwards are
// an outage that a deploy happened to follow.
func TestDeploymentRegressionMatches(t *testing.T) {
	signals := Signals{
		Service: "order", Environment: "production",
		DeploymentRelated: true, DeploymentLeadSeconds: 120,
		DeploymentVersion: "v2.8.1", DeploymentPrevious: "v2.8.0",
		DeploymentCommit: "abc123def456",
		ErrorRate:        0.09, BaselineErrorRate: 0.003, LatencyRatio: 4.2,
		EventCounts: map[model.EventType]int{model.EventError: 1800},
	}
	book, ok := matched(Match(signals), DeployRegression)
	if !ok {
		t.Fatalf("deployment regression did not match: %#v", Match(signals))
	}
	if book.Confidence != 1 {
		t.Fatalf("confidence = %.2f with every condition met: %v", book.Confidence, book.Matched)
	}
}

// A deploy that landed after the failure started cannot have caused it. This
// is the negative case the spec asks for by name.
func TestDeploymentAfterTheFailureIsNotARegression(t *testing.T) {
	signals := Signals{
		Service: "order", DeploymentRelated: true, DeploymentLeadSeconds: -90,
		ErrorRate: 0.09, BaselineErrorRate: 0.003, LatencyRatio: 4.2,
		EventCounts: map[model.EventType]int{model.EventError: 1800},
	}
	if _, ok := matched(Match(signals), DeployRegression); ok {
		t.Fatal("a deploy that followed the failure was called a regression")
	}
}

func slowQuerySignals() Signals {
	return Signals{
		Service: "payment", Dependency: "postgres", ConnectionType: "db", DBSystem: "postgresql",
		LatencyRatio: 6, SlowQueries: 1,
		EventCounts: map[model.EventType]int{model.EventDBSlowQuery: 1},
	}
}

// An N+1 repeats a call inside one trace exactly as a retry does, and the fix
// is the opposite: fetch together, not back off. With the statement known to
// be made fifteen times per request, it is the amplification playbook, and
// the retry storm is not offered.
func TestAnAmplifiedStatementIsNotARetryStorm(t *testing.T) {
	s := slowQuerySignals()
	s.RetryRatio = 14
	s.LatencyRatio = 3
	s.AmplifiedStatement = "SELECT * FROM order_lines WHERE order_id = ?"
	s.EventCounts[model.EventTimeout] = 3

	books := Match(s)
	if _, ok := matched(books, RetryStorm); ok {
		t.Errorf("retry storm offered for an N+1: %v", books)
	}
	book, ok := matched(books, QueryAmplification)
	if !ok {
		t.Fatalf("query amplification did not match: %v", books)
	}
	if len(book.Remediation) == 0 {
		t.Error("the amplification playbook says nothing about how to fix it")
	}
}

// Without an amplified statement nothing suggests one.
func TestQueryAmplificationNeedsAnAmplifiedStatement(t *testing.T) {
	if _, ok := matched(Match(slowQuerySignals()), QueryAmplification); ok {
		t.Error("query amplification matched with no amplified statement")
	}
}

// At equal confidence a playbook about a cause comes before one about a
// symptom. "p99 is high, diff the slow requests" is true of every latency
// incident; "this statement got slower, here is its plan" is the answer, and
// the incident page shows the first playbook as what to do.
func TestACauseOutranksASymptomAtEqualConfidence(t *testing.T) {
	s := slowQuerySignals()
	s.EventCounts[model.EventMetricAnomaly] = 1

	books := Match(s)
	if _, ok := matched(books, HighP99Latency); !ok {
		t.Fatalf("the symptom playbook did not match, so this proves nothing: %v", books)
	}
	if books[0].ID != SlowQuery {
		t.Fatalf("first playbook = %s, want %s: %v", books[0].ID, SlowQuery, playbookOrder(books))
	}
}

func playbookOrder(books []Playbook) []string {
	out := make([]string, 0, len(books))
	for _, b := range books {
		out = append(out, fmt.Sprintf("%s %.2f", b.ID, b.Confidence))
	}
	return out
}

// Throttling is its own finding, not CPU saturation: a container at 40% of
// the host can spend a third of its scheduling periods stalled against its
// quota, and the fix is the quota or the runtime's idea of its cores, not a
// profile of the hot function.
func TestThrottlingMatchesWithoutSaturation(t *testing.T) {
	books := Match(Signals{Service: "order", CPU: 0.4, CPUThrottled: 0.3, LatencyRatio: 2})
	if _, ok := matched(books, CPUThrottling); !ok {
		t.Fatalf("throttling did not match: %#v", books)
	}
	if _, ok := matched(books, CPUSaturation); ok {
		t.Fatal("a container at 40% CPU was offered the saturation playbook")
	}
	if _, ok := matched(Match(Signals{Service: "order", CPUThrottled: 0.05, LatencyRatio: 2}), CPUThrottling); ok {
		t.Fatal("5% of periods throttled matched the throttling playbook")
	}
}
