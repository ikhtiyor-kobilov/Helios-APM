// Command helios-collector receives OTLP traces and writes them to ClickHouse.
//
// It is a separate process from the API on purpose: ingest must not be slowed
// by query load, and a collector restart must not take the console down.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/otlp"
	"github.com/helios-io/helios/internal/pipeline"
	"github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/telemetry"
)

var version = "dev"

const (
	// drainInterval is how often the WAL is offered back to the ring buffer.
	// It doubles as the retry cadence after a sink outage, which is why it is
	// seconds rather than milliseconds: a failing ClickHouse should be retried
	// steadily, not hammered.
	drainInterval = 5 * time.Second

	statsInterval   = 30 * time.Second
	shutdownTimeout = 30 * time.Second
)

func main() {
	logger := telemetry.NewLogger(os.Getenv("HELIOS_LOG_LEVEL"), os.Getenv("HELIOS_LOG_FORMAT"))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("collector stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("collector stopped cleanly")
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("starting helios-collector",
		"version", version,
		"otlp_grpc", cfg.Collector.OTLPGRPCAddr,
		"otlp_http", cfg.Collector.OTLPHTTPAddr,
		"clickhouse", cfg.ClickHouse.Addr)

	// --- storage ------------------------------------------------------------

	connectCtx, cancelConnect := context.WithTimeout(ctx, 60*time.Second)
	defer cancelConnect()

	chClient, err := clickhouse.Connect(connectCtx, cfg.ClickHouse)
	if err != nil {
		return fmt.Errorf("clickhouse: %w", err)
	}
	defer chClient.Close()

	// --- pipeline -----------------------------------------------------------

	wal, err := pipeline.OpenWAL(pipeline.WALOptions{
		Dir:      cfg.Collector.WALDir,
		MaxBytes: cfg.Collector.WALMaxBytes,
	})
	if err != nil {
		return fmt.Errorf("wal: %w", err)
	}
	defer wal.Close()

	ingress, err := pipeline.NewIngress(pipeline.IngressOptions{
		Capacity: cfg.Collector.RingBufferSize,
		WAL:      wal,
	})
	if err != nil {
		return fmt.Errorf("ingress: %w", err)
	}

	batcher := pipeline.NewBatcher(pipeline.BatcherOptions{
		Ingress:  ingress,
		Sink:     clickhouse.NewSpanWriter(chClient),
		MaxSpans: cfg.Collector.BatchMaxSpans,
		MaxDelay: cfg.Collector.BatchMaxDelay,
		Logger:   logger,
	})

	// pipelineCtx outlives the receivers: the batcher must keep draining while
	// the servers shut down, or spans already accepted would be lost.
	pipelineCtx, stopPipeline := context.WithCancel(context.WithoutCancel(ctx))
	defer stopPipeline()

	var workers sync.WaitGroup
	workers.Add(3)
	go func() { defer workers.Done(); batcher.Run(pipelineCtx) }()
	go func() { defer workers.Done(); runDrainLoop(pipelineCtx, ingress, logger) }()
	go func() { defer workers.Done(); runStatsLoop(pipelineCtx, ingress, batcher, logger) }()

	// --- receivers ----------------------------------------------------------

	receiverOpts := otlp.ReceiverOptions{Consumer: ingress, Logger: logger}

	grpcServer := grpc.NewServer(
		grpc.MaxRecvMsgSize(16<<20),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	otlp.NewGRPCReceiver(receiverOpts).Register(grpcServer)

	grpcListener, err := net.Listen("tcp", cfg.Collector.OTLPGRPCAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Collector.OTLPGRPCAddr, err)
	}

	httpServer := &http.Server{
		Addr:              cfg.Collector.OTLPHTTPAddr,
		Handler:           otlp.NewHTTPHandler(receiverOpts),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serveErrs := make(chan error, 2)
	go func() {
		logger.Info("otlp grpc listening", "addr", grpcListener.Addr().String())
		if err := grpcServer.Serve(grpcListener); err != nil {
			serveErrs <- fmt.Errorf("grpc: %w", err)
		}
	}()
	go func() {
		logger.Info("otlp http listening", "addr", httpServer.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrs <- fmt.Errorf("http: %w", err)
		}
	}()

	// --- shutdown -----------------------------------------------------------

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case runErr = <-serveErrs:
	}

	// Stop accepting first, so nothing new enters the pipeline while it drains.
	shutdownCtx, cancelShutdown := context.WithTimeout(
		context.WithoutCancel(context.Background()), shutdownTimeout)
	defer cancelShutdown()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http shutdown", "error", err)
	}
	grpcServer.GracefulStop()

	// Then let the pipeline finish what it already holds.
	stopPipeline()
	workers.Wait()

	stats := ingress.Stats()
	logger.Info("pipeline drained",
		"accepted", stats.Accepted,
		"spilled", stats.Spilled,
		"dropped", stats.Dropped,
		"flushed", batcher.Stats().Flushed,
		"wal_bytes", wal.Size())

	return runErr
}

// runDrainLoop offers WAL contents back to the ring buffer.
//
// A failure here is expected and routine: the buffer being full is exactly why
// the WAL has content. It is logged at debug so a busy collector does not fill
// its own logs with its own backpressure.
func runDrainLoop(ctx context.Context, ingress *pipeline.Ingress, logger *slog.Logger) {
	ticker := time.NewTicker(drainInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ingress.WAL().Size() == 0 {
				continue
			}
			if err := ingress.Drain(ctx); err != nil && ctx.Err() == nil {
				logger.Debug("wal drain incomplete", "error", err,
					"wal_bytes", ingress.WAL().Size())
			}
		}
	}
}

// runStatsLoop reports the collector's own health. A monitoring system that
// cannot be monitored is not one you can run.
func runStatsLoop(ctx context.Context, ingress *pipeline.Ingress, batcher *pipeline.Batcher, logger *slog.Logger) {
	ticker := time.NewTicker(statsInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			in := ingress.Stats()
			out := batcher.Stats()
			logger.Info("pipeline stats",
				"accepted", in.Accepted,
				"spilled", in.Spilled,
				"dropped", in.Dropped,
				"drained", in.Drained,
				"flushed", out.Flushed,
				"batches", out.Batches,
				"flush_failures", out.FlushFailures,
				"lost", out.Lost,
				"wal_bytes", ingress.WAL().Size())
		}
	}
}
