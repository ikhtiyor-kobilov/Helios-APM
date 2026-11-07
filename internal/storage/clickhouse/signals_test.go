package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// Every builder must emit exactly as many bind markers as it supplies
// arguments. The trace-coverage query is the one that makes this worth
// asserting: it uses the same predicate set three times, and an argument list
// that does not repeat with it would bind the wrong window.
func TestSignalBuilders_BindEveryPlaceholder(t *testing.T) {
	signalCases := []model.SignalFilter{
		{Range: window},
		{Range: window, Environment: "production"},
		{Range: window, Service: "payment"},
		{Range: window, Services: []string{"payment", "order"}},
		{Range: window, SlowThresholdNS: 1_000_000_000},
		{Range: window, AllowedServices: []string{"payment"}},
		{Range: window, AllowedServices: []string{}},
		{
			Range: window, Environment: "production", Service: "payment",
			Operation: "POST /charge", SlowThresholdNS: 1_000_000_000,
			AllowedServices: []string{"payment", "order"}, Limit: 100,
		},
	}
	for _, f := range signalCases {
		sql, args := buildFailureEventsQuery("helios", f)
		assertBindable(t, sql, args)
		sql, args = buildSignalCountsQuery("helios", f)
		assertBindable(t, sql, args)
		sql, args = buildTraceCoverageQuery("helios", f)
		assertBindable(t, sql, args)
		sql, args = buildFailingTraceCountQuery("helios", f)
		assertBindable(t, sql, args)
		sql, args = buildResourceQuery("helios", f)
		assertBindable(t, sql, args)
	}

	issueCases := []model.IssueFilter{
		{Range: window},
		{Range: window, Service: "payment", Environment: "production"},
		{Range: window, Endpoint: "/charge", Limit: 5},
		{Range: window, AllowedServices: []string{}},
	}
	for _, f := range issueCases {
		sql, args := buildIssuesQuery("helios", f)
		assertBindable(t, sql, args)
	}
}

// A caller scoped to no services must match no rows. Skipping the clause would
// turn "sees nothing" into "sees everything", which is the worst possible
// direction for that bug.
func TestSignalBuilders_EmptyScopeMatchesNothing(t *testing.T) {
	for name, sql := range map[string]string{
		"events":   mustSQL(buildFailureEventsQuery("helios", model.SignalFilter{Range: window, AllowedServices: []string{}})),
		"counts":   mustSQL(buildSignalCountsQuery("helios", model.SignalFilter{Range: window, AllowedServices: []string{}})),
		"issues":   mustSQL(buildIssuesQuery("helios", model.IssueFilter{Range: window, AllowedServices: []string{}})),
		"resource": mustSQL(buildResourceQuery("helios", model.SignalFilter{Range: window, AllowedServices: []string{}})),
	} {
		if !strings.Contains(sql, "1 = 0") {
			t.Errorf("the %s query does not refuse an empty scope:\n%s", name, sql)
		}
	}
}

// The event projection has to include the slow dependency calls, not only the
// errors: a database that got slow without erroring emits no error span at
// all, and it is exactly the thing an investigation is looking for.
func TestFailureEventsQueryIncludesSlowDependencies(t *testing.T) {
	sql, _ := buildFailureEventsQuery("helios", model.SignalFilter{Range: window, SlowThresholdNS: 1_000_000_000})
	if !strings.Contains(sql, "duration_ns >= ?") {
		t.Fatalf("slow dependency calls are not projected:\n%s", sql)
	}

	// Without a threshold it must not invent one.
	sql, _ = buildFailureEventsQuery("helios", model.SignalFilter{Range: window})
	if strings.Contains(sql, "duration_ns >=") {
		t.Fatalf("a slow threshold was invented:\n%s", sql)
	}
}

// Once a trace is known to have failed, every service it touched is relevant —
// including ones outside the caller's service filter. The visibility scope is
// the exception, because that one is about permission.
func TestTraceCoverageWidensPastTheServiceFilter(t *testing.T) {
	sql, _ := buildTraceCoverageQuery("helios", model.SignalFilter{
		Range: window, Service: "payment", AllowedServices: []string{"payment", "order"},
	})
	// The service filter appears once, in the CTE that picks the failing
	// traces, and not in the two passes that count what they touched.
	if got := strings.Count(sql, "service_name = ?"); got != 1 {
		t.Fatalf("the service filter appears %d times, want only in the failing-trace CTE:\n%s", got, sql)
	}
	if !strings.Contains(sql, "trace_id IN (SELECT trace_id FROM failing)") {
		t.Fatalf("the coverage pass is not restricted to the failing traces:\n%s", sql)
	}
}

