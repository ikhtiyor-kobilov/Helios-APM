//go:build integration

package clickhouse_test

import (
	"context"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func TestQueries_TracesFilterBySpanAttribute(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	acme, other := uniqueTraceID(t), uniqueTraceID(t)
	tagged := serverSpanAt(service, at, acme, 1, 10_000_000, model.StatusOK)
	tagged.Attributes = map[string]string{"tenant": "acme"}
	writeSpans(t, client, []model.Span{tagged, serverSpanAt(service, at.Add(time.Second), other, 1, 10_000_000, model.StatusOK)})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	traces, err := chstore.NewQueries(client).Traces(ctx, model.TraceFilter{
		Range: testRange(at), Service: service, Attributes: map[string]string{"tenant": "acme"},
	})
	if err != nil {
		t.Fatalf("Traces: %v", err)
	}
	if len(traces) != 1 || traces[0].TraceID != acme {
		t.Fatalf("got %d traces, want only %s", len(traces), acme)
	}
}

func TestQueries_NewLogPatternsLeaveOutShapesSeenBefore(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	now := time.Now().UTC().Truncate(time.Minute)

	line := func(at time.Time, body, template string) model.LogRecord {
		return model.LogRecord{
			Timestamp: at, ObservedTimestamp: at, SeverityNumber: model.SeverityError, SeverityText: "ERROR",
			ServiceName: service, DeploymentEnv: "itest", Body: body, PatternTemplate: template,
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{
		line(now.Add(-3*time.Hour), "old failure 1", "old failure <num>"),
		line(now.Add(-5*time.Minute), "old failure 2", "old failure <num>"),
		line(now.Add(-4*time.Minute), "pool exhausted after 30 ms", "pool exhausted after <num> ms"),
	}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	q := chstore.NewQueries(client)
	window := model.TimeRange{From: now.Add(-30 * time.Minute), To: now.Add(time.Minute)}
	patterns, err := q.LogPatterns(ctx, model.LogPatternFilter{
		Range: window, Service: service, Lookback: 24 * time.Hour, MinSeverity: model.SeverityWarn,
	})
	if err != nil {
		t.Fatalf("LogPatterns: %v", err)
	}
	if len(patterns) != 1 || patterns[0].Template != "pool exhausted after <num> ms" {
		t.Fatalf("patterns = %+v, want only the shape first written in the window", patterns)
	}
	if !patterns[0].FirstSeen.Equal(now.Add(-4 * time.Minute)) {
		t.Errorf("first seen = %s, want %s", patterns[0].FirstSeen, now.Add(-4*time.Minute))
	}

	all, err := q.LogPatterns(ctx, model.LogPatternFilter{Range: window, Service: service})
	if err != nil || len(all) != 2 {
		t.Fatalf("without a lookback: %d patterns, %v; want both shapes", len(all), err)
	}
}

// http.route is promoted to its own column at ingest, so it is not in the
// attribute map: the filter has to find it anyway.
func TestQueries_TracesFilterByAPromotedAttribute(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	report, other := uniqueTraceID(t), uniqueTraceID(t)
	routed := serverSpanAt(service, at, report, 1, 10_000_000, model.StatusOK)
	routed.HTTPRoute = "/api/health/report"
	elsewhere := serverSpanAt(service, at.Add(time.Second), other, 1, 10_000_000, model.StatusOK)
	elsewhere.HTTPRoute = "/api/other"
	writeSpans(t, client, []model.Span{routed, elsewhere})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	traces, err := chstore.NewQueries(client).Traces(ctx, model.TraceFilter{
		Range: testRange(at), Service: service, Attributes: map[string]string{"http.route": "/api/health/report"},
	})
	if err != nil {
		t.Fatalf("Traces: %v", err)
	}
	if len(traces) != 1 || traces[0].TraceID != report {
		t.Fatalf("got %d traces, want only %s", len(traces), report)
	}
}

// A resource attribute is filtered on too: prod service.version=17b8df8c
// found no trace while every edgeproof span carried it, because the resource
// is kept in resource_attrs and the filter read only span_attrs.
func TestQueries_TracesFilterByAResourceAttribute(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	cleanupRollups(t, client, service)

	at := bucketStart()
	onPod, elsewhere := uniqueTraceID(t), uniqueTraceID(t)
	a := serverSpanAt(service, at, onPod, 1, 10_000_000, model.StatusOK)
	a.ResourceAttributes = map[string]string{"k8s.pod.name": "checkout-7d9f"}
	b := serverSpanAt(service, at.Add(time.Second), elsewhere, 1, 10_000_000, model.StatusOK)
	b.ResourceAttributes = map[string]string{"k8s.pod.name": "checkout-2ab1"}
	writeSpans(t, client, []model.Span{a, b})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	traces, err := chstore.NewQueries(client).Traces(ctx, model.TraceFilter{
		Range: testRange(at), Service: service, Attributes: map[string]string{"k8s.pod.name": "checkout-7d9f"},
	})
	if err != nil {
		t.Fatalf("Traces: %v", err)
	}
	if len(traces) != 1 || traces[0].TraceID != onPod {
		t.Fatalf("got %d traces, want only %s", len(traces), onPod)
	}
}

// A log filter on a resource key matches too, and excluding it removes the
// line: @host.name read log_attrs only and matched nothing.
func TestQueries_LogsFilterByAResourceAttribute(t *testing.T) {
	client := connect(t)
	service := uniqueService(t)
	now := time.Now().UTC().Truncate(time.Second)

	line := func(at time.Time, body, host string) model.LogRecord {
		return model.LogRecord{
			Timestamp: at, ObservedTimestamp: at, SeverityNumber: model.SeverityError, SeverityText: "ERROR",
			ServiceName: service, DeploymentEnv: "itest", Body: body,
			Attributes: map[string]string{"logger": "app"}, ResourceAttributes: map[string]string{"host.name": host},
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := chstore.NewLogWriter(client).WriteLogs(ctx, []model.LogRecord{
		line(now.Add(-2*time.Minute), "disk full on a", "swarm-1"),
		line(now.Add(-time.Minute), "disk full on b", "swarm-3"),
	}); err != nil {
		t.Fatalf("WriteLogs: %v", err)
	}

	q := chstore.NewQueries(client)
	window := model.TimeRange{From: now.Add(-10 * time.Minute), To: now.Add(time.Minute)}
	on, err := q.Logs(ctx, model.LogFilter{Range: window, Service: service, Attributes: map[string]string{"host.name": "swarm-3"}})
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	if len(on) != 1 || on[0].Body != "disk full on b" {
		t.Fatalf("host.name=swarm-3: %+v, want the one line from it", on)
	}
	off, err := q.Logs(ctx, model.LogFilter{Range: window, Service: service, ExcludeAttributes: map[string]string{"host.name": "swarm-3"}})
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	if len(off) != 1 || off[0].Body != "disk full on a" {
		t.Fatalf("-host.name=swarm-3: %+v, want the other line", off)
	}
	// A line's own attribute still matches as before.
	own, err := q.Logs(ctx, model.LogFilter{Range: window, Service: service, Attributes: map[string]string{"logger": "app"}})
	if err != nil || len(own) != 2 {
		t.Fatalf("logger=app: %d lines, %v; want both", len(own), err)
	}
}
