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
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/config"
	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/opamp"
	"github.com/helios-io/helios/internal/otlp"
	"github.com/helios-io/helios/internal/pipeline"
	"github.com/helios-io/helios/internal/provision"
	"github.com/helios-io/helios/internal/rum"
	"github.com/helios-io/helios/internal/sampler"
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

	statsInterval = 30 * time.Second
	// shutdownTimeout bounds closing the listeners and the graph's last
	// expiry; the pipeline's drain has its own budget, 20s, after which it
	// spills to the WAL. The supervisor's grace must cover both —
	// stop_grace_period in docker-compose.yml and terminationGracePeriodSeconds
	// in the chart are 45s — or its SIGKILL cuts the drain short.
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

	// Spans keep the configured WAL directory itself and the other two signals
	// get subdirectories of it, rather than all three being peers under it: an
	// upgrade must find the span segments the previous version left at the
	// root, and relocating them would lose whatever the collector was holding
	// when it stopped.
	spans, err := newStream(streamOptions[model.Span]{
		Kind:   "spans",
		Dir:    cfg.Collector.WALDir,
		Config: cfg.Collector,
		// Spans first, graph second. Tee stops at the first failure, so the
		// matcher only ever sees a batch ClickHouse has already accepted and a
		// WAL retry cannot double-count its edges.
		Sink: pipeline.Tee[model.Span](
			pipeline.SinkFunc[model.Span](clickhouse.NewSpanWriter(chClient).WriteSpans),
			pipeline.SinkFunc[model.Span](graph.WriteSpans),
		),
		Logger: logger,
	})
	if err != nil {
		return err
	}
	streams := []streamReporter{spans}

	var logs *stream[model.LogRecord]
	if cfg.Collector.LogsEnabled {
		logs, err = newStream(streamOptions[model.LogRecord]{
			Kind:   "logs",
			Dir:    filepath.Join(cfg.Collector.WALDir, "logs"),
			Config: cfg.Collector,
			Sink:   pipeline.SinkFunc[model.LogRecord](clickhouse.NewLogWriter(chClient).WriteLogs),
			Logger: logger,
		})
		if err != nil {
			return err
		}
		streams = append(streams, logs)
	}

	var metrics *stream[model.MetricPoint]
	if cfg.Collector.MetricsEnabled {
		metrics, err = newStream(streamOptions[model.MetricPoint]{
			Kind:   "metrics",
			Dir:    filepath.Join(cfg.Collector.WALDir, "metrics"),
			Config: cfg.Collector,
			Sink:   pipeline.SinkFunc[model.MetricPoint](clickhouse.NewMetricWriter(chClient).WriteMetrics),
			Logger: logger,
		})
		if err != nil {
			return err
		}
		streams = append(streams, metrics)
	}
	// RUM events: their own stream, so a flood of page views from a busy site
	// cannot push the traces an incident is diagnosed from out of a buffer.
	rumEvents, err := newStream(streamOptions[rum.Event]{
		Kind:   "rum",
		Dir:    filepath.Join(cfg.Collector.WALDir, "rum"),
		Config: cfg.Collector,
		Sink:   pipeline.SinkFunc[rum.Event](clickhouse.NewRUMWriter(chClient).WriteRUM),
		Logger: logger,
	})
	if err != nil {
		return err
	}
	streams = append(streams, rumEvents)

	defer func() {
		for _, s := range streams {
			s.close()
		}
	}()

	// pipelineCtx outlives the receivers: the batchers must keep draining while
	// the servers shut down, or telemetry already accepted would be lost.
	pipelineCtx, stopPipeline := context.WithCancel(context.WithoutCancel(ctx))
	defer stopPipeline()

	var workers sync.WaitGroup
	spans.run(pipelineCtx, &workers)
	if logs != nil {
		logs.run(pipelineCtx, &workers)
	}
	if metrics != nil {
		metrics.run(pipelineCtx, &workers)
	}
	rumEvents.run(pipelineCtx, &workers)

	workers.Add(2)
	go func() { defer workers.Done(); runGraphExpiryLoop(pipelineCtx, graph) }()
	// Self-monitoring goes through the metrics ingress, so it exists only when
	// the metrics pillar does. Without it the stats loop still logs, which is
	// exactly the behaviour every earlier phase had.
	var selfReporter *telemetry.SelfReporter
	if metrics != nil && cfg.Collector.SelfMetricsEnabled {
		selfReporter = &telemetry.SelfReporter{
			Sink:        metrics.ingress,
			Environment: cfg.Collector.SelfMetricsEnvironment,
			InstanceID:  collectorInstanceID(),
			StartedAt:   time.Now(),
		}
	}
	go func() {
		defer workers.Done()
		runStatsLoop(pipelineCtx, streams, graph, selfReporter, logger)
	}()

	// --- tail sampling ------------------------------------------------------
	//
	// The sampler is a decorator around the span ingress rather than a stage
	// inside the pipeline: it implements the same Consumer the receivers
	// already talk to, so turning it on changes one variable and nothing else.
	// Off by default — see HELIOS_SAMPLING_ENABLED.
	spanConsumer := otlp.Consumer(spans.ingress)
	// The sampler stops on its own context, before the pipeline's: its last
	// act is to forward the traces it still holds into the span ingress, and a
	// batcher that had already finished draining would leave them in the ring
	// buffer to die with the process.
	samplerCtx, stopSampler := context.WithCancel(context.WithoutCancel(ctx))
	defer stopSampler()
	var samplerDone sync.WaitGroup
	if cfg.Collector.SamplingEnabled {
		tail, err := sampler.New(sampler.Options{
			Next:                spans.ingress,
			Window:              cfg.Collector.TraceAssemblyWindow,
			Probability:         cfg.Collector.SamplingProbability,
			PerServiceRateLimit: cfg.Collector.PerServiceRateLimit,
			MaxTraces:           cfg.Collector.SamplingMaxTraces,
			// Dropped traces still reach the rollups (migration 017), so
			// sampling saves disk without bending error rates and SLOs.
			CountDropped: true,
			Logger:       logger,
		})
		if err != nil {
			return fmt.Errorf("tail sampler: %w", err)
		}
		spanConsumer = tail

		// It outlives the receivers, like the pipeline: the last window of
		// buffered traces must still be decided and forwarded after the
		// servers stop accepting.
		samplerDone.Add(1)
		go func() { defer samplerDone.Done(); tail.Run(samplerCtx) }()

		logger.Info("tail sampling is on",
			"window", cfg.Collector.TraceAssemblyWindow,
			"probability", cfg.Collector.SamplingProbability,
			"per_service_span_budget", cfg.Collector.PerServiceRateLimit)
	}

	// --- ingest identity ----------------------------------------------------

	// The control plane may be down, and telemetry must keep flowing while it
	// is. The pool is opened without dialling and reconnects by itself, so
	// everything below is wired whether or not PostgreSQL answers at start:
	// a collector that started during a restart of the database recovers its
	// key checks, error rules and service sightings when the database comes
	// back, instead of running without them until somebody restarts it. While
	// it is down a key cannot be checked and is refused with 503, which an
	// exporter retries; a request with no key is still accepted when keys are
	// optional.
	pgClient, err := postgres.Open(connectCtx, cfg.Postgres)
	if err != nil {
		return fmt.Errorf("control plane: %w", err)
	}
	defer pgClient.Close()
	if err := pgClient.Ping(connectCtx, cfg.Postgres); err != nil {
		logger.Warn("control plane unavailable at start: key checks, error rules and service sightings resume when it answers",
			"error", err)
	}

	identity := postgres.NewIdentityStore(pgClient)
	authenticator, err := auth.NewAuthenticator(auth.Options{
		Store: identity, Config: cfg.Auth, Logger: logger,
	})
	if err != nil {
		return err
	}
	var resolver ingest.Resolver = authenticator
	errorRules := postgres.NewErrorRuleStore(pgClient)
	// The registry's discovered half is written here and nowhere else: the
	// collector is the only process that sees a service's first span, and
	// a registry fed by hand is a registry that disagrees with reality.
	// A service's default protection is written here for the same reason
	// its registry row is: this is the process that sees the first span,
	// and a rule that waits for somebody to open the console is a rule
	// that is written after the first outage rather than before it.
	var provisioner ingest.Provisioner
	if cfg.Collector.AutoProvision {
		provisioner = provision.New(postgres.NewProvisionStore(pgClient), logger)
	}
	recorder := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:        postgres.NewIngestStore(pgClient),
		Registry:    postgres.NewRegistryStore(pgClient),
		Provisioner: provisioner,
		Logger:      logger,
	})
	// Closed after the receivers stop, so the last counters of a shutdown are
	// written rather than discarded.
	defer func() {
		// Bounded, so a control plane that stopped answering cannot hold the
		// shutdown past the orchestrator's grace period.
		drainCtx, cancelDrain := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelDrain()
		if err := recorder.Close(drainCtx); err != nil {
			logger.Warn("ingest counters did not drain cleanly", "error", err)
		}
	}()

	// --- error detection ----------------------------------------------------
	//
	// In front of the sampler and the pipeline both, so a failure a rule says
	// is not an error is neither kept by the sampler for being one nor drawn
	// red by the service graph. Its refresh loop stops with the receivers'
	// context; the rules it last read stay in force for the shutdown drain.
	filter := ingest.NewErrorRuleFilter(ingest.ErrorRuleFilterOptions{
		Next: spanConsumer, Source: errorRules, Logger: logger, HTTPErrors: cfg.Collector.HTTPErrors,
	})
	logger.Info("error detection", "http_status", cfg.Collector.HTTPErrors.String())
	spanConsumer = filter
	go filter.Run(ctx)

	// --- receivers ----------------------------------------------------------

	receiverOpts := otlp.ReceiverOptions{Consumer: spanConsumer, Logger: logger, Observer: recorder}
	// A nil consumer is what keeps the endpoint unregistered, so a disabled
	// pillar answers 404 instead of accepting an export it will not store.
	if logs != nil {
		receiverOpts.LogConsumer = logs.ingress
	}
	if metrics != nil {
		receiverOpts.MetricConsumer = metrics.ingress
	}

	// Both receivers share one guard configuration and one limiter: a key's
	// quota is the key's, whichever port it sends to.
	guardOpts := ingest.GuardOptions{
		Resolver: resolver,
		Recorder: recorder,
		// One limiter for the process, shared by every key: the counters
		// are per key inside it, and a limiter per request would be a
		// quota that resets on every request.
		Quotas:   ingest.NewLimiter(),
		Required: cfg.Auth.IngestRequireKey,
		Logger:   logger,
	}

	grpcServer := grpc.NewServer(
		grpc.MaxRecvMsgSize(16<<20),
		grpc.UnaryInterceptor(ingest.UnaryGuard(guardOpts)),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	otlp.NewGRPCReceiver(receiverOpts).Register(grpcServer)
	if logs != nil {
		otlp.NewGRPCLogsReceiver(receiverOpts).Register(grpcServer)
	}
	if metrics != nil {
		otlp.NewGRPCMetricsReceiver(receiverOpts).Register(grpcServer)
	}

	grpcListener, err := net.Listen("tcp", cfg.Collector.OTLPGRPCAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Collector.OTLPGRPCAddr, err)
	}

	// OpAMP beside OTLP: an agent reports its status to the address and with
	// the key it already exports with, behind the same guard.
	httpMux := http.NewServeMux()
	httpMux.Handle(opamp.Path, opamp.NewHandler(postgres.NewAgentStore(pgClient), logger))
	httpMux.Handle("/", otlp.NewHTTPHandler(receiverOpts))

	// The RUM door is outside the API-key guard: it admits an app's public
	// key instead (internal/rum). Its keys are read from the control plane
	// every 30 seconds and kept when it is down.
	rumKeys := rum.NewKeys(postgres.NewRUMAppStore(pgClient), 30*time.Second, logger)
	go rumKeys.Run(ctx)
	rumDoor := rum.NewDoor(rum.DoorOptions{
		Keys: rumKeys, Spans: spanConsumer, Events: rumEvents.ingress, Logs: receiverOpts.LogConsumer,
		Observer: recorder, Logger: logger,
	})
	rootMux := http.NewServeMux()
	rootMux.Handle(rum.PathPrefix, rumDoor)
	rootMux.Handle("/", ingest.Guard(httpMux, guardOpts))

	httpServer := &http.Server{
		Addr:              cfg.Collector.OTLPHTTPAddr,
		Handler:           rootMux,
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

	// Then let the pipeline finish what it already holds — the sampler's last
	// window first, so the batchers drain it too.
	stopSampler()
	samplerDone.Wait()
	stopPipeline()
	workers.Wait()

	// The matcher still holds spans whose counterpart will now never arrive.
	// Releasing them here turns the ones with a nameable peer into edges
	// instead of losing them with the process.
	graph.Expire(shutdownCtx, time.Now())

	for _, stream := range streams {
		stream.report(logger)
	}
	logger.Info("pipeline drained", "edges", graph.Stats().EdgesWritten)

	return runErr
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

// collectorInstanceID labels this process's self-metrics.
//
// The hostname, because in every deployment this runs in — a container, a pod,
// a host — that is the name an operator already uses for "which collector".
// A random id would be unique and unrecognisable.
func collectorInstanceID() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}

