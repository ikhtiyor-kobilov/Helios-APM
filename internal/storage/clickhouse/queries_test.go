package clickhouse

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

var window = model.TimeRange{
	From: time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC),
	To:   time.Date(2026, 8, 30, 13, 0, 0, 0, time.UTC),
}

// placeholders counts the bind markers in a statement. Every builder must emit
// exactly as many as it supplies arguments; a mismatch is the failure mode that
// turns an optional filter into a runtime error nobody sees until production.
// placeholders counts the question marks the driver will bind, which is not
// every question mark in the statement: one inside a string literal is passed
// through verbatim, and the statement-shape expression writes several — a
// normalized SQL statement is `WHERE id = ?` by convention.
func placeholders(sql string) int {
	var (
		count    int
		inString bool
	)
	for i := 0; i < len(sql); i++ {
		switch {
		case sql[i] == '\'':
			// A doubled quote is an escaped quote inside a literal, so it
			// leaves the state where it was.
			if inString && i+1 < len(sql) && sql[i+1] == '\'' {
				i++
				continue
			}
			inString = !inString
		case sql[i] == '?' && !inString:
			count++
		}
	}
	return count
}

func assertBindable(t *testing.T, sql string, args []any) {
	t.Helper()
	if got := placeholders(sql); got != len(args) {
		t.Errorf("%d placeholders but %d args\n%s", got, len(args), sql)
	}
}

func TestBuilders_BindEveryPlaceholder(t *testing.T) {
	service := model.ServiceFilter{Range: window}
	serviceEnv := model.ServiceFilter{Range: window, Environment: "production"}

	traceCases := []model.TraceFilter{
		{Range: window},
		{Range: window, Service: "checkout"},
		{Range: window, Operation: "POST /checkout"},
		{Range: window, Environment: "production"},
		{Range: window, MinDurationNS: 500_000_000},
		{Range: window, Status: model.StatusFilterError},
		{Range: window, Status: model.StatusFilterOK},
		{
			Range: window, Service: "checkout", Operation: "POST /checkout",
			Environment: "production", MinDurationNS: 1, Status: model.StatusFilterError, Limit: 10,
		},
	}

	redCases := []model.REDFilter{
		{Range: window, Service: "checkout"},
		{Range: window, Service: "checkout", Operation: "POST /checkout"},
		{Range: window, Service: "checkout", Environment: "production", Kind: "client", Step: 5 * time.Minute},
	}

	t.Run("services", func(t *testing.T) {
		for _, f := range []model.ServiceFilter{service, serviceEnv} {
			sql, args := buildServicesQuery("helios", f)
			assertBindable(t, sql, args)
		}
	})

	t.Run("operations", func(t *testing.T) {
		for _, f := range []model.ServiceFilter{service, serviceEnv} {
			sql, args := buildOperationsQuery("helios", "checkout", f)
			assertBindable(t, sql, args)
		}
	})

	t.Run("dependencies", func(t *testing.T) {
		for _, f := range []model.ServiceFilter{service, serviceEnv} {
			for _, dir := range []direction{downstream, upstream} {
				sql, args := buildDependenciesQuery("helios", "checkout", f, dir)
				assertBindable(t, sql, args)
			}
		}
	})

	t.Run("topology", func(t *testing.T) {
		scoped := model.TopologyFilter{Range: window, AllowedServices: []string{"checkout", "payment"}}
		noneAllowed := model.TopologyFilter{Range: window, AllowedServices: []string{}}
		for _, f := range []model.TopologyFilter{
			{Range: window}, {Range: window, Environment: "production"}, scoped, noneAllowed,
		} {
			namesSQL, namesArgs := buildServiceNamesQuery("helios", f)
			assertBindable(t, namesSQL, namesArgs)
			nodeSQL, nodeArgs := buildServicesQuery("helios", topologyServiceFilter(f))
			assertBindable(t, nodeSQL, nodeArgs)
			edgeSQL, edgeArgs := buildTopologyEdgesQuery("helios", f)
			assertBindable(t, edgeSQL, edgeArgs)
		}
	})

	t.Run("traces", func(t *testing.T) {
		for _, f := range traceCases {
			sql, args := buildTracesQuery("helios", f)
			assertBindable(t, sql, args)
		}
	})

	t.Run("trace spans", func(t *testing.T) {
		sql, args := buildTraceSpansQuery("helios", model.TraceID{1}, window)
		assertBindable(t, sql, args)
	})

	t.Run("linked from", func(t *testing.T) {
		sql, args := buildLinkedFromQuery("helios", model.TraceID{1}, window)
		assertBindable(t, sql, args)
	})

	t.Run("red", func(t *testing.T) {
		for _, f := range redCases {
			sql, args := buildREDQuery("helios", f)
			assertBindable(t, sql, args)
		}
	})

	t.Run("edge red", func(t *testing.T) {
		edgeCases := []model.EdgeREDFilter{
			{Range: window, Client: "payment", Server: "postgres"},
			{Range: window, Client: "payment", Server: "postgres", ConnectionType: "db"},
			{
				Range: window, Client: "payment", Server: "postgres",
				ConnectionType: "db", Environment: "production", Step: 5 * time.Minute,
			},
		}
		for _, f := range edgeCases {
			sql, args := buildEdgeREDQuery("helios", f)
			assertBindable(t, sql, args)
		}
	})
}