// The exact-versus-approximate split is deliberate: nobody triages on the last
// three digits of a trace count, and everybody reads a service count as a fact.
func TestSignalCountsUsesTheRightDistinctness(t *testing.T) {
	sql, _ := buildSignalCountsQuery("helios", model.SignalFilter{Range: window})
	if !strings.Contains(sql, "uniqCombined(trace_id)") {
		t.Errorf("trace count should be approximate:\n%s", sql)
	}
	if !strings.Contains(sql, "uniqExact(service_name)") {
		t.Errorf("service count should be exact:\n%s", sql)
	}
}

// The preference order is part of every issue's fingerprint: reordering it
// would give each existing dependency issue a new identity.
func TestDependencyExpressionKeepsItsOrder(t *testing.T) {
	order := []string{"peer_service", "db_name", "db_system", "messaging_system", "net_peer_name"}
	previous := -1
	for _, column := range order {
		at := strings.Index(dependencyExpr, column)
		if at < 0 {
			t.Fatalf("%s is missing from the SQL dependency expression", column)
		}
		if at < previous {
			t.Fatalf("%s is out of order in the SQL dependency expression", column)
		}
		previous = at
	}
}

func TestApplyResourceMetricNormalisesUnits(t *testing.T) {
	cases := []struct {
		metric string
		peak   float64
		check  func(model.ResourceSnapshot) float64
		want   float64
	}{
		// A percentage and a ratio have to produce the same judgement.
		{"system.cpu.utilization", 0.94, func(s model.ResourceSnapshot) float64 { return s.CPU }, 0.94},
		{"app_cpu_pct", 94, func(s model.ResourceSnapshot) float64 { return s.CPU }, 0.94},
		{"container.memory.utilization", 0.88, func(s model.ResourceSnapshot) float64 { return s.Memory }, 0.88},
		{"system.filesystem.utilization", 91, func(s model.ResourceSnapshot) float64 { return s.Disk }, 0.91},
		{"db.pool.utilization", 1.0, func(s model.ResourceSnapshot) float64 { return s.PoolUtilisation }, 1.0},
		// Lag is not a fraction and must not be normalised, and without a unit
		// saying otherwise it is a count of messages.
		{"kafka.consumer.lag", 300, func(s model.ResourceSnapshot) float64 { return s.QueueLagMessages }, 300},
		{"kafka.consumer.lag", 300, func(s model.ResourceSnapshot) float64 { return s.QueueLagSeconds }, 0},
		{"consumer.lag.seconds", 300, func(s model.ResourceSnapshot) float64 { return s.QueueLagSeconds }, 300},
		// A word inside another word is not that word.
		{"feature_flag.count", 300, func(s model.ResourceSnapshot) float64 { return s.QueueLagMessages }, 0},
		{"db.pool.connections.waiting", 27, func(s model.ResourceSnapshot) float64 { return s.WaitingConnections }, 27},
	}
	for _, tc := range cases {
		var snapshot model.ResourceSnapshot
		applyResourceMetric(&snapshot, resourceRow{metric: tc.metric, peak: tc.peak, trough: tc.peak})
		if got := tc.check(snapshot); got != tc.want {
			t.Errorf("%s at %v became %v, want %v", tc.metric, tc.peak, got, tc.want)
		}
	}
}

// A quantity is not a share. Every JVM reports jvm.memory.used in bytes and
// every process process.cpu.time in seconds; folded onto 0..1 they read as
// saturated, and the ranking blamed memory for every Java incident.
func TestApplyResourceMetricIgnoresQuantities(t *testing.T) {
	cases := []struct{ metric, unit string }{
		{"jvm.memory.used", "By"},
		{"process.memory.usage", "By"},
		{"process.cpu.time", "s"},
		{"db.client.connection.count", "{connection}"},
		{"process_resident_memory_bytes", ""},
		{"process_cpu_seconds_total", ""},
	}
	for _, tc := range cases {
		var snapshot model.ResourceSnapshot
		applyResourceMetric(&snapshot, resourceRow{metric: tc.metric, unit: tc.unit, peak: 5e8, trough: 5e8})
		if snapshot.Saturated() || snapshot.CPU != 0 || snapshot.Memory != 0 || snapshot.PoolUtilisation != 0 {
			t.Errorf("%s (%q) was read as a share: %#v", tc.metric, tc.unit, snapshot)
		}
	}

	var share model.ResourceSnapshot
	applyResourceMetric(&share, resourceRow{metric: "process.cpu.utilization", unit: "1", peak: 0.9, trough: 0.9})
	if share.CPU != 0.9 {
		t.Errorf("a unit-1 utilisation became %v, want 0.9", share.CPU)
	}
}

