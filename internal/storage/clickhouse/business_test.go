package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBusinessQueries(t *testing.T) {
	f := model.BusinessFilter{
		Service: "checkout", Range: window, Environment: "prod",
		ValueAttributes: []string{"order.amount", "x'); DROP TABLE spans; --"},
		UserAttributes:  []string{"enduser.id"},
	}
	for name, build := range map[string]func(string, model.BusinessFilter) (string, []any){
		"operations": buildBusinessQuery,
		"total":      buildBusinessTotalQuery,
	} {
		sql, args := build("helios", f)
		if strings.Contains(sql, "DROP TABLE") || strings.Contains(sql, "order.amount") {
			t.Errorf("%s writes an attribute name into the SQL instead of binding it:\n%s", name, sql)
		}
		if strings.Count(sql, "?") != len(args) {
			t.Errorf("%s has %d placeholders for %d args", name, strings.Count(sql, "?"), len(args))
		}
		// The select list's names come first, in the order they are written.
		if len(args) < 4 || args[0] != "enduser.id" || args[1] != "order.amount" || args[3] != model.CurrencyAttribute {
			t.Errorf("%s binds %v", name, args)
		}
	}
}

func TestBusinessQueryWithNoAttributes(t *testing.T) {
	sql, args := buildBusinessQuery("helios", model.BusinessFilter{Service: "s", Range: window})
	if strings.Count(sql, "?") != len(args) || !strings.Contains(sql, "'' AS who") {
		t.Fatalf("sql = %s, args = %v", sql, args)
	}
}
