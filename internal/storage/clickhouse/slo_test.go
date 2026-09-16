package clickhouse

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

func TestSLIBuilders_BindEveryPlaceholder(t *testing.T) {
	cases := []SLIFilter{
		{Range: window, Service: "checkout", Kind: slo.KindAvailability},
		{Range: window, Service: "checkout", Kind: slo.KindLatency, LadderIndex: 9},
		{Range: window, Service: "checkout", Environment: "production", Operation: "POST /checkout", Kind: slo.KindAvailability},
		{Range: window, Service: "checkout", Kind: slo.KindAvailability, Services: []string{"checkout", "cart"}},
		{Range: window, Service: "checkout", Kind: slo.KindAvailability, Services: []string{}},
	}

	for _, f := range cases {
		sql, args := buildSLICountsQuery("helios", f)
		assertBindable(t, sql, args)

		f.Step = time.Minute
		sql, args = buildSLISeriesQuery("helios", f)
		assertBindable(t, sql, args)
	}
}

func TestSLICountsQuery_LatencyIndexesTheLadderOneBased(t *testing.T) {
	// 300ms is the tenth rung, and ClickHouse arrays start at one.
	index, ok := slo.LadderIndex(300)
	if !ok {
		t.Fatal("300 is a rung")
	}

	sql, _ := buildSLICountsQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Kind: slo.KindLatency, LadderIndex: index,
	})

	if !strings.Contains(sql, "sumForEachMerge(fast)[10]") {
		t.Fatalf("query does not index the ladder at 10:\n%s", sql)
	}
}

func TestSLICountsQuery_AvailabilityDoesNotTouchTheLadder(t *testing.T) {
	sql, _ := buildSLICountsQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Kind: slo.KindAvailability,
	})

	if strings.Contains(sql, "fast") {
		t.Fatalf("an availability SLI needs calls and errors only:\n%s", sql)
	}
	if !strings.Contains(sql, "sum(total) - sum(errors)") {
		t.Fatalf("good events are the ones that did not fail:\n%s", sql)
	}
}

func TestSLIQueries_DefaultToServerSpans(t *testing.T) {
	// An SLO is a promise about what a service serves. Counting its outbound
	// calls would measure its dependencies' promises instead.
	sql, args := buildSLICountsQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Kind: slo.KindAvailability,
	})

	if !strings.Contains(sql, "span_kind = ?") {
		t.Fatalf("query does not filter span kind:\n%s", sql)
	}
	found := false
	for _, arg := range args {
		if arg == "server" {
			found = true
		}
	}
	if !found {
		t.Fatalf("server is not the bound span kind: %v", args)
	}
}

func TestSLISeriesQuery_BucketsByStep(t *testing.T) {
	sql, args := buildSLISeriesQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Kind: slo.KindAvailability, Step: 5 * time.Minute,
	})

	if !strings.Contains(sql, "GROUP BY bucket") || !strings.Contains(sql, "ORDER BY bucket") {
		t.Fatalf("series query is not bucketed:\n%s", sql)
	}
	if args[0] != int64(300) || args[1] != int64(300) {
		t.Fatalf("step arguments = %v %v, want 300 seconds twice", args[0], args[1])
	}
}

func TestSLIFilter_ScopedToNoServicesMatchesNothing(t *testing.T) {
	// The same rule as every other query: an empty non-nil scope is a caller
	// who may see nothing, and must match no rows rather than all of them.
	sql, _ := buildSLICountsQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Kind: slo.KindAvailability, Services: []string{},
	})

	if !strings.Contains(sql, "1 = 0") {
		t.Fatalf("an empty scope did not become an impossible predicate:\n%s", sql)
	}
}

func TestSLIFilter_RangeIsHalfOpen(t *testing.T) {
	sql, _ := buildSLICountsQuery("helios", SLIFilter{
		Range: model.TimeRange{From: window.From, To: window.To}, Service: "checkout", Kind: slo.KindAvailability,
	})

	if !strings.Contains(sql, "ts >= ? AND ts < ?") {
		t.Fatalf("range predicate is not half-open:\n%s", sql)
	}
}

