package clickhouse

import (
	"testing"

	"github.com/sirius-io/sirius/internal/model"
)

func TestDatabaseActivityBuilders_BindEveryPlaceholder(t *testing.T) {
	for _, f := range []model.DatabaseActivityFilter{
		{Range: window, Name: "orders-db"},
		{Range: window, Name: "orders-db", Environment: "production", Limit: 500},
	} {
		for _, build := range []func(string, model.DatabaseActivityFilter) (string, []any){
			buildActivityPresenceQuery, buildWaitStatesQuery, buildTopQueriesQuery,
		} {
			sql, args := build("sirius", f)
			assertBindable(t, sql, args)
		}
		sql, args := buildQueryWaitsQuery("sirius", f, []string{"1", "2"})
		assertBindable(t, sql, args)
	}
}
