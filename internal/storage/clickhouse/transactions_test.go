package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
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
