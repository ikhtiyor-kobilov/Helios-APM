package otlp

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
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
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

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
	// every distinct service named in it.
	IngestAccepted(keyPrefix string, services []string, spans int)
	// IngestRejected reports a payload that could not be used, and why.
	IngestRejected(keyPrefix, detail string)
}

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
	Logger   *slog.Logger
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
	services []string
}

// servicesIn lists the distinct services a batch named, in the order they
// first appear. The order is stable so a test can assert on it, and the count
// is small: a batch carries one service in the common case and a handful when
// it comes from a shared collector.
func servicesIn(spans []model.Span) []string {
	seen := make(map[string]struct{}, 4)
	services := make([]string, 0, 4)
	for _, span := range spans {
		if span.ServiceName == "" {
			continue
		}
		if _, ok := seen[span.ServiceName]; ok {
			continue
		}
		seen[span.ServiceName] = struct{}{}
		services = append(services, span.ServiceName)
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
}

// NewHTTPHandler serves the OTLP/HTTP trace endpoint at /v1/traces plus a
// /health probe.
func NewHTTPHandler(opts ReceiverOptions) http.Handler {
	opts.applyDefaults()
	r := &httpReceiver{opts: opts}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/traces", r.handleTraces)
	mux.HandleFunc("/health", r.handleHealth)
	return mux
}

// Stats exposes receiver counters. Only meaningful on a handler built here.
func (r *httpReceiver) Stats() ReceiverStats { return r.counters.stats() }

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
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "only POST is supported", http.StatusMethodNotAllowed)
		return
	}
	r.counters.requests.Add(1)

	keyPrefix := KeyPrefixFromContext(req.Context())

	isJSON, ok := negotiate(req.Header.Get("Content-Type"))
	if !ok {
		r.rejected(keyPrefix, "unsupported content type "+req.Header.Get("Content-Type"))
		http.Error(w, "expected application/x-protobuf or application/json",
			http.StatusUnsupportedMediaType)
		return
	}

	body, err := readBody(req, r.opts.MaxRequestBytes)
	if err != nil {
		r.counters.badRequest.Add(1)
		r.rejected(keyPrefix, err.Error())
		var tooLarge *bodyTooLargeError
		if errors.As(err, &tooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var exportReq coltracev1.ExportTraceServiceRequest
	if isJSON {
		// OTLP/JSON is emitted by browser and edge agents that cannot link
		// protobuf. Its identifiers are hex, not the base64 protojson expects.
		var normalized []byte
		normalized, err = normalizeJSONIDs(body)
		if err == nil {
			// DiscardUnknown keeps a newer agent's extra fields from failing.
			err = (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(normalized, &exportReq)
		}
	} else {
		err = proto.Unmarshal(body, &exportReq)
	}
	if err != nil {
		r.counters.badRequest.Add(1)
		r.rejected(keyPrefix, "malformed OTLP payload: "+err.Error())
		http.Error(w, "malformed OTLP payload: "+err.Error(), http.StatusBadRequest)
		return
	}

	result, err := consume(r.opts.Consumer, &r.counters, &exportReq)
	if err != nil {
		// Not a rejection: the payload was fine and the pipeline is full. The
		// sender is being asked to retry, and counting this against their key
		// would tell them to go looking for a fault on their side.
		w.Header().Set("Retry-After", fmt.Sprint(r.opts.RetryAfterSeconds))
		http.Error(w, "pipeline is overloaded, retry later", http.StatusTooManyRequests)
		r.opts.Logger.Warn("refused OTLP request", "error", err)
		return
	}
	r.accepted(keyPrefix, result)

	writeExportResponse(w, isJSON, result.rejected)
}

// rejected and accepted are the two observer calls, wrapped so every call site
// does not repeat the nil check.
func (r *httpReceiver) rejected(keyPrefix, detail string) {
	if r.opts.Observer != nil {
		r.opts.Observer.IngestRejected(keyPrefix, detail)
	}
}

func (r *httpReceiver) accepted(keyPrefix string, result consumeResult) {
	if r.opts.Observer == nil || result.accepted == 0 {
		return
	}
	r.opts.Observer.IngestAccepted(keyPrefix, result.services, result.accepted)
}

func writeExportResponse(w http.ResponseWriter, isJSON bool, rejected int64) {
	resp := &coltracev1.ExportTraceServiceResponse{}
	if rejected > 0 {
		resp.PartialSuccess = &coltracev1.ExportTracePartialSuccess{
			RejectedSpans: rejected,
			ErrorMessage:  "spans with a missing or malformed trace or span id were dropped",
		}
	}

	var (
		payload []byte
		err     error
	)
	if isJSON {
		payload, err = protojson.Marshal(resp)
		w.Header().Set("Content-Type", contentTypeJSON)
	} else {
		payload, err = proto.Marshal(resp)
		w.Header().Set("Content-Type", contentTypeProtobuf)
	}
	if err != nil {
		http.Error(w, "encode response: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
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
		r.opts.Observer.IngestAccepted("", result.services, result.accepted)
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
