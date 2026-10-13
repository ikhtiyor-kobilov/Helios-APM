package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestREDPerServiceQuery_OneScanGroupedByService(t *testing.T) {
	sql, args := buildREDPerServiceQuery("helios", model.REDFilter{
		Range: window, Environment: "prod", Step: 5 * time.Minute, AllowedServices: []string{"a", "b", "c"},
	})
	assertBindable(t, sql, args)
	if !strings.Contains(sql, "service_name IN") {
		t.Errorf("not restricted to the services asked for:\n%s", sql)
	}
	if !strings.Contains(sql, "GROUP BY service_name, bucket") || !strings.Contains(sql, "\tservice_name,\n") {
		t.Errorf("not grouped per service:\n%s", sql)
	}
}
