package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/analytics"
	"github.com/helios-io/helios/internal/model"
)

func compile(t *testing.T, text string, f analytics.Filter) (string, []any) {
	t.Helper()
	q, err := analytics.Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}
	if f.From == nil {
		f.From, f.To = window.From, window.To
	}
	sql, args := buildAnalyticsQuery("helios", q, f)
	assertBindable(t, sql, args)
	return sql, args
}

func TestBuildAnalyticsQuery_EveryShapeBinds(t *testing.T) {
	f := analytics.Filter{Environment: "production", AllowedServices: []string{"checkout"}, UserAttributes: model.DefaultUserAttributes}
	for _, text := range []string{
		"SELECT *",
		"SELECT count(*)",
		"SELECT transaction, count(*), p95(duration), uniq(user) WHERE user != '' GROUP BY transaction ORDER BY p95(duration) DESC LIMIT 5",
		"SELECT attributes['tier'], avg(duration) WHERE attributes['tier'] IN ('gold', 'silver') AND NOT status = 'error' GROUP BY attributes['tier']",
		"SELECT * WHERE transaction LIKE 'GET /orders/*' AND (duration >= 250 OR http_status >= 500)",
		"SELECT version, max(duration), min(http_status), sum(duration) GROUP BY version ORDER BY version",
	} {
		compile(t, text, f)
	}
}

// Nothing the query says reaches ClickHouse as text: values are parameters,
// and an attribute key is a parameter too.
func TestBuildAnalyticsQuery_ValuesAreNeverText(t *testing.T) {
	evil := "x'); DROP TABLE helios.spans; --"
	sql, args := compile(t, "SELECT attributes['"+strings.ReplaceAll(evil, "'", "''")+"'] WHERE service = '"+strings.ReplaceAll(evil, "'", "''")+"'", analytics.Filter{})
	if strings.Contains(sql, "DROP") {
		t.Fatalf("query text reached the SQL:\n%s", sql)
	}
	found := 0
	for _, a := range args {
		if a == evil {
			found++
		}
	}
	if found != 2 {
		t.Errorf("the key and the value are not both bound: %v", args)
	}
}

// The scope and the window are the request's: a query cannot drop them.
func TestBuildAnalyticsQuery_TheScopeIsAlwaysApplied(t *testing.T) {
	sql, args := compile(t, "SELECT * WHERE service = 'payment' OR service != 'payment'", analytics.Filter{AllowedServices: []string{"checkout"}})
	if !strings.Contains(sql, "service_name IN (?)") || !strings.Contains(sql, entryPredicate) {
		t.Errorf("the scope or the entry test is missing:\n%s", sql)
	}
	var scoped bool
	for _, a := range args {
		scoped = scoped || a == "checkout"
	}
	if !scoped {
		t.Errorf("the caller's service is not bound: %v", args)
	}

	sql, _ = compile(t, "SELECT *", analytics.Filter{AllowedServices: []string{}})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("a caller scoped to nothing reads something:\n%s", sql)
	}
}

func TestBuildAnalyticsQuery_AsksForOneRowPastTheLimit(t *testing.T) {
	sql, _ := compile(t, "SELECT * LIMIT 20", analytics.Filter{})
	if !strings.Contains(sql, "LIMIT 21") || !strings.Contains(sql, "max_execution_time") {
		t.Errorf("limit or time bound missing:\n%s", sql)
	}
}
