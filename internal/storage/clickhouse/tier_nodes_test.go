package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildTierNodesQuery_OnePassOverTheInstanceRollup(t *testing.T) {
	sql, args := buildTierNodesQuery("helios", model.TierNodesFilter{Range: window, Environment: "prod"})
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "FROM helios.instances_1m") {
		t.Errorf("tier nodes are read from something other than the instance rollup:\n%s", sql)
	}
	if !strings.Contains(sql, "GROUP BY service_name, instance_id") {
		t.Errorf("instances are not graded one by one:\n%s", sql)
	}
	if !strings.Contains(sql, "LIMIT 200000") {
		t.Errorf("the read is not bounded:\n%s", sql)
	}
}

func TestBuildTierNodesQuery_ScopedToNothingSeesNothing(t *testing.T) {
	sql, _ := buildTierNodesQuery("helios", model.TierNodesFilter{Range: window, AllowedServices: []string{}})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("a reader scoped to no services is shown every instance:\n%s", sql)
	}
}
