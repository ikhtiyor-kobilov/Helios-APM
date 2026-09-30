package investigate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

func TestTimeoutAttributeMS(t *testing.T) {
	cases := []struct {
		key, value string
		want       float64
		ok         bool
	}{
		{"rpc.timeout_ms", "2000", 2000, true},
		{"http.client.timeout_seconds", "3", 3000, true},
		{"client.timeout", "250ms", 250, true},
		{"deadline", "1.5s", 1500, true},
		// A number with no unit anywhere is not read: three is three seconds
		// in one library and three milliseconds in the next.
		{"timeout", "3", 0, false},
		// Nothing about a timeout at all.
		{"http.status_code", "500", 0, false},
		// A key that names a timeout with a value that is not a number.
		{"timeout_ms", "unset", 0, false},
	}
	for _, tc := range cases {
		got, ok := timeoutAttributeMS(tc.key, tc.value)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s=%s → %v, %v; want %v, %v", tc.key, tc.value, got, ok, tc.want, tc.ok)
		}
	}
}

// timeoutStore is scenario 1 — the payment dependency timeout — with a client
// span that exported its own budget.
func timeoutStore(attributes map[string]string) *fakeStore {
	failure := event(at(3), model.EventDependencyFailure, "order", "payment", "t1")
	failure.Attributes = attributes
	failure.DurationNS = 2_900_000_000
	return &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			failure,
			event(at(7), model.EventTimeout, "order", "", "t1"),
			event(at(8), model.EventError, "gateway", "", "t1"),
		},
		counts:    model.SignalCounts{Traces: 8100, Requests: 12000, Errors: 900, Timeouts: 700},
		coverage:  model.TraceCoverage{FailingTraces: 900, Shares: map[string]float64{"payment": 0.92, "order": 0.7}},
		resources: map[string]model.ResourceSnapshot{},
	}
}

func timeoutPlaybook(t *testing.T, result Investigation) playbook.Playbook {
	t.Helper()
	for _, book := range result.Playbooks {
		if book.ID == playbook.DependencyTimeout {
			return book
		}
	}
	t.Fatalf("the dependency timeout playbook did not match: %+v", result.Playbooks)
	return playbook.Playbook{}
}

func matched(book playbook.Playbook, condition string) bool {
	for _, why := range book.Matched {
		if why == condition {
			return true
		}
	}
	return false
}

const p99ReachedTimeout = "the p99 has reached the configured timeout"

// The strongest condition of the timeout rule, from the span itself.
func TestBudgetFromSpanAttributes(t *testing.T) {
	engine := newEngine(t, timeoutStore(map[string]string{"rpc.timeout_ms": "2000"}))

	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if !matched(timeoutPlaybook(t, result), p99ReachedTimeout) {
		t.Fatalf("the budget on the span was not read: %+v", timeoutPlaybook(t, result).Matched)
	}
}

// Without a budget anywhere the condition is unevaluable — it must not be
// counted as failed, and no default may be invented.
func TestBudgetAbsentLeavesTheConditionUnevaluable(t *testing.T) {
	engine := newEngine(t, timeoutStore(nil))

	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	book := timeoutPlaybook(t, result)
	if matched(book, p99ReachedTimeout) {
		t.Fatalf("a budget nobody measured was claimed: %+v", book.Matched)
	}
	// Unevaluable, not failed: the rule still matches on what was observed.
	if book.Confidence <= 0 {
		t.Fatalf("the rule was dropped rather than judged on what was measured: %+v", book)
	}
}

