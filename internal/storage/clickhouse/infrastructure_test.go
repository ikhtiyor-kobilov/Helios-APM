package clickhouse

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func infraFilter() model.InfrastructureFilter {
	return model.InfrastructureFilter{Range: window, Environment: "production", AllowedServices: []string{"infra", "checkout"}}
}

func TestInfrastructureQueries_BindAndScope(t *testing.T) {
	builders := map[string]func() (string, []any){
		"host meta":      func() (string, []any) { return buildHostMetaQuery("helios", infraFilter()) },
		"host series":    func() (string, []any) { return buildHostSeriesQuery("helios", infraFilter(), time.Minute) },
		"containers":     func() (string, []any) { return buildContainerQuery("helios", infraFilter()) },
		"container meta": func() (string, []any) { return buildContainerMetaQuery("helios", infraFilter()) },
	}
	for name, build := range builders {
		sql, args := build()
		assertBindable(t, sql, args)
		// Every row is a service's row, and a caller sees only theirs.
		if !strings.Contains(sql, "service_name IN") {
			t.Errorf("%s is not scoped:\n%s", name, sql)
		}
	}
}

func TestHostQueries_NameAHostTheWayTheSaturationReadDoes(t *testing.T) {
	sql, _ := buildHostQuery("helios", model.SignalFilter{Range: window})
	if !strings.Contains(sql, hostExpr) {
		t.Fatalf("buildHostQuery no longer names hosts with hostExpr:\n%s", sql)
	}
	for _, build := range []func() (string, []any){
		func() (string, []any) { return buildHostMetaQuery("helios", infraFilter()) },
		func() (string, []any) { return buildHostSeriesQuery("helios", infraFilter(), time.Minute) },
	} {
		if sql, _ := build(); !strings.Contains(sql, hostExpr) {
			t.Errorf("a host read names hosts differently:\n%s", sql)
		}
	}
}

func TestHostMeta_OnlyListsHostsThatReportedThemselves(t *testing.T) {
	sql, _ := buildHostMetaQuery("helios", infraFilter())
	if !strings.Contains(sql, "HAVING countIf(startsWith(metric_name, 'system.')) > 0") {
		t.Errorf("a service with a host.name would be listed as a host:\n%s", sql)
	}
}

func TestFraction(t *testing.T) {
	for in, want := range map[float64]float64{0.42: 0.42, -0.1: 0, 1.3: 1, math.NaN(): 0} {
		if got := fraction(in); got != want {
			t.Errorf("fraction(%v) = %v, want %v", in, got, want)
		}
	}
}
