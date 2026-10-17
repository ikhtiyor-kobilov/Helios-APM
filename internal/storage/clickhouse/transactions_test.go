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

func TestBuildTransactionsQuery_ReadsTheRollup(t *testing.T) {
	sql, args := buildTransactionsQuery("helios", model.TransactionFilter{Range: window})
	assertBindable(t, sql, args)

	// The numbers come from the rollup, which is kept for forty-five days.
	// Reading trace_index for them would make a transaction panel that goes
	// blank at the seven-day mark — and an objective cannot be made over a
	// window the measurement does not reach.
	if !strings.Contains(sql, "transactions_1m") {
		t.Errorf("transactions are measured from something other than the rollup:\n%s", sql)
	}
	if strings.Contains(sql, "trace_index") {
		t.Errorf("the measurement still depends on the seven-day trace index:\n%s", sql)
	}
}

func TestBuildTransactionsQuery_BindsEveryFilter(t *testing.T) {
	for _, f := range []model.TransactionFilter{
		{Range: window},
		{Range: window, Environment: "production"},
		{Range: window, Service: "checkout"},
		{Range: window, Environment: "production", Service: "checkout", Limit: 10,
			AllowedServices: []string{"checkout", "payment"}},
	} {
		sql, args := buildTransactionsQuery("helios", f)
		assertBindable(t, sql, args)
	}
}

func TestBuildTransactionsQuery_LeavesOutExcludedTransactions(t *testing.T) {
	rules := []model.TransactionRule{
		{Pattern: "GET /api/health"},
		{Service: "onatili", Pattern: "* /internal/*"},
	}
	sql, args := buildTransactionsQuery("helios", model.TransactionFilter{Range: window, Exclude: rules})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "NOT (name LIKE ?)") {
		t.Errorf("an every-service rule is not applied:\n%s", sql)
	}
	if !strings.Contains(sql, "NOT (service = ? AND name LIKE ?)") {
		t.Errorf("a one-service rule is not scoped to its service:\n%s", sql)
	}
	var sawLike bool
	for _, arg := range args {
		if arg == "% /internal/%" {
			sawLike = true
		}
	}
	if !sawLike {
		t.Errorf("the glob is not bound as a LIKE pattern: %v", args)
	}

	// Asked for by name, a transaction is answered whatever the rules say: its
	// page and an objective made on it still have to read.
	sql, args = buildTransactionsQuery("helios", model.TransactionFilter{Range: window, Name: "GET /api/health", Exclude: rules})
	assertBindable(t, sql, args)
	if strings.Contains(sql, "LIKE") {
		t.Errorf("a lookup by name is filtered by the exclusion rules:\n%s", sql)
	}
}

func TestBuildTransactionsQuery_LimitIsAlwaysBounded(t *testing.T) {
	sql, _ := buildTransactionsQuery("helios", model.TransactionFilter{Range: window, Limit: 10_000})
	if !strings.Contains(sql, "LIMIT 200") {
		t.Errorf("an absurd limit is not clamped:\n%s", sql)
	}
	sql, _ = buildTransactionsQuery("helios", model.TransactionFilter{Range: window})
	if !strings.Contains(sql, "LIMIT 25") {
		t.Errorf("no limit does not fall back to the default:\n%s", sql)
	}
}

func TestBuildTransactionsQuery_ScopesTheEntryPoint(t *testing.T) {
	// Scoped to nothing must match nothing. The empty-but-not-nil slice is a
	// caller with no teams, and treating it as unrestricted would hand them
	// every transaction in the instance.
	sql, _ := buildTransactionsQuery("helios", model.TransactionFilter{
		Range: window, AllowedServices: []string{},
	})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("a caller scoped to nothing sees everything:\n%s", sql)
	}
}

var measured = []model.BusinessTransaction{
	{Service: "checkout", Name: "POST /checkout"},
	{Service: "checkout", Name: "GET /cart"},
	{Service: "search", Name: "GET /search"},
}

func TestBuildTransactionPathsQuery_GroupsByTraceBeforeCounting(t *testing.T) {
	sql, args := buildTransactionPathsQuery("helios", model.TransactionFilter{Range: window}, measured)
	assertBindable(t, sql, args)

	// trace_index merges lazily, so one trace is several rows until it does.
	// Averaging over those rows would report a checkout that arrived in two
	// batches as two shorter checkouts.
	if !strings.Contains(sql, "GROUP BY trace_id") {
		t.Errorf("spans per call is averaged without collapsing a trace first:\n%s", sql)
	}
	if !strings.Contains(sql, "service != ''") {
		t.Errorf("traces with no root span are given a path:\n%s", sql)
	}
}