// The edge rollup is the only series an uninstrumented dependency has, and it
// is keyed by both ends: reading it with one end unbound would sum every call
// in the system into one line.
func TestParseLinks_PairsTheTwoColumns(t *testing.T) {
	const (
		traceA = "4bf92f3577b34da6a3ce929d0e0e4736"
		spanA  = "00f067aa0ba902b7"
		traceB = "0af7651916cd43dd8448eb211c80319c"
		spanB  = "b7ad6b7169203331"
	)
	got := parseLinks([]string{traceA, traceB}, []string{spanA, spanB})
	if len(got) != 2 {
		t.Fatalf("got %d links, want 2", len(got))
	}
	if got[0].TraceID.String() != traceA || got[0].SpanID.String() != spanA {
		t.Errorf("first link = %s/%s", got[0].TraceID, got[0].SpanID)
	}
	if got[1].TraceID.String() != traceB || got[1].SpanID.String() != spanB {
		t.Errorf("second link = %s/%s", got[1].TraceID, got[1].SpanID)
	}
}

// A link to nowhere is worse than none: the page would offer a trace that
// cannot be opened.
func TestParseLinks_DropsWhatCannotBeFollowed(t *testing.T) {
	const span = "00f067aa0ba902b7"
	cases := map[string][2][]string{
		"no links":         {nil, nil},
		"columns disagree": {{"4bf92f3577b34da6a3ce929d0e0e4736"}, nil},
		"zero trace id":    {{"00000000000000000000000000000000"}, {span}},
		"not hex":          {{"not-a-trace-id-at-all-not-at-all"}, {span}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := parseLinks(c[0], c[1]); got != nil {
				t.Errorf("parseLinks = %+v, want nil", got)
			}
		})
	}
}

func TestBuildLinkedFromQuery_LooksOnlyOutsideTheTraceAndInsideTheWindow(t *testing.T) {
	sql, args := buildLinkedFromQuery("helios", model.TraceID{1}, window)
	for _, want := range []string{"has(link_trace_id, toFixedString(?, 16))", "indexOf(link_trace_id, toFixedString(?, 16))", "trace_id != ?", "timestamp >= fromUnixTimestamp64Nano(?)", "LIMIT ?"} {
		if !strings.Contains(sql, want) {
			t.Errorf("query is missing %q:\n%s", want, sql)
		}
	}
	if args[1] != window.From.UnixNano() || args[2] != window.To.UnixNano() {
		t.Errorf("window bound as %v..%v, want nanoseconds", args[1], args[2])
	}
	if args[len(args)-1] != maxLinkedFrom {
		t.Errorf("limit = %v, want %d", args[len(args)-1], maxLinkedFrom)
	}
}