// A hit ratio is the one measurement on this list whose bad direction is
// down, so it is taken from the window's trough rather than its peak: a cache
// that served nothing for two minutes and recovered has a peak of 0.99.
func TestApplyResourceMetricTakesTheHitRatioTrough(t *testing.T) {
	var snapshot model.ResourceSnapshot
	applyResourceMetric(&snapshot, resourceRow{metric: "cache.hit_ratio", unit: "1", peak: 0.99, trough: 0.4})
	if snapshot.CacheHitRatio != 0.4 {
		t.Fatalf("hit ratio = %v, want the trough 0.4", snapshot.CacheHitRatio)
	}
	// A percentage exporter has to reach the same judgement as a ratio one.
	var percent model.ResourceSnapshot
	applyResourceMetric(&percent, resourceRow{metric: "redis_keyspace_hit_pct", peak: 99, trough: 40})
	if percent.CacheHitRatio != 0.4 {
		t.Fatalf("hit ratio = %v, want 0.4 from a percentage exporter", percent.CacheHitRatio)
	}
	// And it must not be mistaken for a saturation reading.
	if percent.PoolUtilisation != 0 || percent.CPU != 0 {
		t.Fatalf("a hit ratio leaked into a saturation field: %#v", percent)
	}
}

// A retry follows a failure, and it is not a database call: the same query
// twenty times in a healthy request is a loop, and backing off fixes nothing.
func TestRetryCountsOnlyReadFailedOutboundCalls(t *testing.T) {
	sql, _ := buildRetryCountsQuery("helios", model.SignalFilter{Range: window})
	for _, want := range []string{"HAVING failed > 0", "db_system = ''", "span_kind IN ('client', 'producer')"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("%s is missing from the retry query:\n%s", want, sql)
		}
	}
}

func TestSignalCountsCarryTheRealShareOf5xx(t *testing.T) {
	sql, _ := buildSignalCountsQuery("helios", model.SignalFilter{Range: window})
	if !strings.Contains(sql, "http_status_code >= 500") {
		t.Fatalf("the 5xx count is missing:\n%s", sql)
	}
}

func TestAsFraction(t *testing.T) {
	if got := asFraction(94); got != 0.94 {
		t.Errorf("asFraction(94) = %v, want 0.94", got)
	}
	if got := asFraction(0.5); got != 0.5 {
		t.Errorf("asFraction(0.5) = %v", got)
	}
	// A broken exporter is still bounded rather than propagated.
	if got := asFraction(400); got != 1 {
		t.Errorf("asFraction(400) = %v, want it clamped", got)
	}
	if got := asFraction(-1); got != 0 {
		t.Errorf("asFraction(-1) = %v, want it clamped", got)
	}
}

func TestAppendCappedIsBoundedAndDistinct(t *testing.T) {
	got := appendCapped([]string{"a"}, []string{"a", "b", "c", "d", "e", "f"}, 3)
	if len(got) != 3 {
		t.Fatalf("%#v, want three", got)
	}
	seen := map[string]bool{}
	for _, v := range got {
		if seen[v] {
			t.Fatalf("duplicate %q in %#v", v, got)
		}
		seen[v] = true
	}
}

func TestSpanKindOf(t *testing.T) {
	if got := spanKindOf("client"); got != model.KindClient {
		t.Fatalf("spanKindOf(client) = %v", got)
	}
	if got := spanKindOf("nonsense"); got != model.KindUnspecified {
		t.Fatalf("an unknown kind became %v", got)
	}
}

func TestBoundedLimits(t *testing.T) {
	if boundedIssueLimit(0) != defaultIssueLimit || boundedIssueLimit(10_000) != maxIssueLimit {
		t.Fatal("the issue limit is not bounded")
	}
	if boundedEventLimit(0) != defaultEventLimit || boundedEventLimit(10_000) != maxEventLimit {
		t.Fatal("the event limit is not bounded")
	}
}

// A blast radius's request count is what was asked of the services in it,
// consumed messages included, as everywhere else that counts a service's work.
func TestSignalCountsCountConsumedMessagesAsRequests(t *testing.T) {
	sql := mustSQL(buildSignalCountsQuery("helios", model.SignalFilter{Range: window}))
	if !strings.Contains(sql, "countIf(span_kind IN ('server', 'consumer'))") {
		t.Errorf("requests leave consumed messages out\n%s", sql)
	}
}

func mustSQL(sql string, _ []any) string { return sql }
