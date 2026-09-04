package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

/*
 * The demo's other two pillars.
 *
 * A demo that only emits traces would leave the log and metric views empty and
 * the correlation between them untested, which is the half of phase 14 worth
 * having. Both use the stock SDK and the stock OTLP exporters for the same
 * reason the tracer does: if the demo needed a bespoke agent, HELIOS's claim to
 * be OpenTelemetry-native would be false.
 */

// signals owns the log and metric providers for one demo service.
type signals struct {
	logs    *log.LoggerProvider
	metrics *metric.MeterProvider
}

func newSignals(ctx context.Context, cfg serviceConfig, res *resource.Resource) (*signals, error) {
	s := &signals{}

	logExporter, err := otlploghttp.New(ctx,
		otlploghttp.WithEndpointURL(cfg.OTLPEndpoint+"/v1/logs"),
		otlploghttp.WithCompression(otlploghttp.GzipCompression),
	)
	if err != nil {
		return nil, fmt.Errorf("otlp log exporter: %w", err)
	}
	s.logs = log.NewLoggerProvider(
		log.WithResource(res),
		// Two seconds, matching the span batcher: a log line and the span it
		// was written inside should land close enough together that the
		// correlation panel is not empty for the first refresh after an error.
		log.WithProcessor(log.NewBatchProcessor(logExporter, log.WithExportInterval(2*time.Second))),
	)

	metricExporter, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpointURL(cfg.OTLPEndpoint+"/v1/metrics"),
		otlpmetrichttp.WithCompression(otlpmetrichttp.GzipCompression),
	)
	if err != nil {
		_ = s.logs.Shutdown(ctx)
		return nil, fmt.Errorf("otlp metric exporter: %w", err)
	}
	s.metrics = metric.NewMeterProvider(
		metric.WithResource(res),
		// Fifteen seconds rather than the SDK's sixty: the demo exists to be
		// watched, and a chart whose points are a minute apart looks broken
		// during a two-minute chaos scenario.
		metric.WithReader(metric.NewPeriodicReader(metricExporter,
			metric.WithInterval(15*time.Second))),
	)
	otel.SetMeterProvider(s.metrics)

	// Go runtime metrics, which is what makes the metric view show something
	// real without instrumenting every handler by hand: heap, goroutines, GC.
	if err := runtime.Start(runtime.WithMeterProvider(s.metrics)); err != nil {
		return nil, fmt.Errorf("runtime metrics: %w", err)
	}

	return s, nil
}

// Logger returns a slog handler that writes to stderr and exports over OTLP.
//
// Both, not either: the container log is what somebody reads with `docker
// logs` when HELIOS itself is the thing that is broken, and dropping it the
// moment the demo learned to export would make the demo harder to debug than
// the system it demonstrates.
func (s *signals) Logger(local slog.Handler, service string) *slog.Logger {
	bridge := otelslog.NewHandler(service, otelslog.WithLoggerProvider(s.logs))
	return slog.New(&teeHandler{local: local, remote: bridge})
}

func (s *signals) Shutdown(ctx context.Context) error {
	var errs []error
	if s.metrics != nil {
		if err := s.metrics.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.logs != nil {
		if err := s.logs.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("signals shutdown: %v", errs)
}

// teeHandler writes one record to two handlers.
//
// The remote one is best-effort: an export failure must not stop the line
// reaching the container log, because the container log is where somebody
// looks when the export is what is broken.
type teeHandler struct {
	local  slog.Handler
	remote slog.Handler
}

func (h *teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.local.Enabled(ctx, level) || h.remote.Enabled(ctx, level)
}

func (h *teeHandler) Handle(ctx context.Context, record slog.Record) error {
	if h.remote.Enabled(ctx, record.Level) {
		// The bridge reads the trace context off ctx, which is what puts a log
		// line inside the span that wrote it.
		_ = h.remote.Handle(ctx, record.Clone())
	}
	if !h.local.Enabled(ctx, record.Level) {
		return nil
	}
	return h.local.Handle(ctx, record)
}

func (h *teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &teeHandler{local: h.local.WithAttrs(attrs), remote: h.remote.WithAttrs(attrs)}
}

func (h *teeHandler) WithGroup(name string) slog.Handler {
	return &teeHandler{local: h.local.WithGroup(name), remote: h.remote.WithGroup(name)}
}

// demoResource is the resource all three signals share.
//
// Shared on purpose: a log, a metric and a span from one process must agree on
// which service emitted them, or the correlation that makes the three pillars
// worth storing together cannot be made.
func demoResource(cfg serviceConfig, version string) (*resource.Resource, error) {
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", cfg.Role.Name),
		attribute.String("service.version", version),
		attribute.String("service.instance.id", cfg.InstanceID),
		attribute.String("deployment.environment", cfg.Environment),
		attribute.String("deployment.environment.name", cfg.Environment),
	))
	if err != nil {
		return nil, fmt.Errorf("resource: %w", err)
	}
	return res, nil
}
