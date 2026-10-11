package otlp

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"

	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/helios-io/helios/internal/model"
)

// Consumer receives decoded spans. pipeline.Ingress implements it.
//
// An error means the pipeline could not take the spans, and the receiver turns
// that into backpressure. It must never be swallowed: an agent told "200 OK"
// for telemetry that was dropped has no way to recover it.
type Consumer interface {
	Push(spans []model.Span) error
}

// Observer is told how each ingest request ended.
//
// It is the seam quick setup is built on: the receiver knows whether a payload
// decoded and which services were named in it, and nothing else does. The
// interface is declared here, in primitive types, so the package that stores
// the counters can depend on this one rather than the other way round.
//
// It is optional. A nil Observer means nobody is asking, which is the case for
// every test in this package and for a collector running without a control
// plane.
type Observer interface {
	// IngestAccepted reports a request whose payload decoded. services is
	// every distinct service named in it, each with the environment its
	// resource declared.
	// records counts records of whichever signal arrived — spans, log records
	// or metric points — because what onboarding asks is "did anything arrive
	// under this key", not which pillar it belonged to.
	//
	// signal names the pillar, because discovery treats them differently: any
	// of them proves a service is alive, only spans prove it serves requests.
	IngestAccepted(keyPrefix string, signal Signal, services []ServiceRef, records int)
	// IngestRejected reports a payload that could not be used, and why.
	IngestRejected(keyPrefix, detail string)
}

// Signal is the OTLP pillar a request carried.
type Signal string

const (
	SignalTraces  Signal = "traces"
	SignalLogs    Signal = "logs"
	SignalMetrics Signal = "metrics"
)

// ServiceRef is one service in one environment — the grain everything
// downstream is keyed at, because the same name in staging and in production
// is two services with two error budgets.
//
// It is declared here rather than taken from another package so the Observer
// stays self-contained: the receiver is the only thing that knows what a
// resource declared, and its seam should not drag a dependency along with it.
type ServiceRef struct {
	Name        string
	Environment string
	// Namespace is the resource's service.namespace: the application a service
	// belongs to, in OpenTelemetry's own vocabulary. Empty when the SDK did not
	// set one, which is most of them.
	Namespace string
}

// NamespaceAttribute is the resource attribute an application is read from.
const NamespaceAttribute = "service.namespace"

// keyPrefixContextKey carries the public half of the API key that a request
// authenticated with, from the guard that checked it to the handler that
// records the outcome.
type keyPrefixContextKey struct{}

// WithKeyPrefix attaches the authenticated key's public prefix to a request.
func WithKeyPrefix(ctx context.Context, prefix string) context.Context {
	return context.WithValue(ctx, keyPrefixContextKey{}, prefix)
}

// KeyPrefixFromContext returns the prefix, or "" for an anonymous request.
func KeyPrefixFromContext(ctx context.Context) string {
	prefix, _ := ctx.Value(keyPrefixContextKey{}).(string)
	return prefix
}

// ReceiverOptions configures both transports.
type ReceiverOptions struct {
	Consumer Consumer
	// LogConsumer and MetricConsumer receive the other two signals. Both are
	// optional: a collector left without one does not serve that endpoint at
	// all, so an exporter aimed at it gets a 404 rather than a 200 for
	// telemetry nothing stored.
	LogConsumer    LogConsumer
	MetricConsumer MetricConsumer
	Logger         *slog.Logger
	// Observer records ingest outcomes. Optional.
	Observer Observer
	// MaxRequestBytes caps a single HTTP request body. Zero means the default.
	MaxRequestBytes int64
	// RetryAfterSeconds is the backoff hint sent with a 429.
	RetryAfterSeconds int
}

const (
	defaultMaxRequestBytes   = 16 << 20
	defaultRetryAfterSeconds = 5

	contentTypeProtobuf = "application/x-protobuf"
	contentTypeJSON     = "application/json"
)

func (o *ReceiverOptions) applyDefaults() {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxRequestBytes <= 0 {
		o.MaxRequestBytes = defaultMaxRequestBytes
	}
	if o.RetryAfterSeconds <= 0 {
		o.RetryAfterSeconds = defaultRetryAfterSeconds
	}
}