func TestBuildEdgeREDQuery_BindsBothEndsOfTheCall(t *testing.T) {
	sql, args := buildEdgeREDQuery("helios", model.EdgeREDFilter{
		Range: window, Client: "payment", Server: "postgres",
	})
	assertBindable(t, sql, args)

	for _, want := range []string{"client_service = ?", "server_service = ?", "service_edges_1m"} {
		if !strings.Contains(sql, want) {
			t.Errorf("query is missing %q\n%s", want, sql)
		}
	}
}

func TestBuildTracesQuery_OmitsFiltersThatWereNotAsked(t *testing.T) {
	sql, _ := buildTracesQuery("helios", model.TraceFilter{Range: window})

	for _, unwanted := range []string{"has(services", "root_operation =", "duration_ns >=", "error_count > 0", "error_count = 0"} {
		if strings.Contains(sql, unwanted) {
			t.Errorf("empty filter still produced %q\n%s", unwanted, sql)
		}
	}
}

func TestBuildTracesQuery_AttributesSelectTracesWithAMatchingSpan(t *testing.T) {
	f := model.TraceFilter{Range: window, Attributes: map[string]string{"user.id": "42", "tenant": "acme"}}
	sql, args := buildTracesQuery("helios", f)
	assertBindable(t, sql, args)

	// One subquery over spans, keys in a fixed order, and before the GROUP BY:
	// it narrows which trace ids are read rather than filtering the groups.
	sub := strings.Index(sql, "t.trace_id IN (SELECT trace_id FROM helios.spans")
	if sub < 0 || sub > strings.Index(sql, "GROUP BY") {
		t.Fatalf("no span subquery ahead of the grouping\n%s", sql)
	}
	if strings.Index(sql, "span_attrs[?] = ?") < 0 || strings.Count(sql, "span_attrs[?] = ?") != 2 {
		t.Errorf("want one span_attrs predicate per attribute\n%s", sql)
	}
	if strings.Count(sql, "resource_attrs[?] = ?") != 2 {
		t.Errorf("want each attribute read from the resource too\n%s", sql)
	}
	if fmt.Sprint(args[4:12]) != "[tenant acme tenant acme user.id 42 user.id 42]" {
		t.Errorf("args = %v, want the attributes sorted by key after both windows", args)
	}
}

func TestBuildTracesQuery_KeywordsMatchAnySpanText(t *testing.T) {
	f := model.TraceFilter{Range: window, Keywords: []string{"SET", "checkout"}}
	sql, args := buildTracesQuery("helios", f)
	assertBindable(t, sql, args)

	// One subquery per word: the words may sit on different spans of the
	// trace (the route on the root, the statement on a child).
	if n := strings.Count(sql, "t.trace_id IN (SELECT trace_id FROM helios.spans"); n != 2 {
		t.Fatalf("want one span subquery per keyword, got %d\n%s", n, sql)
	}
	if !strings.Contains(sql, "positionCaseInsensitiveUTF8(") || !strings.Contains(sql, "db_statement") {
		t.Errorf("keyword is not searched case-insensitively in the span text\n%s", sql)
	}
	if a := fmt.Sprint(args); !strings.Contains(a, "SET") || !strings.Contains(a, "checkout") {
		t.Errorf("args = %v, want both keywords bound", args)
	}
}

func TestBuildTracesQuery_StatusSelectsTheRightSide(t *testing.T) {
	errored, _ := buildTracesQuery("helios", model.TraceFilter{Range: window, Status: model.StatusFilterError})
	if !strings.Contains(errored, "error_count > 0") {
		t.Errorf("error filter missing\n%s", errored)
	}

	ok, _ := buildTracesQuery("helios", model.TraceFilter{Range: window, Status: model.StatusFilterOK})
	if !strings.Contains(ok, "error_count = 0") {
		t.Errorf("ok filter missing\n%s", ok)
	}
}