func TestBuildTransactionPathsQuery_AsksOnlyForWhatWasMeasured(t *testing.T) {
	sql, args := buildTransactionPathsQuery("helios", model.TransactionFilter{Range: window}, measured)
	assertBindable(t, sql, args)

	// Two names, not three: a repeated entry point is bound once, or a hundred
	// transactions of one service would be a hundred identical placeholders.
	if strings.Count(sql, "service IN (?, ?)") != 1 {
		t.Errorf("the entry points are not bound once each:\n%s", sql)
	}
	if strings.Count(sql, "name IN (?, ?, ?)") != 1 {
		t.Errorf("the transaction names are not restricted to the measured ones:\n%s", sql)
	}
}

func TestAttachTransactionPaths_LeavesAnExpiredWindowWithoutAPath(t *testing.T) {
	transactions := []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /checkout"},
		// Measured by the rollup, but older than the trace index keeps: the
		// numbers are real and the path is simply gone.
		{Service: "checkout", Name: "GET /cart"},
	}
	attachTransactionPaths(transactions, map[[2]string]transactionPath{
		{"checkout", "POST /checkout"}: {services: []string{"payment", "checkout"}, spansPerCall: 12},
	}, nil)

	if got := strings.Join(transactions[0].Services, ","); got != "checkout,payment" {
		t.Errorf("services = %q", got)
	}
	if transactions[0].SpansPerCall != 12 {
		t.Errorf("spans per call = %v, want 12", transactions[0].SpansPerCall)
	}
	if transactions[1].Services != nil || transactions[1].SpansPerCall != 0 {
		t.Errorf("a transaction with no trace left was given a path: %+v", transactions[1])
	}
}

func TestAttachTransactionPaths_ScopesThePath(t *testing.T) {
	transactions := []model.BusinessTransaction{{Service: "checkout", Name: "POST /checkout"}}
	attachTransactionPaths(transactions, map[[2]string]transactionPath{
		{"checkout", "POST /checkout"}: {services: []string{"checkout", "payment", "ledger"}},
	}, []string{"checkout", "payment"})

	// The trace crossed a service this caller was never given. The transaction
	// is theirs; the name of that service is not.
	if got := strings.Join(transactions[0].Services, ","); got != "checkout,payment" {
		t.Errorf("services = %q; the path leaks a service out of scope", got)
	}
}

func TestVisibleNames_DropsWhatTheCallerMayNotSee(t *testing.T) {
	got := visibleNames([]string{"payment", "checkout", "secret"}, setOf([]string{"checkout", "payment"}))
	if strings.Join(got, ",") != "checkout,payment" {
		t.Errorf("services = %v; scoped and sorted", got)
	}

	// Nil is an unrestricted caller, who still gets a stable order: the map
	// redraws a transaction's path on every poll.
	all := visibleNames([]string{"payment", "checkout"}, nil)
	if strings.Join(all, ",") != "checkout,payment" {
		t.Errorf("unrestricted services = %v", all)
	}
}

func TestAttachPreviousTransactions_NotSeenIsNotZero(t *testing.T) {
	now := []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /checkout"},
		{Service: "checkout", Name: "GET /cart"},
	}
	attachPreviousTransactions(now, []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /checkout", RED: model.RED{Calls: 100}},
	})

	if now[0].Previous == nil || now[0].Previous.Calls != 100 {
		t.Errorf("previous = %+v, want 100 calls", now[0].Previous)
	}
	if now[1].Previous != nil {
		t.Errorf("previous = %+v; a transaction first seen now has nothing to be worse than", now[1].Previous)
	}
}

func TestTransactionNameExpr_MatchesTheMigrationItIsCopiedFrom(t *testing.T) {
	// The expression names the rows of transactions_1m at insert time and the
	// rows of trace_index at read time. A drift between the two copies would
	// not fail anything: the numbers would be right, the path column would
	// quietly join to nothing, and the panel would say every transaction older
	// than seven days had lost its path.
	fsys, err := Migrations()
	if err != nil {
		t.Fatalf("Migrations: %v", err)
	}
	body, err := fs.ReadFile(fsys, "014_transaction_entry_points.sql")
	if err != nil {
		t.Fatalf("read migration 014: %v", err)
	}

	// Whitespace differs — the migration indents for SQL, the Go const for Go —
	// so compare the parts that carry meaning.
	for _, fragment := range []string{
		"'^[0-9]+$'), '{id}'",
		"'^[0-9a-fA-F]{16,}$'), '{hash}'",
		"splitByChar('/'",
		"arrayStringConcat(arrayMap(part -> multiIf(",
	} {
		normalize := func(s string) string { return strings.Join(strings.Fields(s), " ") }
		if !strings.Contains(normalize(string(body)), normalize(fragment)) {
			t.Errorf("migration 014 does not carry %q", fragment)
		}
		if !strings.Contains(normalize(transactionNameExpr), normalize(fragment)) {
			t.Errorf("transactionNameExpr does not carry %q", fragment)
		}
	}
}