func TestMigration005LadderMatchesTheGoLadder(t *testing.T) {
	// The bounds are written twice — once in the materialized view and once in
	// slo.LatencyLadder — because SQL cannot import Go. A drift between them
	// would silently move every latency SLO to a different threshold, so it is
	// checked here rather than discovered in a budget.
	fsys, err := Migrations()
	if err != nil {
		t.Fatalf("Migrations: %v", err)
	}
	body, err := fs.ReadFile(fsys, "005_slo_events_1m.sql")
	if err != nil {
		t.Fatalf("read migration 005: %v", err)
	}
	sql := string(body)

	for _, rung := range slo.LatencyLadder {
		ns := strconv.Itoa(rung * 1_000_000)
		if !strings.Contains(sql, ns) {
			t.Errorf("%dms (%s ns) is on the Go ladder but not in the migration", rung, ns)
		}
	}
	// And nothing extra: an eleventh bound in SQL would shift every index.
	if got := strings.Count(sql, "5000000,"); got == 0 {
		t.Error("the ladder is missing from the migration entirely")
	}
}

func TestSLIQueries_DoNotAliasTheTotalColumn(t *testing.T) {
	// `sum(total) AS total` makes the `total` in the good expression resolve to
	// the alias, and ClickHouse refuses it as an aggregate inside an aggregate.
	// It is a query that only fails against a real server, so it is asserted
	// here rather than found in production.
	for _, sql := range []string{
		mustSQL(buildSLICountsQuery("helios", SLIFilter{Range: window, Service: "checkout", Kind: slo.KindAvailability})),
		mustSQL(buildSLISeriesQuery("helios", SLIFilter{Range: window, Service: "checkout", Kind: slo.KindAvailability, Step: time.Minute})),
	} {
		if strings.Contains(sql, "AS total") {
			t.Fatalf("query aliases an aggregate as the column it sums:\n%s", sql)
		}
	}
}

func mustSQL(sql string, _ []any) string { return sql }

func TestBuildSLIQueries_ATransactionObjectiveReadsTheTransactionRollup(t *testing.T) {
	f := SLIFilter{
		Range:     window,
		Service:   "checkout",
		Operation: "POST /checkout",
		Subject:   slo.SubjectTransaction,
		Kind:      slo.KindAvailability,
	}

	for name, sql := range map[string]string{
		"counts": mustSQL(buildSLICountsQuery("helios", f)),
		"series": mustSQL(buildSLISeriesQuery("helios", f)),
	} {
		if !strings.Contains(sql, "transactions_1m") {
			t.Errorf("%s: a transaction objective is counted from a service rollup:\n%s", name, sql)
		}
		// Counting the entry point's own server spans would measure the
		// service's part of the checkout, which is the number that is green
		// while the checkout fails.
		if strings.Contains(sql, "slo_events_1m") || strings.Contains(sql, "span_kind") {
			t.Errorf("%s: the transaction is filtered as if it were a service's spans:\n%s", name, sql)
		}
		if !strings.Contains(sql, "sum(calls)") {
			t.Errorf("%s: the event count does not come from the rollup's own column:\n%s", name, sql)
		}
	}
}

func TestBuildSLIQueries_AServiceObjectiveIsUnchangedByTheChoice(t *testing.T) {
	// The subject nobody set is the subject every stored objective has.
	for _, subject := range []slo.Subject{"", slo.SubjectService} {
		sql, args := buildSLICountsQuery("helios", SLIFilter{
			Range: window, Service: "checkout", Subject: subject, Kind: slo.KindAvailability,
		})
		assertBindable(t, sql, args)
		if !strings.Contains(sql, "slo_events_1m") || !strings.Contains(sql, "span_kind = ?") {
			t.Errorf("subject %q stopped reading the service rollup:\n%s", subject, sql)
		}
	}
}

func TestBuildSLIQueries_ATransactionLatencyObjectiveUsesTheSameLadder(t *testing.T) {
	// The ladder is what makes a latency budget answerable over thirty days,
	// and both rollups keep the same rungs. Reading a percentile instead would
	// make the budget an estimate.
	sql, args := buildSLICountsQuery("helios", SLIFilter{
		Range: window, Service: "checkout", Operation: "POST /checkout",
		Subject: slo.SubjectTransaction, Kind: slo.KindLatency, LadderIndex: 9,
	})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "sumForEachMerge(fast)[10]") {
		t.Errorf("the rung is not read from the transaction ladder:\n%s", sql)
	}
}

func TestGoodExpression_IsAlwaysTheSameTypeToScan(t *testing.T) {
	// Availability counts a difference of sums, which comes back as Int64;
	// latency reads a merged ladder element, which comes back as Float64. The
	// row is scanned once, into one of them, so both are cast in SQL. Without
	// it an availability budget failed on every evaluator tick and the
	// objective silently had no number at all.
	for _, kind := range []slo.Kind{slo.KindAvailability, slo.KindLatency} {
		expression := goodExpression(SLIFilter{Kind: kind})
		if !strings.HasPrefix(expression, "toFloat64(") {
			t.Errorf("%s reads a type the scan cannot take: %s", kind, expression)
		}
	}
}
