package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildInstancesQuery_PutsTheBrokenOneFirst(t *testing.T) {
	sql, args := buildInstancesQuery("helios", model.InstanceFilter{Range: window, Service: "checkout"})
	assertBindable(t, sql, args)

	// A list of forty pods is opened to find the one that is wrong.
	// Alphabetical order puts the answer in the middle of the page.
	if !strings.Contains(sql, "ORDER BY errors DESC, calls DESC") {
		t.Errorf("instances are not ranked by what is wrong with them:\n%s", sql)
	}
	if !strings.Contains(sql, "instances_1m") {
		t.Errorf("instances are read from something other than their own rollup:\n%s", sql)
	}
}

func TestBuildInstancesQuery_TakesTheVersionItLastReported(t *testing.T) {
	sql, _ := buildInstancesQuery("helios", model.InstanceFilter{Range: window, Service: "checkout"})

	// A pod restarted onto a new build reported both versions inside the
	// window. The one it is running now is the last one it reported, and it is
	// the one a half-applied deploy is spotted by.
	if !strings.Contains(sql, "argMax(toString(service_version), ts)") {
		t.Errorf("the version is not the most recently reported one:\n%s", sql)
	}
}

func TestBuildInstancesQuery_IsAlwaysBounded(t *testing.T) {
	sql, _ := buildInstancesQuery("helios", model.InstanceFilter{
		Range: window, Service: "checkout", Limit: 10_000,
	})
	if !strings.Contains(sql, "LIMIT 500") {
		t.Errorf("an absurd limit is not clamped:\n%s", sql)
	}
}
