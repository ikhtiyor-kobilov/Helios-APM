//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/analytics"
	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// Every clause the language has, compiled and run by ClickHouse itself: only
// it can say the generated SQL parses and means what the compiler meant.
func TestQueries_AnalyticsRunsWhatTheLanguageSays(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanup(t, client, service)
	cleanupRollups(t, client, service)

	at := bucketStart()
	var spans []model.Span
	add := func(name string, ms int, tier string, failed bool) {
		status := model.StatusOK
		if failed {
			status = model.StatusError
		}
		s := serverSpanAt(service, at.Add(time.Duration(len(spans))*time.Second), uniqueTraceID(t), 1, uint64(ms)*1e6, status)
		s.Name = name
		s.Attributes = map[string]string{"customer.tier": tier, "enduser.id": "u" + tier}
		spans = append(spans, s)
	}
	add("POST /checkout/1", 100, "gold", false)
	add("POST /checkout/2", 300, "gold", true)
	add("POST /checkout/3", 200, "silver", false)
	add("GET /cart", 50, "gold", false)
	writeSpans(t, client, spans)

	run := func(text string) analytics.Result {
		t.Helper()
		q, err := analytics.Parse(text)
		if err != nil {
			t.Fatalf("Parse(%q): %v", text, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		window := testRange(at)
		res, err := chstore.NewQueries(client).Analytics(ctx, q, analytics.Filter{
			From: window.From, To: window.To, AllowedServices: []string{service}, UserAttributes: model.DefaultUserAttributes,
		})
		if err != nil {
			t.Fatalf("Analytics(%q): %v", text, err)
		}
		return res
	}

	grouped := run(`SELECT transaction, count(*), avg(duration), uniq(user)
		GROUP BY transaction ORDER BY count(*) DESC`)
	if len(grouped.Rows) != 2 || grouped.Rows[0][0] != "POST /checkout/{id}" || grouped.Rows[0][1] != 3.0 || grouped.Rows[0][2] != 200.0 || grouped.Rows[0][3] != 2.0 {
		t.Errorf("grouped = %+v", grouped.Rows)
	}

	gold := run(`SELECT count(*) WHERE attributes['customer.tier'] = 'gold' AND (status = 'error' OR duration < 60)`)
	if len(gold.Rows) != 1 || gold.Rows[0][0] != 2.0 {
		t.Errorf("gold failures and fast ones = %+v", gold.Rows)
	}

	rows := run(`SELECT * WHERE transaction LIKE 'POST /checkout*' AND NOT attributes['customer.tier'] IN ('silver') LIMIT 1`)
	if len(rows.Rows) != 1 || !rows.Truncated || len(rows.Columns) != len(analytics.StarColumns) {
		t.Errorf("rows = %+v", rows)
	}
	if rows.Rows[0][2] != "POST /checkout/{id}" {
		t.Errorf("newest checkout row = %+v", rows.Rows[0])
	}

	p := run(`SELECT p50(duration), max(duration), min(http_status), sum(duration)`)
	if len(p.Rows) != 1 || p.Rows[0][1] != 300.0 || p.Rows[0][3] != 650.0 {
		t.Errorf("aggregates = %+v", p.Rows)
	}
}
