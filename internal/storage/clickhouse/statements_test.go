package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Both halves of the comparison are scoped: a caller who may see no services
// must not learn a statement from the baseline side of the join either.
func TestStatementShiftsQueryRefusesAnEmptyScopeOnBothSides(t *testing.T) {
	f := model.StatementFilter{
		Range:           window,
		Baseline:        model.TimeRange{From: window.From.Add(-time.Hour), To: window.From},
		SlowFactor:      3,
		AllowedServices: []string{},
	}
	sql, args := buildStatementShiftsQuery("helios", f)
	assertBindable(t, sql, args)
	if n := strings.Count(sql, "1 = 0"); n != 2 {
		t.Fatalf("the empty scope is applied %d times, want once per side:\n%s", n, sql)
	}
}