func TestMigration014CountsOnlyEntryPoints(t *testing.T) {
	// A transaction is a request the system was asked to serve. A parentless
	// internal span — Next.js runs middleware in a trace of its own — is not
	// one, and neither is a server span that handed the request on: both were
	// listed as transactions beside the request they belonged to.
	fsys, err := Migrations()
	if err != nil {
		t.Fatalf("Migrations: %v", err)
	}
	body, err := fs.ReadFile(fsys, "014_transaction_entry_points.sql")
	if err != nil {
		t.Fatalf("read migration 014: %v", err)
	}
	sql := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"CREATE MATERIALIZED VIEW IF NOT EXISTS helios.transactions_1m_mv",
		"TRUNCATE TABLE IF EXISTS helios.transactions_1m",
		"INSERT INTO helios.transactions_1m",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("migration 014 does not carry %q", want)
		}
	}
	// The view and the backfill each filter the same way, or the rows written
	// before and after the migration disagree about what a transaction is.
	where := "WHERE empty(parent_span_id) AND span_kind IN ('server', 'consumer') AND span_attrs['next.bubble'] != 'true'"
	if n := strings.Count(sql, where); n != 2 {
		t.Errorf("entry-point filter appears %d times, want 2 (view and backfill):\n%s", n, sql)
	}
}

func TestBuildTransactionPathsQuery_NamesATraceTheWayTheRollupDoes(t *testing.T) {
	sql, args := buildTransactionPathsQuery("helios", model.TransactionFilter{Range: window}, measured)
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "splitByChar('/'") {
		t.Errorf("the trace index is read under raw names, which the rollup no longer uses:\n%s", sql)
	}
	// It is applied to the collapsed trace's operation, not to the raw column:
	// trace_index merges lazily, so `root_operation` is per row and
	// `operation` is per trace, and normalizing the first would run the
	// expression once for every unmerged fragment of every trace.
	if !strings.Contains(sql, "splitByChar('/', operation)") {
		t.Errorf("the name is normalized before the trace is collapsed:\n%s", sql)
	}
}

func TestMigration012LadderMatchesTheGoLadder(t *testing.T) {
	// Same argument as migration 005: the transaction rollup keeps the same
	// rungs, and a transaction latency objective indexes them by position.
	fsys, err := Migrations()
	if err != nil {
		t.Fatalf("Migrations: %v", err)
	}
	for _, name := range []string{"011_transactions_1m.sql", "012_transaction_names.sql", "014_transaction_entry_points.sql"} {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		for _, rung := range slo.LatencyLadder {
			ns := strconv.Itoa(rung * 1_000_000)
			if !strings.Contains(string(body), ns) {
				t.Errorf("%s: %dms (%s ns) is on the Go ladder but not in the migration", name, rung, ns)
			}
		}
	}
}

func TestBuildTransactionBaselinesQuery_ReadsTheWeekBeforeTheWindow(t *testing.T) {
	f := model.TransactionFilter{Range: window, Environment: "production"}
	sql, args := buildTransactionBaselinesQuery("helios", f)
	assertBindable(t, sql, args)

	// The window being graded must not decide its own baseline: a transaction
	// that has been slow all afternoon would then be normal all afternoon.
	from, ok := args[0].(time.Time)
	if !ok {
		t.Fatalf("first argument is %T, not a time", args[0])
	}
	if !from.Equal(window.From.Add(-7 * 24 * time.Hour)) {
		t.Errorf("baseline starts at %v, want a week before the window", from)
	}
	if to, ok := args[1].(time.Time); !ok || !to.Equal(window.From) {
		t.Errorf("baseline ends at %v, want the start of the window", args[1])
	}
	// The median, not the mean and not a percentile further out: the mean is
	// dragged by the very calls this exists to detect, and a p95 baseline
	// defines normal as the slowest twentieth of normal.
	if !strings.Contains(sql, "quantilesTDigestMerge(0.5)(duration_quantiles), 1)") {
		t.Errorf("the baseline is not the median:\n%s", sql)
	}
	// The plural function, because -Merge has to name the aggregate the state
	// was built with: quantileTDigestMerge is a different function, and
	// ClickHouse refuses the state rather than reading it as one.
	if strings.Contains(sql, "quantileTDigestMerge") {
		t.Errorf("the merge does not match the state it reads:\n%s", sql)
	}
}