// runStatsLoop reports the collector's own health. A monitoring system that
// cannot be monitored is not one you can run.
//
// Each stream reports separately rather than being summed: one number across
// three signals would hide the case the streams exist to make visible, which is
// logs flowing while spans are being refused.
func runStatsLoop(ctx context.Context, streams []streamReporter, graph *servicegraph.Recorder,
	self *telemetry.SelfReporter, logger *slog.Logger) {
	ticker := time.NewTicker(statsInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			collected := make([]telemetry.PipelineStats, 0, len(streams))
			for _, stream := range streams {
				stream.report(logger)
				collected = append(collected, stream.stats())
			}
			// Reported through the same ingress every exporter uses, so the
			// collector's own health is queryable, chartable and alertable
			// with no second storage path. A refusal is logged and not
			// retried: the next tick carries the same cumulative totals.
			if err := self.Report(now, collected...); err != nil {
				logger.Warn("self-monitoring metrics were not accepted", "error", err)
			}

			g := graph.Stats()
			gb := graph.Builder().Stats()
			logger.Info("service graph stats",
				"edges_written", g.EdgesWritten,
				"edges_lost", g.EdgesLost,
				"edges_matched", gb.Matched,
				"edges_inferred", gb.Inferred,
				"graph_pending", graph.Builder().Pending())
		}
	}
}