// ReceiverStats counts what the receiver has seen. Fields are monotonic.
type ReceiverStats struct {
	Requests   uint64
	Accepted   uint64
	Rejected   uint64 // spans that failed to decode
	Refused    uint64 // spans the pipeline could not take
	BadRequest uint64
}

type counters struct {
	requests   atomic.Uint64
	accepted   atomic.Uint64
	rejected   atomic.Uint64
	refused    atomic.Uint64
	badRequest atomic.Uint64
}

func (c *counters) stats() ReceiverStats {
	return ReceiverStats{
		Requests:   c.requests.Load(),
		Accepted:   c.accepted.Load(),
		Rejected:   c.rejected.Load(),
		Refused:    c.refused.Load(),
		BadRequest: c.badRequest.Load(),
	}
}

// consume decodes a request and hands the spans to the consumer.
//
// Undecodable spans are counted and skipped rather than failing the batch: one
// misbehaving library should not cost every other service's telemetry in the
// same request. The count is reported back as OTLP partial success.
func consume(c Consumer, cnt *counters, req *coltracev1.ExportTraceServiceRequest) (result consumeResult, err error) {
	total := countSpans(req.GetResourceSpans())
	spans := Decode(req.GetResourceSpans())

	result.rejected = int64(total - len(spans))
	if result.rejected > 0 {
		cnt.rejected.Add(uint64(result.rejected))
	}

	if len(spans) == 0 {
		return result, nil
	}

	if err := c.Push(spans); err != nil {
		cnt.refused.Add(uint64(len(spans)))
		return result, err
	}

	cnt.accepted.Add(uint64(len(spans)))
	result.accepted = len(spans)
	result.services = servicesIn(spans)
	return result, nil
}

// consumeResult is what one request amounted to, for the response and for the
// observer.
type consumeResult struct {
	rejected int64
	accepted int
	services []ServiceRef
}

// servicesIn lists the distinct services a batch named, in the order they
// first appear. The order is stable so a test can assert on it, and the count
// is small: a batch carries one service in the common case and a handful when
// it comes from a shared collector.
func servicesIn(spans []model.Span) []ServiceRef {
	seen := make(map[ServiceRef]struct{}, 4)
	services := make([]ServiceRef, 0, 4)
	for _, span := range spans {
		if span.ServiceName == "" {
			continue
		}
		ref := ServiceRef{Name: span.ServiceName, Environment: span.DeploymentEnv,
			Namespace: span.ResourceAttributes[NamespaceAttribute]}
		if _, ok := seen[ref]; ok {
			continue
		}
		seen[ref] = struct{}{}
		services = append(services, ref)
	}
	return services
}

func countSpans(resourceSpans []*tracev1.ResourceSpans) int {
	total := 0
	for _, rs := range resourceSpans {
		if rs == nil {
			continue
		}
		for _, ss := range rs.ScopeSpans {
			if ss != nil {
				total += len(ss.Spans)
			}
		}
	}
	return total
}

// --- HTTP -------------------------------------------------------------------

type httpReceiver struct {
	opts     ReceiverOptions
	counters counters
	// Counted apart from traces. One number across three signals would hide
	// the case this separation exists for: logs flowing while traces are
	// being refused.
	logs    counters
	metrics counters
}

// NewHTTPHandler serves the OTLP/HTTP endpoints — /v1/traces always, /v1/logs
// and /v1/metrics when a consumer for them was configured — plus a /health
// probe.
func NewHTTPHandler(opts ReceiverOptions) http.Handler {
	opts.applyDefaults()
	r := &httpReceiver{opts: opts}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/traces", r.handleTraces)
	if opts.LogConsumer != nil {
		mux.HandleFunc("/v1/logs", r.handleLogs)
	}
	if opts.MetricConsumer != nil {
		mux.HandleFunc("/v1/metrics", r.handleMetrics)
	}
	mux.HandleFunc("/health", r.handleHealth)
	return mux
}

func (r *httpReceiver) handleHealth(w http.ResponseWriter, _ *http.Request) {
	stats := r.counters.stats()
	w.Header().Set("Content-Type", contentTypeJSON)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":   "ok",
		"requests": stats.Requests,
		"accepted": stats.Accepted,
		"rejected": stats.Rejected,
		"refused":  stats.Refused,
	})
}

