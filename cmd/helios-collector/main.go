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

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/otlp"
	"github.com/helios-io/helios/internal/pipeline"
	"github.com/helios-io/helios/internal/servicegraph"
	"github.com/helios-io/helios/internal/storage/clickhouse"
	"github.com/helios-io/helios/internal/storage/postgres"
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

	// graphExpireInterval is how often the service-graph matcher releases
	// spans whose window has closed.
	//
	// Every tick that finds an expired span costs one INSERT into
	// service_edges_raw, which becomes one part there and one more in the
	// service_edges_1m materialised view. At 2s that was 30 inserts a minute
	// carrying a handful of rows each -- ClickHouse then re-merged the same
	// data thousands of times over and spent most of a core doing it. Keep
	// this at the batcher's cadence so the graph writes at the same rhythm as
	// the span path instead of drizzling parts between its flushes.
	//
	// Delaying the sweep does not misplace an edge in time: the rollup buckets
	// on toStartOfMinute(timestamp) of the edge itself, not on when it was
	// inserted. Only freshness moves, by at most one interval.
	graphExpireInterval = 10 * time.Second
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

	graphBuilder, err := servicegraph.New(servicegraph.Options{
		Window:     cfg.Collector.ServiceGraphWindow,
		MaxPending: cfg.Collector.ServiceGraphMaxPending,
	})
	if err != nil {
		return fmt.Errorf("service graph: %w", err)
	}

	graph, err := servicegraph.NewRecorder(servicegraph.RecorderOptions{
		Builder: graphBuilder,
		Edges:   clickhouse.NewEdgeWriter(chClient),
		Logger:  logger,
	})
	if err != nil {
		return fmt.Errorf("service graph: %w", err)
	}

	batcher := pipeline.NewBatcher(pipeline.BatcherOptions{
		Ingress: ingress,
		// Spans first, graph second. Tee stops at the first failure, so the
		// matcher only ever sees a batch ClickHouse has already accepted and a
		// WAL retry cannot double-count its edges.
		Sink:     pipeline.Tee(clickhouse.NewSpanWriter(chClient), graph),
		MaxSpans: cfg.Collector.BatchMaxSpans,
		MaxDelay: cfg.Collector.BatchMaxDelay,
		Logger:   logger,
	})

	// pipelineCtx outlives the receivers: the batcher must keep draining while
	// the servers shut down, or spans already accepted would be lost.
	pipelineCtx, stopPipeline := context.WithCancel(context.WithoutCancel(ctx))
	defer stopPipeline()

	var workers sync.WaitGroup
	workers.Add(4)
	go func() { defer workers.Done(); batcher.Run(pipelineCtx) }()
	go func() { defer workers.Done(); runDrainLoop(pipelineCtx, ingress, logger) }()
	go func() { defer workers.Done(); runGraphExpiryLoop(pipelineCtx, graph) }()
	go func() { defer workers.Done(); runStatsLoop(pipelineCtx, ingress, batcher, graph, logger) }()

	// --- ingest identity ----------------------------------------------------

	// The control plane is optional here, exactly as it is for the API, and for
	// the same reason: telemetry must keep flowing when it is down. Demanding a
	// key is the one exception — a collector configured to check credentials
	// with nothing to check them against would accept everything.
	var (
		resolver ingest.Resolver
		recorder *ingest.Recorder
	)
	if pgClient, err := postgres.Connect(connectCtx, cfg.Postgres); err != nil {
		if cfg.Auth.IngestRequireKey {
			return fmt.Errorf("control plane required to verify ingest keys: %w", err)
		}
		logger.Warn("control plane unavailable: ingest keys are not verified and outcomes are not recorded",
			"error", err)
		recorder = ingest.NewRecorder(ingest.RecorderOptions{Logger: logger})
	} else {
		defer pgClient.Close()

		identity := postgres.NewIdentityStore(pgClient)
		authenticator, err := auth.NewAuthenticator(auth.Options{
			Store: identity, Config: cfg.Auth, Logger: logger,
		})
		if err != nil {
			return err
		}
		resolver = authenticator
		recorder = ingest.NewRecorder(ingest.RecorderOptions{
			Sink: postgres.NewIngestStore(pgClient), Logger: logger,
		})
	}
	// Closed after the receivers stop, so the last counters of a shutdown are
	// written rather than discarded.
	defer func() {
		if err := recorder.Close(context.Background()); err != nil {
			logger.Warn("ingest counters did not drain cleanly", "error", err)
		}
	}()

	// --- receivers ----------------------------------------------------------

	receiverOpts := otlp.ReceiverOptions{Consumer: ingress, Logger: logger, Observer: recorder}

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
		Addr: cfg.Collector.OTLPHTTPAddr,
		Handler: ingest.Guard(otlp.NewHTTPHandler(receiverOpts), ingest.GuardOptions{
			Resolver: resolver,
			Recorder: recorder,
			Required: cfg.Auth.IngestRequireKey,
			Logger:   logger,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// The collector is the process that gets profiled: it owns the hot path.
	// Off unless an address is configured, and never on the OTLP listeners.
	var pprofServer *http.Server
	if cfg.Profiling.Enabled() {
		pprofServer = telemetry.ProfilingServer(cfg.Profiling.Addr, logger)
	}

	serveErrs := make(chan error, 3)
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
	if pprofServer != nil {
		go func() {
			logger.Info("pprof listening", "addr", pprofServer.Addr)
			if err := pprofServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErrs <- fmt.Errorf("pprof: %w", err)
			}
		}()
	}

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
	if pprofServer != nil {
		if err := pprofServer.Shutdown(shutdownCtx); err != nil {
			logger.Warn("pprof shutdown", "error", err)
		}
	}
	grpcServer.GracefulStop()

	// Then let the pipeline finish what it already holds.
	stopPipeline()
	workers.Wait()

	// The matcher still holds spans whose counterpart will now never arrive.
	// Releasing them here turns the ones with a nameable peer into edges
	// instead of losing them with the process.
	graph.Expire(shutdownCtx, time.Now())

	stats := ingress.Stats()
	logger.Info("pipeline drained",
		"accepted", stats.Accepted,
		"spilled", stats.Spilled,
		"dropped", stats.Dropped,
		"flushed", batcher.Stats().Flushed,
		"edges", graph.Stats().EdgesWritten,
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

// runGraphExpiryLoop releases spans whose matching window has closed.
//
// Without it an unmatched database call would sit in memory until eviction and
// never reach the graph, because nothing else ever asks the matcher to give up.
func runGraphExpiryLoop(ctx context.Context, graph *servicegraph.Recorder) {
	ticker := time.NewTicker(graphExpireInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			graph.Expire(ctx, now)
		}
	}
}

// runStatsLoop reports the collector's own health. A monitoring system that
// cannot be monitored is not one you can run.
func runStatsLoop(ctx context.Context, ingress *pipeline.Ingress, batcher *pipeline.Batcher, graph *servicegraph.Recorder, logger *slog.Logger) {
	ticker := time.NewTicker(statsInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			in := ingress.Stats()
			out := batcher.Stats()
			g := graph.Stats()
			gb := graph.Builder().Stats()
			logger.Info("pipeline stats",
				"accepted", in.Accepted,
				"spilled", in.Spilled,
				"dropped", in.Dropped,
				"drained", in.Drained,
				"flushed", out.Flushed,
				"batches", out.Batches,
				"flush_failures", out.FlushFailures,
				"lost", out.Lost,
				"edges_written", g.EdgesWritten,
				"edges_lost", g.EdgesLost,
				"edges_matched", gb.Matched,
				"edges_inferred", gb.Inferred,
				"graph_pending", graph.Builder().Pending(),
				"wal_bytes", ingress.WAL().Size())
		}
	}
}
