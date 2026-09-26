package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestRUMQueries(t *testing.T) {
	f := model.RUMFilter{Range: window, Service: "shop-web", Environment: "prod", AllowedServices: []string{"shop-web"}}
	builders := map[string]func(string, model.RUMFilter) (string, []any){
		"apps":     buildRUMAppsQuery,
		"totals":   buildRUMTotalsQuery,
		"pages":    buildRUMPagesQuery,
		"errors":   buildRUMErrorsQuery,
		"browsers": buildRUMBrowsersQuery,
	}
	for name, build := range builders {
		sql, args := build("helios", f)
		if !strings.Contains(sql, "resource_attrs['helios.rum'] = 'true'") {
			t.Errorf("%s reads spans that are not the agent's:\n%s", name, sql)
		}
		if !strings.Contains(sql, "service_name IN (?)") {
			t.Errorf("%s ignores the caller's scope:\n%s", name, sql)
		}
		if strings.Count(sql, "?") != len(args) {
			t.Errorf("%s has %d placeholders for %d args", name, strings.Count(sql, "?"), len(args))
		}
	}
	// A vital nobody reported must come back as a number, not NaN.
	if sql, _ := buildRUMPagesQuery("helios", f); strings.Count(sql, "ifNotFinite(") != 7 {
		t.Errorf("a percentile can come back NaN:\n%s", sql)
	}
	// Load percentiles count full loads only.
	if sql, _ := buildRUMTotalsQuery("helios", f); !strings.Contains(sql, "span_attrs['rum.navigation'] = 'load'") {
		t.Errorf("soft navigations reach the load percentile:\n%s", sql)
	}
}
