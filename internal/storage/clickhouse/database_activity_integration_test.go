//go:build integration

package clickhouse_test

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	collogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/otlp"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// The PostgreSQL receiver's own output, replayed: testdata holds what
// otelcol-contrib 0.130.0 sent from a PostgreSQL 17 with pg_stat_statements
// while one session held a row lock another waited on, a pg_sleep ran and a
// filtered count was repeated thirty times (trimmed to those statements and a
// few of the receiver's own reads). It goes through the same decoder the
// collector uses, so an attribute renamed upstream fails here, not in
// production.
func TestQueries_DatabaseActivityFromTheReceiversOwnEvents(t *testing.T) {
	client := connect(t)
	name := uniqueService(t) + "_db"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".logs DELETE WHERE service_name = ?", name)
	})

	file, err := os.Open("testdata/postgresql-receiver-0.130.0.jsonl")
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	defer file.Close()
	var records []model.LogRecord
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for lines.Scan() {
		var req collogsv1.ExportLogsServiceRequest
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(lines.Bytes(), &req); err != nil {
			t.Fatalf("fixture line: %v", err)
		}
		// The receiver sends no service.name; the resource processor the
		// setup guide prescribes adds it, as here.
		for _, rl := range req.ResourceLogs {
			rl.Resource.Attributes = append(rl.Resource.Attributes, &commonv1.KeyValue{
				Key: "service.name", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: name}},
			})
		}
		records = append(records, otlp.DecodeLogs(req.ResourceLogs)...)
	}
	if len(records) == 0 {
		t.Fatal("the fixture decoded to nothing")
	}
	// Moved to now, keeping their spacing, so they fall inside a window.
	shift := time.Now().Add(-2 * time.Minute).Sub(records[0].Timestamp)
	for i := range records {
		records[i].Timestamp = records[i].Timestamp.Add(shift)
		records[i].ObservedTimestamp = records[i].Timestamp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, records); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	now := time.Now()
	activity, err := chstore.NewQueries(client).DatabaseActivity(ctx, model.DatabaseActivityFilter{
		Range: model.TimeRange{From: now.Add(-time.Hour), To: now.Add(time.Minute)}, Name: name,
	})
	if err != nil {
		t.Fatalf("DatabaseActivity: %v", err)
	}
	if !activity.Collected || activity.Samples == 0 {
		t.Fatalf("activity = %+v", activity)
	}

	waits := map[string]uint64{}
	for _, w := range activity.WaitStates {
		waits[w.Type+"/"+w.Event] = w.Samples
	}
	if waits["Lock/transactionid"] == 0 || waits["Timeout/PgSleep"] == 0 {
		t.Errorf("the lock wait and the sleep are missing: %v", waits)
	}
	if waits["Client/ClientRead"] != 0 {
		t.Errorf("an idle session was counted as waiting: %v", waits)
	}

	var update *model.DBQuery
	for i, q := range activity.Queries {
		if q.Query == "UPDATE orders SET state = ? WHERE id = ?" {
			update = &activity.Queries[i]
		}
		if strings.Contains(q.Query, "pg_stat_") || strings.Contains(q.Query, "pg_catalog.") {
			t.Errorf("the receiver's own read is listed: %q", q.Query)
		}
	}
	if update == nil {
		t.Fatalf("the contended UPDATE is not a top statement: %+v", activity.Queries)
	}
	if update.Calls != 4 || update.TotalMs < 75 || !strings.Contains(update.Plan, "Index Scan") {
		t.Errorf("UPDATE = %+v", *update)
	}
	if update.Wait == nil || update.Wait.Type != "Lock" {
		t.Errorf("the UPDATE's wait is %+v, want the lock it waited on", update.Wait)
	}
}
