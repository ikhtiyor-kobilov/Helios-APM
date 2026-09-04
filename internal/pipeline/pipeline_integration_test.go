//go:build integration

package pipeline_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/pipeline"
	chstore "github.com/helios-io/helios/internal/storage/clickhouse"
)

func connect(t *testing.T) *chstore.Client {
	t.Helper()

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := chstore.Connect(ctx, cfg.ClickHouse)
	if err != nil {
		t.Fatalf("connect clickhouse: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func spansFor(t *testing.T, service string, n int) []model.Span {
	t.Helper()
	spans := make([]model.Span, n)
	now := time.Now().UTC()
	for i := range spans {
		spans[i] = model.Span{
			Timestamp:     now,
			ServiceName:   service,
			DeploymentEnv: "itest",
			Name:          fmt.Sprintf("op-%d", i%3),
			Kind:          model.KindServer,
			DurationNS:    uint64(i+1) * 1_000_000,
			StatusCode:    model.StatusOK,
		}
		if _, err := rand.Read(spans[i].TraceID[:]); err != nil {
			t.Fatal(err)
		}
		if _, err := rand.Read(spans[i].SpanID[:]); err != nil {
			t.Fatal(err)
		}
	}
	return spans
}

func countStored(t *testing.T, client *chstore.Client, service string) uint64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var n uint64
	err := client.Conn.QueryRow(ctx,
		fmt.Sprintf("SELECT count() FROM %s.spans WHERE service_name = ?", client.Database),
		service).Scan(&n)
	if err != nil {
		t.Fatalf("count spans: %v", err)
	}
	return n
}

func cleanup(t *testing.T, client *chstore.Client, service string) {
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = client.Conn.Exec(ctx,
			fmt.Sprintf("ALTER TABLE %s.spans DELETE WHERE service_name = ?", client.Database),
			service)
	})
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestPipeline_SpansSurviveTheWAL is the durability claim in one test: spans
// that overflow the ring buffer go to disk, come back on drain, and end up in
// ClickHouse. If this passes, "the WAL replaces Kafka" is true rather than
// aspirational.
func TestPipeline_SpansSurviveTheWAL(t *testing.T) {
	client := connect(t)
	service := fmt.Sprintf("itest_wal_%d", time.Now().UnixNano())
	cleanup(t, client, service)

	wal, err := pipeline.OpenWAL[model.Span](pipeline.WALOptions{
		Dir: t.TempDir(), MaxBytes: 16 << 20, SegmentBytes: 64 << 10,
	})
	if err != nil {
		t.Fatalf("OpenWAL: %v", err)
	}
	defer wal.Close()

	// A buffer of 4 against 40 spans forces 36 of them through the WAL.
	ingress, err := pipeline.NewIngress(pipeline.IngressOptions[model.Span]{Capacity: 4, WAL: wal})
	if err != nil {
		t.Fatalf("NewIngress: %v", err)
	}

	if err := ingress.Push(spansFor(t, service, 40)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if ingress.Stats().Spilled == 0 {
		t.Fatal("nothing spilled to the WAL; the test is not exercising the path it claims to")
	}

	batcher := pipeline.NewBatcher(pipeline.BatcherOptions[model.Span]{
		Ingress: ingress, Sink: pipeline.SinkFunc[model.Span](chstore.NewSpanWriter(client).WriteSpans),
		MaxRecords: 8, MaxDelay: 200 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go batcher.Run(ctx)

	// Drain repeatedly: each pass moves what currently fits.
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = ingress.Drain(ctx)
			}
		}
	}()

	waitFor(t, 30*time.Second, func() bool {
		return countStored(t, client, service) == 40
	}, "all 40 spans to reach ClickHouse")

	if got := batcher.Stats().Lost; got != 0 {
		t.Errorf("Lost = %d, want 0", got)
	}
}

// TestPipeline_SinkOutageDoesNotLoseSpans covers the other direction: the sink
// fails, the batch goes back to the WAL, and a later drain delivers it once the
// sink recovers.
func TestPipeline_SinkOutageDoesNotLoseSpans(t *testing.T) {
	client := connect(t)
	service := fmt.Sprintf("itest_outage_%d", time.Now().UnixNano())
	cleanup(t, client, service)

	wal, err := pipeline.OpenWAL[model.Span](pipeline.WALOptions{
		Dir: t.TempDir(), MaxBytes: 16 << 20, SegmentBytes: 64 << 10,
	})
	if err != nil {
		t.Fatalf("OpenWAL: %v", err)
	}
	defer wal.Close()

	ingress, err := pipeline.NewIngress(pipeline.IngressOptions[model.Span]{Capacity: 64, WAL: wal})
	if err != nil {
		t.Fatalf("NewIngress: %v", err)
	}

	sink := &flakySink{real: chstore.NewSpanWriter(client)}
	sink.fail(true)

	batcher := pipeline.NewBatcher(pipeline.BatcherOptions[model.Span]{
		Ingress: ingress, Sink: sink,
		MaxRecords: 10, MaxDelay: 100 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go batcher.Run(ctx)

	if err := ingress.Push(spansFor(t, service, 10)); err != nil {
		t.Fatalf("Push: %v", err)
	}

	waitFor(t, 10*time.Second, func() bool { return wal.Size() > 0 },
		"the rejected batch to reach the WAL")
	if countStored(t, client, service) != 0 {
		t.Fatal("spans reached ClickHouse while the sink was failing")
	}

	// Sink recovers; the drain loop should deliver what the WAL kept.
	sink.fail(false)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = ingress.Drain(ctx)
			}
		}
	}()

	waitFor(t, 30*time.Second, func() bool {
		return countStored(t, client, service) == 10
	}, "the spans to arrive after the sink recovered")

	if got := batcher.Stats().Lost; got != 0 {
		t.Errorf("Lost = %d, want 0", got)
	}
}
