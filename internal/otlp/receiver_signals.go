package otlp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	collogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
)

// LogConsumer and MetricConsumer receive decoded records.
// pipeline.Ingress[model.LogRecord] and pipeline.Ingress[model.MetricPoint]
// implement them.
//
// They are separate interfaces rather than one generic Consumer because the
// three signals get three pipelines: a flood of debug logs must not push the
// traces an incident is being diagnosed from out of a shared buffer.
type LogConsumer interface {
	Push(records []model.LogRecord) error
}

// MetricConsumer receives decoded metric points.
type MetricConsumer interface {
	Push(points []model.MetricPoint) error
}

// --- HTTP -------------------------------------------------------------------

// readRequest performs the transport half of an OTLP/HTTP request: content
// negotiation, the size-limited read, and the JSON identifier fix-up. It writes
// the error response itself and reports ok=false when it has.
//
// The three signal handlers differ only in which protobuf they unmarshal into
// and what their partial-success field is called, so everything before that is
// here rather than copied three times.
func (r *httpReceiver) readRequest(
	w http.ResponseWriter,
	req *http.Request,
	cnt *counters,
	msg proto.Message,
) (isJSON, ok bool) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "only POST is supported", http.StatusMethodNotAllowed)
		return false, false
	}
	cnt.requests.Add(1)

	keyPrefix := KeyPrefixFromContext(req.Context())

	isJSON, supported := negotiate(req.Header.Get("Content-Type"))
	if !supported {
		r.rejected(keyPrefix, "unsupported content type "+req.Header.Get("Content-Type"))
		http.Error(w, "expected application/x-protobuf or application/json",
			http.StatusUnsupportedMediaType)
		return false, false
	}

	body, err := readBody(req, r.opts.MaxRequestBytes)
	if err != nil {
		cnt.badRequest.Add(1)
		r.rejected(keyPrefix, err.Error())
		var tooLarge *bodyTooLargeError
		if errors.As(err, &tooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return false, false
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false, false
	}

	if isJSON {
		// OTLP/JSON carries identifiers as hex, not the base64 protojson
		// expects. Logs have the same trace_id and span_id fields spans do, so
		// the same normalisation applies.
		var normalized []byte
		normalized, err = normalizeJSONIDs(body)
		if err == nil {
			err = (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(normalized, msg)
		}
	} else {
		err = proto.Unmarshal(body, msg)
	}
	if err != nil {
		cnt.badRequest.Add(1)
		r.rejected(keyPrefix, "malformed OTLP payload: "+err.Error())
		http.Error(w, "malformed OTLP payload: "+err.Error(), http.StatusBadRequest)
		return false, false
	}

	return isJSON, true
}

func (r *httpReceiver) handleLogs(w http.ResponseWriter, req *http.Request) {
	var exportReq collogsv1.ExportLogsServiceRequest
	isJSON, ok := r.readRequest(w, req, &r.logs, &exportReq)
	if !ok {
		return
	}

	keyPrefix := KeyPrefixFromContext(req.Context())
	result, err := consumeLogs(r.opts.LogConsumer, &r.logs, &exportReq)
	if err != nil {
		r.overloaded(w, err)
		return
	}
	r.accepted(keyPrefix, SignalLogs, result)

	resp := &collogsv1.ExportLogsServiceResponse{}
	if result.rejected > 0 {
		resp.PartialSuccess = &collogsv1.ExportLogsPartialSuccess{
			RejectedLogRecords: result.rejected,
			ErrorMessage:       "log records with no body and no attributes were dropped",
		}
	}
	writeProtoResponse(w, isJSON, resp)
}

func (r *httpReceiver) handleMetrics(w http.ResponseWriter, req *http.Request) {
	var exportReq colmetricsv1.ExportMetricsServiceRequest
	isJSON, ok := r.readRequest(w, req, &r.metrics, &exportReq)
	if !ok {
		return
	}

	keyPrefix := KeyPrefixFromContext(req.Context())
	result, err := consumeMetrics(r.opts.MetricConsumer, &r.metrics, &exportReq)
	if err != nil {
		r.overloaded(w, err)
		return
	}
	r.accepted(keyPrefix, SignalMetrics, result)

	resp := &colmetricsv1.ExportMetricsServiceResponse{}
	if result.rejected > 0 {
		resp.PartialSuccess = &colmetricsv1.ExportMetricsPartialSuccess{
			RejectedDataPoints: result.rejected,
			// Named rather than summarised: an operator whose summaries are
			// being dropped needs to know it is the metric type and not a
			// transport fault, or they will go looking in the wrong place.
			ErrorMessage: "summary and exponential histogram points are not stored",
		}
	}
	writeProtoResponse(w, isJSON, resp)
}

// overloaded answers a full pipeline. Not a rejection: the payload was fine,
// and counting it against the sender's key would send them looking for a fault
// on their side.
func (r *httpReceiver) overloaded(w http.ResponseWriter, err error) {
	w.Header().Set("Retry-After", fmt.Sprint(r.opts.RetryAfterSeconds))
	http.Error(w, "pipeline is overloaded, retry later", http.StatusTooManyRequests)
	r.opts.Logger.Warn("refused OTLP request", "error", err)
}

func writeProtoResponse(w http.ResponseWriter, isJSON bool, resp proto.Message) {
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

// --- decode and push --------------------------------------------------------

func consumeLogs(c LogConsumer, cnt *counters, req *collogsv1.ExportLogsServiceRequest) (consumeResult, error) {
	var result consumeResult

	total := countLogRecords(req.GetResourceLogs())
	records := DecodeLogs(req.GetResourceLogs())

	result.rejected = int64(total - len(records))
	if result.rejected > 0 {
		cnt.rejected.Add(uint64(result.rejected))
	}
	if len(records) == 0 {
		return result, nil
	}

	if err := c.Push(records); err != nil {
		cnt.refused.Add(uint64(len(records)))
		return result, err
	}

	cnt.accepted.Add(uint64(len(records)))
	result.accepted = len(records)
	result.services = servicesOf(records, func(r model.LogRecord) ServiceRef {
		return ServiceRef{Name: r.ServiceName, Environment: r.DeploymentEnv,
			Namespace: r.ResourceAttributes[NamespaceAttribute]}
	})
	return result, nil
}

func consumeMetrics(c MetricConsumer, cnt *counters, req *colmetricsv1.ExportMetricsServiceRequest) (consumeResult, error) {
	var result consumeResult

	points, rejected := DecodeMetrics(req.GetResourceMetrics())

	result.rejected = int64(rejected)
	if rejected > 0 {
		cnt.rejected.Add(uint64(rejected))
	}
	if len(points) == 0 {
		return result, nil
	}

	if err := c.Push(points); err != nil {
		cnt.refused.Add(uint64(len(points)))
		return result, err
	}

	cnt.accepted.Add(uint64(len(points)))
	result.accepted = len(points)
	result.services = servicesOf(points, func(p model.MetricPoint) ServiceRef {
		return ServiceRef{Name: p.ServiceName, Environment: p.DeploymentEnv,
			Namespace: p.ResourceAttributes[NamespaceAttribute]}
	})
	return result, nil
}

// servicesOf lists the distinct services a batch named, in the order they first
// appear. The order is stable so a test can assert on it, and the count is
// small: a batch carries one service in the common case and a handful when it
// comes from a shared collector.
func servicesOf[T any](batch []T, ref func(T) ServiceRef) []ServiceRef {
	seen := make(map[ServiceRef]struct{}, 4)
	services := make([]ServiceRef, 0, 4)
	for i := range batch {
		service := ref(batch[i])
		if service.Name == "" {
			continue
		}
		if _, ok := seen[service]; ok {
			continue
		}
		seen[service] = struct{}{}
		services = append(services, service)
	}
	return services
}

func countLogRecords(resourceLogs []*logsv1.ResourceLogs) int {
	total := 0
	for _, rl := range resourceLogs {
		if rl == nil {
			continue
		}
		for _, sl := range rl.ScopeLogs {
			if sl != nil {
				total += len(sl.LogRecords)
			}
		}
	}
	return total
}

// --- gRPC -------------------------------------------------------------------

// GRPCLogsReceiver implements the OTLP logs service.
type GRPCLogsReceiver struct {
	collogsv1.UnimplementedLogsServiceServer
	opts     ReceiverOptions
	counters counters
}

func NewGRPCLogsReceiver(opts ReceiverOptions) *GRPCLogsReceiver {
	opts.applyDefaults()
	return &GRPCLogsReceiver{opts: opts}
}

func (r *GRPCLogsReceiver) Register(server *grpc.Server) {
	collogsv1.RegisterLogsServiceServer(server, r)
}

func (r *GRPCLogsReceiver) Stats() ReceiverStats { return r.counters.stats() }

func (r *GRPCLogsReceiver) Export(
	_ context.Context,
	req *collogsv1.ExportLogsServiceRequest,
) (*collogsv1.ExportLogsServiceResponse, error) {
	r.counters.requests.Add(1)

	result, err := consumeLogs(r.opts.LogConsumer, &r.counters, req)
	if err != nil {
		r.opts.Logger.Warn("refused OTLP logs request", "error", err)
		return nil, status.Error(codes.ResourceExhausted, "pipeline is overloaded, retry later")
	}
	if r.opts.Observer != nil && result.accepted > 0 {
		r.opts.Observer.IngestAccepted("", SignalLogs, result.services, result.accepted)
	}

	resp := &collogsv1.ExportLogsServiceResponse{}
	if result.rejected > 0 {
		resp.PartialSuccess = &collogsv1.ExportLogsPartialSuccess{
			RejectedLogRecords: result.rejected,
			ErrorMessage:       "log records with no body and no attributes were dropped",
		}
	}
	return resp, nil
}

// GRPCMetricsReceiver implements the OTLP metrics service.
type GRPCMetricsReceiver struct {
	colmetricsv1.UnimplementedMetricsServiceServer
	opts     ReceiverOptions
	counters counters
}

func NewGRPCMetricsReceiver(opts ReceiverOptions) *GRPCMetricsReceiver {
	opts.applyDefaults()
	return &GRPCMetricsReceiver{opts: opts}
}

func (r *GRPCMetricsReceiver) Register(server *grpc.Server) {
	colmetricsv1.RegisterMetricsServiceServer(server, r)
}

func (r *GRPCMetricsReceiver) Stats() ReceiverStats { return r.counters.stats() }

func (r *GRPCMetricsReceiver) Export(
	_ context.Context,
	req *colmetricsv1.ExportMetricsServiceRequest,
) (*colmetricsv1.ExportMetricsServiceResponse, error) {
	r.counters.requests.Add(1)

	result, err := consumeMetrics(r.opts.MetricConsumer, &r.counters, req)
	if err != nil {
		r.opts.Logger.Warn("refused OTLP metrics request", "error", err)
		return nil, status.Error(codes.ResourceExhausted, "pipeline is overloaded, retry later")
	}
	if r.opts.Observer != nil && result.accepted > 0 {
		r.opts.Observer.IngestAccepted("", SignalMetrics, result.services, result.accepted)
	}

	resp := &colmetricsv1.ExportMetricsServiceResponse{}
	if result.rejected > 0 {
		resp.PartialSuccess = &colmetricsv1.ExportMetricsPartialSuccess{
			RejectedDataPoints: result.rejected,
			ErrorMessage:       "summary and exponential histogram points are not stored",
		}
	}
	return resp, nil
}