// The second source: the caller's own source, through the code-intelligence
// port. It is only consulted when the telemetry did not carry the budget.
func TestBudgetFromCodeIntelligence(t *testing.T) {
	code := &fakeCodeIntel{ms: 2000}
	engine := newEngine(t, timeoutStore(nil), withCode(code))

	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if !matched(timeoutPlaybook(t, result), p99ReachedTimeout) {
		t.Fatalf("the budget in the source was not read: %+v", timeoutPlaybook(t, result).Matched)
	}
	// The caller, not the component being blamed: when payment is slow, the
	// budget that decides whether order fails is configured in order.
	if len(code.asked) != 1 || code.asked[0].service != "order" {
		t.Fatalf("the code layer was asked %+v", code.asked)
	}

	// The wire wins: a budget exported by the running process is what the
	// process is actually using, whatever the source at head says.
	code.ms = 9_000_000
	engine = newEngine(t, timeoutStore(map[string]string{"rpc.timeout_ms": "2000"}), withCode(code))
	result, err = engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if !matched(timeoutPlaybook(t, result), p99ReachedTimeout) {
		t.Fatal("the span's budget lost to the indexed one")
	}
}

// A code layer that fails is a missing measurement, not a failed
// investigation.
func TestCodeIntelligenceFailureIsNotFatal(t *testing.T) {
	engine := newEngine(t, timeoutStore(nil), withCode(&fakeCodeIntel{err: errUnavailable}))

	if _, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"}); err != nil {
		t.Fatalf("Investigate: %v", err)
	}
}

func withCode(code CodeIntel) func(*Options) {
	return func(o *Options) { o.Code = code }
}

type codeQuery struct {
	service        string
	connectionType string
}

type fakeCodeIntel struct {
	ms    float64
	err   error
	asked []codeQuery
}

func (f *fakeCodeIntel) TimeoutBudgetMS(_ context.Context, service, connectionType string) (float64, bool, error) {
	f.asked = append(f.asked, codeQuery{service, connectionType})
	if f.err != nil {
		return 0, false, f.err
	}
	if f.ms <= 0 {
		return 0, false, nil
	}
	return f.ms, true, nil
}

// latencySeries is a service that ran flat for hours and then, inside the
// window, got slower by a factor — with no errors at all.
func latencySeries(service string, factor float64) model.REDSeries {
	const baseline = 200_000_000.0
	points := make([]model.REDPoint, 0, 260)
	for i := 0; i < 260; i++ {
		ts := window().From.Add(-3 * time.Hour).Add(time.Duration(i) * time.Minute)
		latency := baseline
		if !ts.Before(window().From) {
			latency = baseline * factor
		}
		points = append(points, model.REDPoint{
			Timestamp: ts,
			RED: model.RED{
				Calls: 100, CallsPerSec: 1.6,
				Latency: model.Quantiles{
					P50: uint64(latency / 2), P95: uint64(latency * 0.9), P99: uint64(latency),
				},
			},
		})
	}
	return model.REDSeries{Service: service, StepSeconds: 60, Points: points}
}

// 13, continued. Every path slowed by the same factor, nothing failed and
// nothing is saturated. The engine must not name a component — and it must say
// why it is not naming one, rather than returning a latency incident with a
// silent gap where the cause goes.
func TestUniformLatencyRiseIsExplainedRatherThanBlamed(t *testing.T) {
	store := uniformStore()

	engine := newEngine(t, store)
	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	note := uniformNote(result)
	if note == "" {
		t.Fatalf("a uniform slowdown was not explained: notes = %v, anomalies = %d",
			result.Notes, len(result.Anomalies))
	}
	// The note has to say what is missing, or it is a shrug.
	if !strings.Contains(note, "network") || !strings.Contains(note, "hosts") {
		t.Fatalf("the note does not say what would have to be measured: %q", note)
	}
	// The ranking is not suppressed — it is deterministic and other answers
	// depend on it — but the note has to say what separates its top entry from
	// the rest, which here is nothing but ordering.
	if !strings.Contains(note, "confirmed first") {
		t.Fatalf("the note does not say why the ranking is not evidence: %q", note)
	}
}