func TestAttachTransactionHealth_GradesAgainstHistoryWhenThereIsSome(t *testing.T) {
	transactions := []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /checkout", RED: model.RED{
			Calls: 100, Errors: 0, Latency: model.Quantiles{P50: 20e6},
		}},
	}
	key := [2]string{"checkout", "POST /checkout"}
	// Every call finished inside 300ms. Against a 100ms baseline that is
	// normal; against the 20ms median of this window it would not be.
	ladder := make([]uint64, len(slo.LatencyLadder))
	for i, rung := range slo.LatencyLadder {
		if rung >= 300 {
			ladder[i] = 100
		}
	}

	attachTransactionHealth(transactions,
		map[[2]string][]uint64{key: ladder},
		map[[2]string]uint64{key: 100e6}, nil)

	health := transactions[0].Health
	if health == nil {
		t.Fatal("a measured transaction was left ungraded")
	}
	if health.BaselineNs != 100e6 || health.Estimated {
		t.Errorf("graded against %dns (estimated %v), want the week before", health.BaselineNs, health.Estimated)
	}
	if health.Normal != 100 {
		t.Errorf("normal = %d, want 100: 300ms is exactly three times a 100ms baseline", health.Normal)
	}
}

// A transaction with thresholds an operator set is graded against them, not
// against its baseline, and the others are left on their baselines.
func TestAttachTransactionHealth_HonoursStaticThresholds(t *testing.T) {
	transactions := []model.BusinessTransaction{
		{Service: "gateway", Name: "POST /checkout", RED: model.RED{Calls: 100}},
		{Service: "gateway", Name: "GET /cart", RED: model.RED{Calls: 100}},
	}
	// Every call finished inside 300ms and none inside 250ms.
	ladder := make([]uint64, len(slo.LatencyLadder))
	for i, rung := range slo.LatencyLadder {
		if rung >= 300 {
			ladder[i] = 100
		}
	}
	ladders := map[[2]string][]uint64{
		{"gateway", "POST /checkout"}: ladder,
		{"gateway", "GET /cart"}:      ladder,
	}
	baselines := map[[2]string]uint64{
		{"gateway", "POST /checkout"}: 100e6,
		{"gateway", "GET /cart"}:      100e6,
	}
	thresholds := []model.TransactionThresholds{
		{Service: "gateway", Name: "POST /checkout", SlowMs: 200, VerySlowMs: 250, StalledMs: 1000},
	}

	attachTransactionHealth(transactions, ladders, baselines, thresholds)

	checkout, cart := transactions[0].Health, transactions[1].Health
	if !checkout.Static || checkout.Normal != 0 || checkout.VerySlow != 100 {
		t.Errorf("checkout = %+v, want every call very slow against its 250ms threshold", checkout)
	}
	if cart.Static || cart.Normal != 100 {
		t.Errorf("cart = %+v, want it graded against its own baseline", cart)
	}
}

func TestAttachTransactionHealth_SaysWhenItIsGradingSomethingAgainstItself(t *testing.T) {
	transactions := []model.BusinessTransaction{
		{Service: "checkout", Name: "POST /new", RED: model.RED{
			Calls: 10, Latency: model.Quantiles{P50: 50e6},
		}},
	}

	// No baseline: the transaction was first seen in this window.
	attachTransactionHealth(transactions, map[[2]string][]uint64{}, map[[2]string]uint64{}, nil)

	health := transactions[0].Health
	if health == nil || !health.Estimated {
		t.Fatalf("a transaction with no history was graded as if it had some: %+v", health)
	}
	// Its own median is still a usable answer to "how many of these were slow
	// for this transaction", which is worth having on the day it is connected.
	if health.BaselineNs != 50e6 {
		t.Errorf("baseline = %dns, want this window's own median", health.BaselineNs)
	}
}

func TestBuildTransactionBaselinesQuery_ReadsATypeTheScanCanTake(t *testing.T) {
	// A merged t-digest yields Float32. Scanning that into a float64 fails at
	// the driver, which is a 500 on a page rather than a wrong number — but it
	// is a 500 nothing in the test suite could have seen.
	sql, _ := buildTransactionBaselinesQuery("helios", detailFilter2())
	if !strings.Contains(sql, "toFloat64(arrayElement(") {
		t.Errorf("the baseline is read as the float it is not:\n%s", sql)
	}
}

func detailFilter2() model.TransactionFilter {
	return model.TransactionFilter{Range: window, Environment: "production"}
}

func TestBuildTransactionsQuery_NarrowsToAnApplicationWithoutRedacting(t *testing.T) {
	// Services picks the rows — the application's entry points — and leaves
	// AllowedServices, which also redacts each path, to the team scope.
	sql, args := buildTransactionsQuery("helios", model.TransactionFilter{Range: window, Services: []string{"checkout"}})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "service IN (?)") {
		t.Errorf("an application's transactions are not narrowed to its services:\n%s", sql)
	}
	sql, _ = buildTransactionsQuery("helios", model.TransactionFilter{Range: window, Services: []string{}})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("an application with no visible services matched everything:\n%s", sql)
	}
}
