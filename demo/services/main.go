// Command helios-demo-service runs one role of the HELIOS demo topology.
//
// One binary serves every role; HELIOS_DEMO_ROLE selects which. The shape of
// the system lives in topology.go, so the demo is a description rather than six
// near-identical programs.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/helios-io/helios/demo/chaos"
	"github.com/helios-io/helios/internal/telemetry"
)

func main() {
	logger := telemetry.NewLogger(os.Getenv("HELIOS_LOG_LEVEL"), os.Getenv("HELIOS_LOG_FORMAT"))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("demo service stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := loadServiceConfig()
	if err != nil {
		return err
	}
	logger = logger.With("service", cfg.Role.Name)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, cancelStartup := context.WithTimeout(ctx, 90*time.Second)
	defer cancelStartup()

	tr, err := newTracing(startupCtx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := tr.Shutdown(shutdownCtx); err != nil {
			logger.Warn("tracing shutdown", "error", err)
		}
	}()

	// The other two pillars. The resource is the same one the tracer builds
	// from, so a log, a metric and a span from this process agree on which
	// service emitted them.
	res, err := demoResource(cfg, cfg.Version)
	if err != nil {
		return err
	}
	sig, err := newSignals(startupCtx, cfg, res)
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := sig.Shutdown(shutdownCtx); err != nil {
			logger.Warn("signals shutdown", "error", err)
		}
	}()

	// From here on every line is exported as well as printed, and a line
	// written inside a request carries that request's trace context.
	logger = sig.Logger(logger.Handler(), cfg.Role.Name).With("service", cfg.Role.Name)
	slog.SetDefault(logger)

	// Dependencies come up in any order in Compose, so retry rather than
	// crash-looping the whole demo when Postgres is a few seconds behind.
	st, err := openStoreWithRetry(startupCtx, cfg, logger)
	if err != nil {
		return err
	}
	defer st.Close()

	svc := newService(cfg, st, tr, chaos.NewInjector())

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           svc.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("demo service listening",
			"addr", cfg.ListenAddr,
			"version", cfg.Version,
			"otlp", cfg.OTLPEndpoint,
			"peers", cfg.Peers)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serveErr:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

func openStoreWithRetry(ctx context.Context, cfg serviceConfig, logger *slog.Logger) (*store, error) {
	const (
		attempts = 30
		delay    = 2 * time.Second
	)

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		st, err := openStore(ctx, cfg)
		if err == nil {
			return st, nil
		}
		lastErr = err

		logger.Warn("dependencies not ready", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	return nil, lastErr
}