// On one Docker host every service shares its CPU. With the host at its limit
// the uniform rise has a name, and the note gives it rather than saying the
// host was not measured.
func TestUniformLatencyNamesASaturatedHost(t *testing.T) {
	store := uniformStore()
	store.hosts = map[string]model.ResourceSnapshot{
		"docker-1": {Service: "docker-1", CPU: 0.97, Memory: 0.4},
		"docker-2": {Service: "docker-2", CPU: 0.2},
	}
	engine := newEngine(t, store, func(o *Options) { o.Hosts = store })
	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	note := uniformNote(result)
	if !strings.Contains(note, "docker-1") || !strings.Contains(note, "CPU at 97%") {
		t.Fatalf("the saturated host is not named: %q", note)
	}
	if strings.Contains(note, "docker-2") {
		t.Fatalf("a healthy host was named beside the saturated one: %q", note)
	}
	if !strings.Contains(note, "confirmed first") {
		t.Fatalf("the note stopped qualifying the ranking: %q", note)
	}
	// The hosts are read across the estate, not only the incident's services:
	// hostmetrics report under a service of their own.
	if store.hostFilter.Service != "" || len(store.hostFilter.Services) != 0 {
		t.Fatalf("the host read was narrowed to the incident's services: %+v", store.hostFilter)
	}
}

// Hosts measured and none at a limit leaves less unexplained, and the note
// says so: only the network and DNS remain unmeasured.
func TestUniformLatencyWithHealthyHostsNarrowsTheRemainder(t *testing.T) {
	store := uniformStore()
	store.hosts = map[string]model.ResourceSnapshot{"docker-1": {Service: "docker-1", CPU: 0.3}}
	engine := newEngine(t, store, func(o *Options) { o.Hosts = store })
	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	note := uniformNote(result)
	if !strings.Contains(note, "1 host") || !strings.Contains(note, "network") {
		t.Fatalf("the note does not say the hosts were measured and healthy: %q", note)
	}
	if strings.Contains(note, "the hosts or DNS") {
		t.Fatalf("the note still says the hosts are unmeasured: %q", note)
	}
}

func uniformNote(result Investigation) string {
	for _, candidate := range result.Notes {
		if strings.Contains(candidate, "every measured path slowed") {
			return candidate
		}
	}
	return ""
}

func uniformStore() *fakeStore {
	return &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(4), model.EventSpan, "order", "payment", "t1"),
			event(at(6), model.EventSpan, "payment", "postgres", "t1"),
			event(at(8), model.EventSpan, "gateway", "order", "t1"),
		},
		counts: model.SignalCounts{Traces: 9000, Requests: 22000, Errors: 12},
		resources: map[string]model.ResourceSnapshot{
			"order":   {Service: "order", CPU: 0.31, PoolUtilisation: 0.4},
			"payment": {Service: "payment", CPU: 0.28, PoolUtilisation: 0.35},
			"gateway": {Service: "gateway", CPU: 0.22, PoolUtilisation: 0.2},
		},
		coverage: model.TraceCoverage{FailingTraces: 12, Shares: map[string]float64{}},
		series: map[string]model.REDSeries{
			"order":   latencySeries("order", 1.9),
			"payment": latencySeries("payment", 2.0),
			"gateway": latencySeries("gateway", 1.8),
		},
	}
}

// One path slowing far more than the others is the ordinary case, and it must
// not get the note: something does stand out there.
func TestOneSlowPathIsNotAUniformRise(t *testing.T) {
	if _, ok := uniformLatencyRise([]model.Anomaly{
		{Subject: "order", Metric: "latency.p99", Baseline: 200, Current: 380},
		{Subject: "payment", Metric: "latency.p99", Baseline: 200, Current: 4000},
		{Subject: "gateway", Metric: "latency.p99", Baseline: 200, Current: 360},
	}, nil, model.SignalCounts{Requests: 1000}); ok {
		t.Fatal("one dominant path was called a uniform rise")
	}

	// Nor does a quiet wobble count.
	if _, ok := uniformLatencyRise([]model.Anomaly{
		{Subject: "order", Metric: "latency.p99", Baseline: 200, Current: 210},
		{Subject: "payment", Metric: "latency.p99", Baseline: 200, Current: 214},
		{Subject: "gateway", Metric: "latency.p99", Baseline: 200, Current: 206},
	}, nil, model.SignalCounts{Requests: 1000}); ok {
		t.Fatal("a five-percent wobble was called an incident-wide slowdown")
	}
}
