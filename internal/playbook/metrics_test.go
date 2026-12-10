package playbook

import "testing"

// exportedNames are metric names an exporter is known to send, with where
// each comes from. A playbook that names a metric nobody sends points the
// reader at an empty chart in the middle of an incident: the storage layer
// matches names exactly, so a near miss is a silent nothing, not an error.
var exportedNames = map[string]string{
	// OpenTelemetry semantic conventions, then collector-contrib receivers.
	"db.client.operation.duration":                    "semconv database",
	"db.client.connection.count":                      "semconv database",
	"db.client.connection.pending_requests":           "semconv database",
	"db.client.connections.usage":                     "OpenTelemetry Java agent, HikariCP (older semconv)",
	"db.client.connections.pending_requests":          "OpenTelemetry Java agent, HikariCP (older semconv)",
	"http.client.request.duration":                    "semconv http",
	"http.server.request.duration":                    "semconv http",
	"rpc.client.duration":                             "semconv rpc",
	"process.memory.usage":                            "semconv process",
	"process.cpu.utilization":                         "semconv process",
	"redis.keyspace.hits":                             "contrib redisreceiver",
	"redis.keyspace.misses":                           "contrib redisreceiver",
	"kafka.consumer_group.lag":                        "contrib kafkametricsreceiver",
	"system.filesystem.usage":                         "contrib hostmetricsreceiver",
	"container.memory.usage.total":                    "contrib docker_stats",
	"container.cpu.utilization":                       "contrib docker_stats",
	"container.cpu.throttling_data.periods":           "contrib docker_stats",
	"container.cpu.throttling_data.throttled_periods": "contrib docker_stats",
}

func TestRelatedMetricsAreNamesExportersSend(t *testing.T) {
	for _, r := range registry {
		for _, name := range r.metrics {
			if _, ok := exportedNames[name]; !ok {
				t.Errorf("%s names %q, which no known exporter sends", r.id, name)
			}
		}
	}
}
