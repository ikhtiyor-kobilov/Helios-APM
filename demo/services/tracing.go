package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// tracing owns the OpenTelemetry SDK for one demo service.
//
// It can be rebuilt at runtime with a different service version. That exists
// for one reason: the deploy-regression scenario has to produce spans that
// genuinely carry the new version, because service.version is a resource
// attribute fixed at provider construction. Reporting a deploy while every span
// still says the old version would make Change Intelligence look like a trick.
type tracing struct {
	cfg serviceConfig

	mu       sync.Mutex
	provider *sdktrace.TracerProvider
	version  string
}

// newTracing builds the initial provider and installs it globally.
func newTracing(ctx context.Context, cfg serviceConfig) (*tracing, error) {
	t := &tracing{cfg: cfg}

	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	if err := t.SetVersion(ctx, cfg.Version); err != nil {
		return nil, err
	}
	return t, nil
}

// Version returns the version currently being reported.
func (t *tracing) Version() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.version
}

// SetVersion rebuilds the provider so spans carry the given service version.
// It is a no-op when the version is unchanged or empty.
func (t *tracing) SetVersion(ctx context.Context, version string) error {
	if version == "" {
		return nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.provider != nil && t.version == version {
		return nil
	}

	provider, err := buildProvider(ctx, t.cfg, version)
	if err != nil {
		return err
	}

	old := t.provider
	t.provider = provider
	t.version = version
	otel.SetTracerProvider(provider)

	if old != nil {
		// Flush in the background: shutting the old provider down inline would
		// block the request that triggered the deploy for a whole batch cycle.
		go func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = old.Shutdown(shutdownCtx)
		}()
	}
	return nil
}

// Shutdown flushes pending spans.
func (t *tracing) Shutdown(ctx context.Context) error {
	t.mu.Lock()
	provider := t.provider
	t.provider = nil
	t.mu.Unlock()

	if provider == nil {
		return nil
	}
	return provider.Shutdown(ctx)
}

func buildProvider(ctx context.Context, cfg serviceConfig, version string) (*sdktrace.TracerProvider, error) {
	// The demo uses the stock SDK and stock OTLP export. If HELIOS needed a
	// bespoke agent, its claim to be OpenTelemetry-native would be false.
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(cfg.OTLPEndpoint+"/v1/traces"),
		otlptracehttp.WithCompression(otlptracehttp.GzipCompression),
	)
	if err != nil {
		return nil, fmt.Errorf("otlp exporter: %w", err)
	}

	// NewSchemaless, not NewWithAttributes with a pinned semconv SchemaURL:
	// resource.Default() carries whatever schema the installed SDK ships, and
	// Merge refuses to combine two different ones. Pinning a version here means
	// every SDK upgrade breaks startup with a schema conflict.
	//
	// Both the legacy and current environment keys are set, which is also what
	// a real mixed fleet looks like.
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

	return sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		// Sample everything. HELIOS does its own tail sampling, and head
		// sampling here would discard exactly the errors the scenarios create.
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithBatcher(exporter,
			sdktrace.WithBatchTimeout(2*time.Second),
			sdktrace.WithMaxExportBatchSize(512),
		),
	), nil
}

func tracer() trace.Tracer {
	return otel.Tracer("helios/demo")
}

// dbAttributes builds the semantic-convention attributes for a database span.
// Both the current and legacy keys are set, because HELIOS promotes either and
// real fleets emit a mix.
func dbAttributes(system, database, operation, table, statement string) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("db.system.name", system),
		attribute.String("db.system", system),
		attribute.String("db.namespace", database),
		attribute.String("db.name", database),
		attribute.String("db.operation.name", operation),
		attribute.String("db.operation", operation),
		attribute.String("db.collection.name", table),
		attribute.String("db.query.text", statement),
		attribute.String("db.statement", statement),
	}
}
