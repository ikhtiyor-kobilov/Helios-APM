package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func testRange() model.TimeRange {
	to := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	return model.TimeRange{From: to.Add(-time.Hour), To: to}
}

func TestBuildLogsQuery_OrdersNewestFirstAndBoundsTheLimit(t *testing.T) {
	sql, args := buildLogsQuery("`helios`", model.LogFilter{Range: testRange()})

	if !strings.Contains(sql, "ORDER BY timestamp DESC") {
		t.Errorf("stream is not newest first:\n%s", sql)
	}
	if got := args[len(args)-1]; got != defaultLogLimit {
		t.Errorf("limit = %v, want the default %d", got, defaultLogLimit)
	}
}

func TestBuildLogsQuery_CursorsPageInBothDirections(t *testing.T) {
	before := time.Date(2026, 9, 4, 11, 30, 0, 0, time.UTC)

	sql, _ := buildLogsQuery("`helios`", model.LogFilter{Range: testRange(), Before: before})
	if !strings.Contains(sql, "timestamp < ?") {
		t.Errorf("Before did not page backwards:\n%s", sql)
	}

	sql, _ = buildLogsQuery("`helios`", model.LogFilter{Range: testRange(), Since: before})
	if !strings.Contains(sql, "timestamp > ?") {
		t.Errorf("Since did not page forwards:\n%s", sql)
	}
}

func TestLogPredicates_SeverityFiltersOnTheBandFloor(t *testing.T) {
	// "warn and above" is a range on the number, not a set of band names: an
	// emitter sending warn3 must still match.
	p := logPredicates(model.LogFilter{Range: testRange(), MinSeverity: model.SeverityWarn})

	if !strings.Contains(p.where(), "severity_number >= ?") {
		t.Fatalf("no severity floor in:\n%s", p.where())
	}
	if !containsArg(p.args, uint8(model.SeverityWarn)) {
		t.Errorf("args %v do not carry the warn floor %d", p.args, model.SeverityWarn)
	}
}

func TestLogPredicates_UnspecifiedSeverityIsNoFilter(t *testing.T) {
	p := logPredicates(model.LogFilter{Range: testRange()})
	if strings.Contains(p.where(), "severity_number") {
		t.Errorf("a zero severity filtered anyway:\n%s", p.where())
	}
}

func TestLogPredicates_EmptyScopeMatchesNothing(t *testing.T) {
	// A principal scoped to no services must see no lines. Skipping the clause
	// would turn "sees nothing" into "sees everything".
	p := logPredicates(model.LogFilter{Range: testRange(), AllowedServices: []string{}})
	if !strings.Contains(p.where(), "1 = 0") {
		t.Errorf("empty scope did not exclude everything:\n%s", p.where())
	}
}

func TestLogPredicates_AttributeOrderIsStable(t *testing.T) {
	f := model.LogFilter{Range: testRange(), Attributes: map[string]string{
		"zone": "a", "pod": "b", "container": "c",
	}}

	first := logPredicates(f).where()
	for i := 0; i < 20; i++ {
		if got := logPredicates(f).where(); got != first {
			t.Fatalf("attribute order changed between builds:\n%s\n---\n%s", first, got)
		}
	}
}

func TestHexOrEmpty_ZeroIdentifierRendersEmpty(t *testing.T) {
	// A line with no trace is the common case; "0000..." in the console would
	// read as a trace that exists.
	if got := hexOrEmpty(make([]byte, 16)); got != "" {
		t.Errorf("hexOrEmpty(zero) = %q, want empty", got)
	}
	if got := hexOrEmpty([]byte{0x01, 0x02}); got != "0102" {
		t.Errorf("hexOrEmpty = %q, want 0102", got)
	}
}

func TestBoundedLogLimit(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{0, defaultLogLimit}, {-1, defaultLogLimit}, {50, 50}, {maxLogLimit + 1, maxLogLimit},
	} {
		if got := boundedLogLimit(tc.in); got != tc.want {
			t.Errorf("boundedLogLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func containsArg(args []any, want any) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