func (r *httpReceiver) handleTraces(w http.ResponseWriter, req *http.Request) {
	var exportReq coltracev1.ExportTraceServiceRequest
	isJSON, ok := r.readRequest(w, req, &r.counters, &exportReq)
	if !ok {
		return
	}

	keyPrefix := KeyPrefixFromContext(req.Context())

	result, err := consume(r.opts.Consumer, &r.counters, &exportReq)
	if err != nil {
		r.overloaded(w, err)
		return
	}
	r.accepted(keyPrefix, SignalTraces, result)

	writeExportResponse(w, isJSON, result.rejected)
}

// rejected and accepted are the two observer calls, wrapped so every call site
// does not repeat the nil check.
func (r *httpReceiver) rejected(keyPrefix, detail string) {
	if r.opts.Observer != nil {
		r.opts.Observer.IngestRejected(keyPrefix, detail)
	}
}

func (r *httpReceiver) accepted(keyPrefix string, signal Signal, result consumeResult) {
	if r.opts.Observer == nil || result.accepted == 0 {
		return
	}
	r.opts.Observer.IngestAccepted(keyPrefix, signal, result.services, result.accepted)
}

func writeExportResponse(w http.ResponseWriter, isJSON bool, rejected int64) {
	resp := &coltracev1.ExportTraceServiceResponse{}
	if rejected > 0 {
		resp.PartialSuccess = &coltracev1.ExportTracePartialSuccess{
			RejectedSpans: rejected,
			ErrorMessage:  "spans with a missing or malformed trace or span id were dropped",
		}
	}
	writeProtoResponse(w, isJSON, resp)
}

// negotiate reports whether the request is JSON and whether it is supported.
func negotiate(contentType string) (isJSON, ok bool) {
	mediaType := strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])
	switch strings.ToLower(mediaType) {
	case contentTypeProtobuf:
		return false, true
	case contentTypeJSON:
		return true, true
	default:
		return false, false
	}
}

type bodyTooLargeError struct{ limit int64 }

func (e *bodyTooLargeError) Error() string {
	return fmt.Sprintf("request body exceeds %d bytes", e.limit)
}

func readBody(req *http.Request, limit int64) ([]byte, error) {
	// Read one byte past the limit so an oversized body is detected rather than
	// silently truncated into a malformed-protobuf error.
	reader := io.LimitReader(req.Body, limit+1)

	if strings.EqualFold(req.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(reader)
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		defer zr.Close()
		reader = io.LimitReader(zr, limit+1)
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, &bodyTooLargeError{limit: limit}
	}
	return body, nil
}

// --- gRPC -------------------------------------------------------------------

// GRPCReceiver implements the OTLP trace service.
type GRPCReceiver struct {
	coltracev1.UnimplementedTraceServiceServer
	opts     ReceiverOptions
	counters counters
}

func NewGRPCReceiver(opts ReceiverOptions) *GRPCReceiver {
	opts.applyDefaults()
	return &GRPCReceiver{opts: opts}
}

// Register attaches the receiver to a gRPC server.
func (r *GRPCReceiver) Register(server *grpc.Server) {
	coltracev1.RegisterTraceServiceServer(server, r)
}

func (r *GRPCReceiver) Stats() ReceiverStats { return r.counters.stats() }

func (r *GRPCReceiver) Export(
	_ context.Context,
	req *coltracev1.ExportTraceServiceRequest,
) (*coltracev1.ExportTraceServiceResponse, error) {
	r.counters.requests.Add(1)

	result, err := consume(r.opts.Consumer, &r.counters, req)
	if err != nil {
		r.opts.Logger.Warn("refused OTLP request", "error", err)
		// ResourceExhausted is the code the OTLP spec designates as retryable
		// backpressure; agents already implement backoff for it.
		return nil, status.Error(codes.ResourceExhausted, "pipeline is overloaded, retry later")
	}
	// Reported with no key prefix: this transport has no credential check yet,
	// so claiming one would attribute somebody else's spans to a key.
	if r.opts.Observer != nil && result.accepted > 0 {
		r.opts.Observer.IngestAccepted("", SignalTraces, result.services, result.accepted)
	}

	resp := &coltracev1.ExportTraceServiceResponse{}
	if result.rejected > 0 {
		resp.PartialSuccess = &coltracev1.ExportTracePartialSuccess{
			RejectedSpans: result.rejected,
			ErrorMessage:  "spans with a missing or malformed trace or span id were dropped",
		}
	}
	return resp, nil
}
