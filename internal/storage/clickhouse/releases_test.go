package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestReleaseQueries(t *testing.T) {
	f := model.ReleaseFilter{Service: "checkout", Range: window, Environment: "prod"}
	for name, build := range map[string]func(string, model.ReleaseFilter) (string, []any){
		"operations": buildReleasesQuery,
		"totals":     buildReleaseTotalsQuery,
	} {
		sql, args := build("helios", f)
		for _, want := range []string{"FROM helios.service_ops_1m", "service_version", "span_kind IN ('server', 'consumer')", "deployment_env = ?"} {
			if !strings.Contains(sql, want) {
				t.Errorf("%s query is missing %q:\n%s", name, want, sql)
			}
		}
		if strings.Count(sql, "?") != len(args) {
			t.Errorf("%s query has %d placeholders for %d args", name, strings.Count(sql, "?"), len(args))
		}
	}
	if sql, _ := buildReleasesQuery("helios", f); !strings.Contains(sql, "LIMIT 200 BY version") {
		t.Errorf("operations are not bounded per build:\n%s", sql)
	}
}

func TestSortReleasesPutsTheNewestFirst(t *testing.T) {
	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	releases := []model.Release{
		{Version: "v1", FirstSeen: at},
		{Version: "v3", FirstSeen: at.Add(2 * time.Hour)},
		{Version: "v2", FirstSeen: at.Add(time.Hour)},
	}
	sortReleases(releases)
	if releases[0].Version != "v3" || releases[2].Version != "v1" {
		t.Fatalf("order = %v %v %v", releases[0].Version, releases[1].Version, releases[2].Version)
	}
}
