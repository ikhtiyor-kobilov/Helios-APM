package clickhouse

import (
	"strings"
	"testing"

	"github.com/sirius-io/sirius/internal/model"
)

func TestBuildDatabaseNamesQuery_ReadsOnlyUnnamedCallsOfTheApplication(t *testing.T) {
	sql, args := buildDatabaseNamesQuery("sirius", model.DatabaseNamesFilter{
		Range: window, Environment: "production", Services: []string{"cart", "checkout"},
	})
	assertBindable(t, sql, args)

	for _, want := range []string{
		// Calls made to a database, as the map draws them.
		"span_kind IN ('client', 'producer')",
		// A call with peer.service already has its own node and name.
		"peer_service = ''",
		"db_system != ''",
		"db_name != ''",
		// Keyed by the node the map draws, not the engine: two servers of one
		// engine are two nodes with names of their own.
		peerNameExpr,
		"GROUP BY node",
		// Three is enough to tell "two names" from "more than two".
		"groupUniqArray(3)",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("query is missing %q:\n%s", want, sql)
		}
	}
	for _, service := range []string{"cart", "checkout"} {
		found := false
		for _, arg := range args {
			if arg == service {
				found = true
			}
		}
		if !found {
			t.Errorf("service %q is not bound: %v", service, args)
		}
	}
}

func TestBuildDatabaseNamesQuery_AnEmptyApplicationMatchesNothing(t *testing.T) {
	sql, _ := buildDatabaseNamesQuery("sirius", model.DatabaseNamesFilter{Range: window, Services: []string{}})
	if !strings.Contains(sql, "1 = 0") {
		t.Errorf("an application with no visible services must read no rows:\n%s", sql)
	}
}
