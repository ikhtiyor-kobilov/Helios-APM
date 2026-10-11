//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

// The infrastructure page, read back from what the metric writer stored: a
// host from hostmetrics, the service reporting from it, and a container at its
// CPU limit. Scoped to this test's own services so the rest of the database
// does not leak into the assertions.
func TestQueries_InfrastructureReadsHostsAndContainers(t *testing.T) {
	client := connect(t)
	infra := uniqueService(t) + "_infra"
	app := uniqueService(t) + "_app"
	host := uniqueService(t) + "_host"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx, "ALTER TABLE "+client.Database+".metrics DELETE WHERE service_name IN (?, ?)", infra, app)
	})

	at := bucketStart()
	onHost := map[string]string{"host.name": host}
	container := map[string]string{"host.name": host, "container.id": "c1", "container.name": "app.1", "container.image.name": "app:latest"}
	var points []model.MetricPoint
	for i := 0; i < 8; i++ {
		ts := at.Add(time.Duration(i) * 15 * time.Second)
		points = append(points,
			model.MetricPoint{Timestamp: ts, Name: "system.cpu.utilization", Unit: "1", Kind: model.PointGauge,
				ServiceName: infra, DeploymentEnv: "itest", ResourceAttributes: onHost,
				Attributes: map[string]string{"state": "idle", "cpu": "cpu0"}, Value: 0.1},
			model.MetricPoint{Timestamp: ts, Name: "system.memory.utilization", Unit: "1", Kind: model.PointGauge,
				ServiceName: infra, DeploymentEnv: "itest", ResourceAttributes: onHost,
				Attributes: map[string]string{"state": "used"}, Value: 0.5},
			model.MetricPoint{Timestamp: ts, Name: "container.cpu.utilization", Unit: "1", Kind: model.PointGauge,
				ServiceName: app, DeploymentEnv: "itest", ResourceAttributes: container, Value: 74},
			model.MetricPoint{Timestamp: ts, Name: "container.cpu.limit", Unit: "{cpus}", Kind: model.PointGauge,
				ServiceName: app, DeploymentEnv: "itest", ResourceAttributes: container, Value: 0.75},
		)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewMetricWriter(client).WriteMetrics(ctx, points); err != nil {
		t.Fatalf("WriteMetrics: %v", err)
	}

	got, err := chstore.NewQueries(client).Infrastructure(ctx, model.InfrastructureFilter{
		Range: model.TimeRange{From: at, To: at.Add(10 * time.Minute)}, Step: time.Minute,
		AllowedServices: []string{infra, app},
	})
	if err != nil {
		t.Fatalf("Infrastructure: %v", err)
	}

	if len(got.Hosts) != 1 || got.Hosts[0].Name != host {
		t.Fatalf("hosts = %+v", got.Hosts)
	}
	h := got.Hosts[0]
	if h.CPU < 0.85 || h.Memory < 0.45 || !h.Saturated {
		t.Errorf("host = %+v, want 90%% CPU and saturated", h)
	}
	if len(h.Series) == 0 || h.Series[0].CPU < 0.85 {
		t.Errorf("series = %+v", h.Series)
	}
	if len(h.Services) != 1 || h.Services[0] != app {
		t.Errorf("services on the host = %v, want the container's service", h.Services)
	}

	if len(got.Containers) != 1 {
		t.Fatalf("containers = %+v", got.Containers)
	}
	c := got.Containers[0]
	if c.Service != app || c.Name != "app.1" || c.Image != "app:latest" || c.Host != host || !c.Saturated {
		t.Errorf("container = %+v", c)
	}
}
