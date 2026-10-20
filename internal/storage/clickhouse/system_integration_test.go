//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/telemetry"
)

// The system health page's ClickHouse section, against a real server: the
// system tables read, and the collector's self-report comes back per stream.
func TestQueries_StorageStatsReadsTheServerAndThePipeline(t *testing.T) {
	client := connect(t)
	instance := uniqueService(t) + "_collector"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".metrics DELETE WHERE service_instance_id = ?", instance)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	at := time.Now().UTC().Add(-time.Minute)
	point := func(name string, value float64, ts time.Time) model.MetricPoint {
		return model.MetricPoint{Timestamp: ts, Name: name, Kind: model.PointGauge, ServiceName: telemetry.SelfServiceName,
			ServiceInstanceID: instance, Attributes: map[string]string{"stream": "spans"}, Value: value}
	}
	if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, []model.MetricPoint{
		point(telemetry.MetricAccepted, 10, at.Add(-time.Minute)),
		point(telemetry.MetricAccepted, 25, at),
		point(telemetry.MetricWALBytes, 4096, at),
	}); err != nil {
		t.Fatalf("WriteMetrics: %v", err)
	}

	stats, err := chstore.NewQueries(client).StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if len(stats.Disks) == 0 || stats.Disks[0].TotalBytes == 0 {
		t.Fatalf("disks = %+v, want the server's disks", stats.Disks)
	}
	if len(stats.Tables) == 0 || stats.ActiveParts == 0 {
		t.Fatalf("tables = %+v, parts = %d, want HELIOS's tables", stats.Tables, stats.ActiveParts)
	}
	var found *model.PipelineStream
	for i := range stats.Pipeline {
		if stats.Pipeline[i].Instance == instance {
			found = &stats.Pipeline[i]
		}
	}
	if found == nil || found.Stream != "spans" {
		t.Fatalf("pipeline = %+v, want this collector's spans stream", stats.Pipeline)
	}
	if found.Values[telemetry.MetricAccepted] != 25 || found.Values[telemetry.MetricWALBytes] != 4096 {
		t.Fatalf("values = %+v, want the latest of each counter", found.Values)
	}
}