// The trace list is a list, not an export. An unbounded LIMIT would let one
// request pull a week of traces through the API process.
func TestTraceFilter_LimitIsAlwaysBounded(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want int
	}{
		{"unset gets a default", 0, defaultTraceLimit},
		{"negative gets a default", -5, defaultTraceLimit},
		{"in range is kept", 25, 25},
		{"above the cap is clamped", 100000, maxTraceLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := boundedLimit(tt.in); got != tt.want {
				t.Errorf("boundedLimit(%d) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

// service_ops_1m is minute-grained. A step finer than that cannot add
// information, it only multiplies the number of empty buckets.
func TestREDStep_SnapsToTheRollupGrain(t *testing.T) {
	tests := []struct {
		name string
		in   time.Duration
		want time.Duration
	}{
		{"unset becomes one minute", 0, time.Minute},
		{"below the grain is raised", 5 * time.Second, time.Minute},
		{"a whole number of minutes is kept", 5 * time.Minute, 5 * time.Minute},
		{"a partial minute is rounded down to whole minutes", 150 * time.Second, 2 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := boundedStep(tt.in); got != tt.want {
				t.Errorf("boundedStep(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestBuildREDQuery_DefaultsToEntryPointSpans(t *testing.T) {
	sql, args := buildREDQuery("helios", model.REDFilter{Range: window, Service: "checkout"})
	assertBindable(t, sql, args)

	// A queue worker's throughput is the messages it consumed: with server
	// spans alone, its latency baseline would read an empty series.
	if !strings.Contains(sql, "span_kind IN ('server', 'consumer')") {
		t.Errorf("a service's throughput is its inbound calls and consumed messages\n%s", sql)
	}
	for _, a := range args {
		if a == "server" {
			t.Errorf("no kind was asked for, yet one was bound\n%v", args)
		}
	}
}

func TestBuildREDQuery_AnExplicitKindIsExact(t *testing.T) {
	sql, args := buildREDQuery("helios", model.REDFilter{Range: window, Service: "checkout", Kind: "client"})
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "span_kind = ?") || strings.Contains(sql, "'consumer'") {
		t.Errorf("an explicit kind must filter on that kind alone\n%s", sql)
	}
}

// TestServiceListsCountConsumers: a service whose only work is consuming
// messages (a queue worker, a scheduler's job) must be listed, or neither the
// console nor the alert evaluator, which reads the same list, ever sees it.
func TestServiceListsCountConsumers(t *testing.T) {
	services, _ := buildServicesQuery("helios", model.ServiceFilter{Range: window})
	names, _ := buildServiceNamesQuery("helios", model.TopologyFilter{Range: window})
	for name, sql := range map[string]string{"services": services, "service names": names} {
		if !strings.Contains(sql, "span_kind IN ('server', 'consumer')") {
			t.Errorf("%s query leaves consumer-only services out\n%s", name, sql)
		}
	}
}

func TestBuildersQualifyTheDatabase(t *testing.T) {
	sql, _ := buildServicesQuery("other_db", model.ServiceFilter{Range: window})
	if !strings.Contains(sql, "other_db") {
		t.Errorf("query ignores the configured database\n%s", sql)
	}
}

// TestScopePredicates pins the generated SQL, because the difference between
// "no scope" and "scoped to nothing" is the difference between a caller who
// sees everything and one who sees nothing.
func TestScopePredicates(t *testing.T) {
	t.Run("nil adds no predicate", func(t *testing.T) {
		sql, args := buildServicesQuery("helios", model.ServiceFilter{Range: window})
		if strings.Contains(sql, "service_name IN") {
			t.Fatalf("an unscoped caller must add no predicate:\n%s", sql)
		}
		if strings.Contains(sql, "1 = 0") {
			t.Fatalf("an unscoped caller must not be filtered to nothing:\n%s", sql)
		}
		_ = args
	})

	t.Run("a list becomes an IN clause", func(t *testing.T) {
		sql, args := buildServicesQuery("helios", model.ServiceFilter{
			Range: window, AllowedServices: []string{"checkout", "payment"},
		})
		if !strings.Contains(sql, "service_name IN (?, ?)") {
			t.Fatalf("scope did not reach the SQL:\n%s", sql)
		}
		var found int
		for _, a := range args {
			if a == "checkout" || a == "payment" {
				found++
			}
		}
		if found != 2 {
			t.Fatalf("args = %v, want both service names bound", args)
		}
	})

	t.Run("empty matches nothing", func(t *testing.T) {
		sql, _ := buildServicesQuery("helios", model.ServiceFilter{
			Range: window, AllowedServices: []string{},
		})
		if !strings.Contains(sql, "1 = 0") {
			t.Fatalf("a caller scoped to no services must match no rows:\n%s", sql)
		}
	})

	t.Run("a trace overlaps rather than being contained", func(t *testing.T) {
		sql, _ := buildTracesQuery("helios", model.TraceFilter{
			Range: window, AllowedServices: []string{"checkout"},
		})
		if !strings.Contains(sql, "hasAny(services, [?])") {
			t.Fatalf("a trace spans services, so the test is overlap:\n%s", sql)
		}
	})

	t.Run("both ends of an edge are scoped", func(t *testing.T) {
		sql, _ := buildTopologyEdgesQuery("helios", model.TopologyFilter{
			Range: window, AllowedServices: []string{"checkout"},
		})
		if !strings.Contains(sql, "client_service IN (?)") || !strings.Contains(sql, "server_service IN (?)") {
			t.Fatalf("an edge with one end outside the scope names a service the caller may not know exists:\n%s", sql)
		}
	})
}

func TestVisibleEdges(t *testing.T) {
	edge := func(client, server string) model.TopologyEdge {
		return model.TopologyEdge{Client: client, Server: server}
	}
	services := set("checkout", "payment", "billing")

	t.Run("an unrestricted caller keeps every edge", func(t *testing.T) {
		edges := []model.TopologyEdge{edge("checkout", "billing"), edge("checkout", "postgres")}
		if got := visibleEdges(edges, nil, services); len(got) != 2 {
			t.Fatalf("kept %d of 2 edges", len(got))
		}
	})

	t.Run("infrastructure stays", func(t *testing.T) {
		// A scoped viewer who cannot see the database their own service calls
		// is reading a map that lies about what that service depends on.
		edges := []model.TopologyEdge{edge("checkout", "postgres")}
		if got := visibleEdges(edges, set("checkout"), services); len(got) != 1 {
			t.Fatalf("the database a permitted service calls was dropped")
		}
	})

	t.Run("a service outside the scope is dropped from both ends", func(t *testing.T) {
		edges := []model.TopologyEdge{
			edge("checkout", "billing"),
			edge("billing", "checkout"),
			edge("checkout", "payment"),
		}
		got := visibleEdges(edges, set("checkout", "payment"), services)
		if len(got) != 1 || got[0].Server != "payment" {
			t.Fatalf("kept %+v; only the edge with both ends in scope may survive", got)
		}
	})

	t.Run("a caller scoped to nothing sees nothing", func(t *testing.T) {
		edges := []model.TopologyEdge{edge("checkout", "postgres")}
		if got := visibleEdges(edges, set(), services); len(got) != 0 {
			t.Fatalf("kept %+v for a caller scoped to no services", got)
		}
	})
}

func set(names ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, n := range names {
		out[n] = struct{}{}
	}
	return out
}

func TestAttachPrevious(t *testing.T) {
	red := func(calls, errs uint64) model.RED {
		return model.NewRED(calls, errs, model.Quantiles{P99: 100}, time.Minute)
	}

	t.Run("nodes are matched by name", func(t *testing.T) {
		nodes := []model.TopologyNode{
			{Name: "checkout", RED: red(100, 5)},
			{Name: "payment", RED: red(50, 0)},
		}
		attachPreviousNodes(nodes, []model.ServiceSummary{{Name: "checkout", RED: red(80, 0)}})

		if nodes[0].Previous == nil || nodes[0].Previous.Calls != 80 {
			t.Fatalf("checkout.Previous = %+v", nodes[0].Previous)
		}
		// A service that reported nothing before is not a service that was
		// healthy before; saying so would invent a baseline nobody measured.
		if nodes[1].Previous != nil {
			t.Errorf("payment.Previous = %+v, want nil", nodes[1].Previous)
		}
	})

	t.Run("edges are matched by both ends and the connection type", func(t *testing.T) {
		edges := []model.TopologyEdge{
			{Client: "checkout", Server: "postgres", ConnectionType: "db", RED: red(10, 1)},
			{Client: "checkout", Server: "postgres", ConnectionType: "http", RED: red(10, 0)},
		}
		attachPreviousEdges(edges, []model.TopologyEdge{
			{Client: "checkout", Server: "postgres", ConnectionType: "db", RED: red(7, 0), TimeoutRate: 0.5},
		})

		if edges[0].Previous == nil || edges[0].Previous.Calls != 7 {
			t.Fatalf("the db edge kept %+v", edges[0].Previous)
		}
		if edges[1].Previous != nil {
			t.Errorf("the http edge took the db edge's history: %+v", edges[1].Previous)
		}
	})
}

func TestInfrastructureNodes(t *testing.T) {
	was := func(calls uint64) *model.RED {
		red := model.NewRED(calls, 0, model.Quantiles{P99: 50}, time.Minute)
		return &red
	}
	edges := []model.TopologyEdge{
		{Client: "checkout", Server: "postgres", ConnectionType: "db",
			RED: model.NewRED(100, 2, model.Quantiles{P99: 300}, time.Minute), Previous: was(60)},
		{Client: "payment", Server: "postgres", ConnectionType: "db",
			RED: model.NewRED(40, 1, model.Quantiles{P99: 900}, time.Minute), Previous: was(30)},
		{Client: "checkout", Server: "payment", ConnectionType: "http",
			RED: model.NewRED(10, 0, model.Quantiles{P99: 20}, time.Minute)},
	}
	nodes := infrastructureNodes(edges, set("checkout", "payment"), time.Minute)

	if len(nodes) != 1 || nodes[0].Name != "postgres" {
		t.Fatalf("nodes = %+v; only the endpoint with no rollup of its own is infrastructure", nodes)
	}
	node := nodes[0]
	if node.Calls != 140 || node.Errors != 3 {
		t.Errorf("postgres = %d calls / %d errors, want the sum of the calls made to it", node.Calls, node.Errors)
	}
	// The worst caller's tail, not an average of the two: the point of the
	// number is that somebody is waiting that long.
	if node.Latency.P99 != 900 {
		t.Errorf("p99 = %d, want the slowest edge's", node.Latency.P99)
	}
	if node.Previous == nil || node.Previous.Calls != 90 {
		t.Fatalf("postgres.Previous = %+v, want the sum of its edges' histories", node.Previous)
	}
}

func TestInfrastructureNodes_NoHistoryIsNotZeroHistory(t *testing.T) {
	edges := []model.TopologyEdge{
		{Client: "checkout", Server: "redis", ConnectionType: "cache",
			RED: model.NewRED(5, 0, model.Quantiles{}, time.Minute)},
	}
	nodes := infrastructureNodes(edges, set("checkout"), time.Minute)
	if len(nodes) != 1 {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[0].Previous != nil {
		t.Errorf("Previous = %+v; no edge to it reported before, so it has no baseline", nodes[0].Previous)
	}
}

// An edge's calls are graded the way a transaction's are: each call against
// the edge's own median over the week before, read from the rollup, and the
// calls themselves from the raw table, keyed by both ends.
func TestBuildEdgeGradesQuery_GradesEachCallAgainstTheEdgesWeek(t *testing.T) {
	sql, args := buildEdgeGradesQuery("helios", model.EdgeREDFilter{
		Range: window, Client: "payment", Server: "postgres", Environment: "production",
	})
	assertBindable(t, sql, args)

	for _, want := range []string{
		"FROM helios.service_edges_1m",
		"FROM helios.service_edges_raw",
		"quantilesTDigestMerge(0.5, 0.9, 0.95, 0.99)(duration_quantiles)[1]",
		"ifNotFinite",
		"WITH ifNull((",
		"countIf(is_error)",
		"countIf(NOT is_error AND baseline > 0 AND duration_ns > 10 * baseline)",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("query is missing %q\n%s", want, sql)
		}
	}
	// Both halves are bound to both ends of the call.
	if n := strings.Count(sql, "client_service = ?"); n != 2 {
		t.Errorf("client bound %d times, want 2\n%s", n, sql)
	}
	weekBefore := false
	for _, arg := range args {
		if at, ok := arg.(time.Time); ok && at.Equal(window.From.Add(-requestBaselineWindow)) {
			weekBefore = true
		}
	}
	if !weekBefore {
		t.Errorf("the baseline is not the week before the window: %v", args)
	}
}

func TestBuildServiceTrendsQuery_BucketsTheListsOwnCalls(t *testing.T) {
	sql, args := buildServiceTrendsQuery("helios", model.ServiceTrendFilter{
		ServiceFilter: model.ServiceFilter{Range: window, Environment: "prod"},
		Step:          90 * time.Second,
	})
	assertBindable(t, sql, args)

	// The rows must add up to the list's numbers, which count only the work
	// asked of each service.
	if !strings.Contains(sql, "span_kind IN ('server', 'consumer')") {
		t.Errorf("a trend must count what the list counts\n%s", sql)
	}
	if !strings.Contains(sql, "GROUP BY service_name, bucket") || !strings.Contains(sql, "ORDER BY service_name, bucket") {
		t.Errorf("rows must come grouped and ordered by service, then time\n%s", sql)
	}
	// A step under the rollup's grain, or off it, is rounded to it: 90s is one
	// minute's buckets, bound twice for the intDiv.
	if args[0] != int64(60) || args[1] != int64(60) {
		t.Errorf("step args = %v %v, want 60 60", args[0], args[1])
	}
	if !strings.Contains(sql, fmt.Sprintf("LIMIT %d", maxTrendPoints)) {
		t.Errorf("an unbounded trend read\n%s", sql)
	}
}

func TestBuildServiceTrendsQuery_KeepsTheCallersScope(t *testing.T) {
	sql, args := buildServiceTrendsQuery("helios", model.ServiceTrendFilter{
		ServiceFilter: model.ServiceFilter{Range: window, AllowedServices: []string{"checkout"}},
		Step:          time.Minute,
	})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "service_name IN") {
		t.Errorf("a scoped caller's trends must be limited to their services\n%s", sql)
	}
}

func TestBuildTracesQuery_OrderIsNewestUnlessSlowestWasAsked(t *testing.T) {
	newest, _ := buildTracesQuery("helios", model.TraceFilter{Range: window})
	if !strings.Contains(newest, "ORDER BY trace_start DESC") {
		t.Errorf("default order is not newest first\n%s", newest)
	}

	slowest, args := buildTracesQuery("helios", model.TraceFilter{Range: window, Order: model.TraceOrderDuration})
	assertBindable(t, slowest, args)
	// Ties by recency, so the same slow plateau lists its newest first.
	if !strings.Contains(slowest, "ORDER BY duration_ns DESC, trace_start DESC") {
		t.Errorf("slowest order missing\n%s", slowest)
	}
}
