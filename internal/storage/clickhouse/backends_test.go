package clickhouse

import (
	"fmt"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildBackendsQuery_RanksByTimeSpentWaiting(t *testing.T) {
	sql, args := buildBackendsQuery("helios", model.BackendFilter{Range: window})
	assertBindable(t, sql, args)

	// A 2ms cache read taken a million times costs more than a 4s report taken
	// twice, and only the total says so. Ranking by latency would put the
	// report first and the thing actually costing the estate its afternoon
	// twentieth.
	if !strings.Contains(sql, "ORDER BY total_ns DESC") {
		t.Errorf("backends are not ranked by the time spent on them:\n%s", sql)
	}
	if !strings.Contains(sql, "service_edges_1m") {
		t.Errorf("backends are measured from something other than the edges the map draws:\n%s", sql)
	}
}

func TestBuildBackendsQuery_ScopesTheCallerNotTheBackend(t *testing.T) {
	sql, _ := buildBackendsQuery("helios", model.BackendFilter{
		Range: window, AllowedServices: []string{"checkout"},
	})

	// A database has no team. What a scoped caller may see of it is the
	// traffic their own services send it — scoping on the backend's name would
	// either hide it entirely or show them everybody's.
	if !strings.Contains(sql, "client_service IN (?)") {
		t.Errorf("the scope is not on the caller:\n%s", sql)
	}
	if strings.Contains(sql, "server_service IN (?)") {
		t.Errorf("the scope was applied to the backend itself:\n%s", sql)
	}
}

func TestBuildBackendStatementsQuery_CollapsesLiteralsAndReadsOnlyCalls(t *testing.T) {
	sql, args := buildBackendStatementsQuery("helios", model.BackendFilter{
		Range: window, Name: "orders-db", Environment: "production",
	})
	assertBindable(t, sql, args)

	// `WHERE id = 8412` and `WHERE id = 8413` are one statement taken twice.
	// Without collapsing them the page is a thousand rows each taken once,
	// with no total worth ranking.
	if !strings.Contains(sql, "replaceRegexpAll") {
		t.Errorf("statements keep their literals:\n%s", sql)
	}
	// A server span carrying db attributes would be the backend reporting for
	// itself, which backends do not do — it would be something else entirely.
	if !strings.Contains(sql, "span_kind IN ('client', 'producer')") {
		t.Errorf("the statement list is not restricted to calls made to it:\n%s", sql)
	}
	// Named the same way the map and the facets table name it, or the page is
	// about a backend nobody can find.
	if !strings.Contains(sql, "peer_service != ''") {
		t.Errorf("the backend is not resolved the way the graph resolves it:\n%s", sql)
	}
}

func TestBuildBackendStatementsQuery_FallsBackWhenThereIsNoStatement(t *testing.T) {
	sql, _ := buildBackendStatementsQuery("helios", model.BackendFilter{Range: window, Name: "cart-cache"})

	// A Redis GET and a Kafka publish carry no statement. A list that only
	// showed SQL would be empty for half the backends on the page.
	if !strings.Contains(sql, "messaging_operation") || !strings.Contains(sql, "span_name") {
		t.Errorf("a backend with no SQL has nothing to show:\n%s", sql)
	}
}

func TestAttachPreviousBackends_NotCalledThenIsNotZero(t *testing.T) {
	now := []model.Backend{{Name: "orders-db"}, {Name: "new-cache"}}
	attachPreviousBackends(now, []model.Backend{{Name: "orders-db", RED: model.RED{Calls: 10}}})

	if now[0].Previous == nil || now[0].Previous.Calls != 10 {
		t.Errorf("previous = %+v", now[0].Previous)
	}
	if now[1].Previous != nil {
		t.Errorf("a backend first called in this window was compared against zero: %+v", now[1].Previous)
	}
}

func TestBuildBackendsQuery_DoesNotAliasAnAggregateAsItsOwnColumn(t *testing.T) {
	// `sum(calls) AS calls` makes the `calls` inside argMax resolve to the
	// alias, and ClickHouse refuses the query as an aggregate nested in an
	// aggregate. It is a query that only fails against a real server, which is
	// exactly where it did.
	sql, _ := buildBackendsQuery("helios", model.BackendFilter{Range: window})
	if strings.Contains(sql, "AS calls") || strings.Contains(sql, "AS errors") {
		t.Fatalf("an aggregate is aliased as the column argMax reads:\n%s", sql)
	}
}

// A broker's work is publishing and consuming, per topic. Reading producers
// only left fulfilment, which consumes the topic, off its own broker's panel,
// and one row per operation merged every topic into one.
func TestBuildBackendStatementsQuery_ABrokerIsReadPerTopicFromBothEnds(t *testing.T) {
	sql, args := buildBackendStatementsQuery("helios", model.BackendFilter{Range: window, Name: "kafka"})
	assertBindable(t, sql, args)

	for _, want := range []string{
		"span_kind = 'consumer' AND messaging_system != ''",
		"span_attrs['messaging.destination.name']",
		"GROUP BY statement, database",
		// Who sends each statement: "order-api asks this" is the sentence.
		"groupUniqArray(" + fmt.Sprint(maxStatementServices) + ")(toString(service_name)) AS services",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("query is missing %q:\n%s", want, sql)
		}
	}
}
