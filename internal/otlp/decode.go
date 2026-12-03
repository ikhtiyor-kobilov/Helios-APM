// Package otlp receives OpenTelemetry traces and converts them into HELIOS
// domain spans.
//
// HELIOS speaks OTLP directly rather than embedding the OpenTelemetry Collector
// framework: the pipeline that follows (ring buffer, WAL, tail sampling,
// service graph) is the product, and wrapping it in the collector's processor
// model would hide the parts that matter.
package otlp

import (
	"net/url"
	"regexp"
	"strings"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

// unknownService is what the OpenTelemetry SDK spec mandates when a service
// name is absent. Using the same string keeps HELIOS consistent with every
// other OTLP backend.
const unknownService = "unknown_service"

// Decode flattens OTLP resource spans into domain spans.
//
// Malformed spans are dropped rather than returned as errors: a batch from a
// misbehaving agent should not cost the whole batch, and the receiver reports
// the drop count as a metric.
func Decode(resourceSpans []*tracev1.ResourceSpans) []model.Span {
	var out []model.Span

	for _, rs := range resourceSpans {
		if rs == nil {
			continue
		}

		var resourceAttrs []*commonv1.KeyValue
		if rs.Resource != nil {
			resourceAttrs = rs.Resource.Attributes
		}
		res := decodeResource(resourceAttrs)

		for _, ss := range rs.ScopeSpans {
			if ss == nil {
				continue
			}
			scopeName, scopeVersion := "", ""
			if ss.Scope != nil {
				scopeName, scopeVersion = ss.Scope.Name, ss.Scope.Version
			}

			for _, s := range ss.Spans {
				span, ok := decodeSpan(s, res, scopeName, scopeVersion)
				if !ok {
					continue
				}
				out = append(out, span)
			}
		}
	}

	return out
}

// resource is the per-resource information every span under it inherits.
type resource struct {
	serviceName    string
	serviceVersion string
	instanceID     string
	environment    string
	attributes     map[string]string
}

func decodeResource(attrs []*commonv1.KeyValue) resource {
	res := resource{
		serviceName: unknownService,
		attributes:  make(map[string]string, len(attrs)),
	}

	for _, kv := range attrs {
		if kv == nil {
			continue
		}
		value := storedValue(kv.Key, kv.Value)
		res.attributes[kv.Key] = value

		switch kv.Key {
		case "service.name":
			if value != "" {
				res.serviceName = value
			}
		case "service.version":
			res.serviceVersion = value
		case "service.instance.id":
			res.instanceID = value
		// Renamed in semconv 1.27; agents in the field still send both.
		case "deployment.environment", "deployment.environment.name":
			if value != "" {
				res.environment = value
			}
		}
	}

	return res
}

// decodeSpan converts one span.
//
// One correction is made to what the SDK said. Next.js opens a server span for
// every pass it makes over a request, each the root of its own trace, and a
// pass that hands the request on to the next ends its span with
// next.bubble=true. That span answered nothing, but as a server span it would
// be counted as a call to the service and listed as a transaction of its own:
// one health check became two calls and two transactions. It is kept, as an
// internal span, so the time the pass took is still in the trace.
func decodeSpan(s *tracev1.Span, res resource, scopeName, scopeVersion string) (model.Span, bool) {
	if s == nil || len(s.TraceId) != 16 || len(s.SpanId) != 8 {
		return model.Span{}, false
	}

	span := model.Span{
		Timestamp:          unixNano(s.StartTimeUnixNano),
		TraceFlags:         uint8(s.Flags),
		ServiceName:        res.serviceName,
		ServiceVersion:     res.serviceVersion,
		ServiceInstanceID:  res.instanceID,
		DeploymentEnv:      res.environment,
		ScopeName:          scopeName,
		ScopeVersion:       scopeVersion,
		Name:               s.Name,
		Kind:               decodeKind(s.Kind),
		DurationNS:         duration(s.StartTimeUnixNano, s.EndTimeUnixNano),
		ResourceAttributes: res.attributes,
	}
	copy(span.TraceID[:], s.TraceId)
	copy(span.SpanID[:], s.SpanId)
	if len(s.ParentSpanId) == 8 {
		copy(span.ParentSpanID[:], s.ParentSpanId)
	}

	if s.Status != nil {
		span.StatusCode = decodeStatus(s.Status.Code)
		// Free text like an exception's message, and as likely to quote a
		// connection string: redacted before anything stores it.
		span.StatusMessage = causal.RedactText(s.Status.Message)
	}

	span.Attributes = make(map[string]string, len(s.Attributes))
	for _, kv := range s.Attributes {
		if kv == nil {
			continue
		}
		if promote(&span, kv.Key, kv.Value) {
			continue
		}
		span.Attributes[kv.Key] = storedValue(kv.Key, kv.Value)
	}

	span.Events = decodeEvents(s.Events)
	span.Links = decodeLinks(s.Links)

	if span.Kind == model.KindServer && span.Attributes["next.bubble"] == "true" {
		span.Kind = model.KindInternal
	}
	if isPollWrapper(&span) {
		span.Kind = model.KindInternal
	}
	nameByPath(&span)

	return span, true
}

// nameByPath names a server span that only says its method ("GET") after the
// path it answered. Node's http module and a bare WSGI app have no router, so
// their SDKs cannot name a route: every request to such a service was one
// transaction called GET. Ids in the path are collapsed the way
// transactionNameExpr collapses them, so span_name, which the per-operation
// rollups group by, does not get one row per order number.
func nameByPath(span *model.Span) {
	if span.Kind != model.KindServer || span.HTTPRoute != "" || span.HTTPMethod == "" || span.Name != span.HTTPMethod {
		return
	}
	path := span.Attributes["url.path"]
	if path == "" {
		path = span.Attributes["http.target"]
	}
	if path == "" && span.HTTPURL != "" {
		if u, err := url.Parse(span.HTTPURL); err == nil {
			path = u.Path
		}
	}
	path, _, _ = strings.Cut(path, "?")
	path, _, _ = strings.Cut(path, "#")
	if !strings.HasPrefix(path, "/") {
		return
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = idSegment(p)
	}
	span.Name = span.HTTPMethod + " " + strings.Join(parts, "/")
}

var (
	idDigits = regexp.MustCompile(`^[0-9]+$`)
	idUUID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	idHash   = regexp.MustCompile(`^[0-9a-fA-F]{16,}$`)
	idEmail  = regexp.MustCompile(`^[^@/ ]+@[^@/ ]+[.][^@/ ]+$`)
)

// idSegment is transactionNameExpr's multiIf for one segment; keep them in step.
func idSegment(p string) string {
	switch {
	case idDigits.MatchString(p):
		return "{id}"
	case idUUID.MatchString(p):
		return "{uuid}"
	case idHash.MatchString(p):
		return "{hash}"
	case idEmail.MatchString(p):
		return "{email}"
	}
	return p
}

// isPollWrapper reports a span that only waited for messages.
//
// confluent-kafka's Python instrumentation wraps every poll in a consumer
// span named "recv" with no attributes at all, and starts each message's own
// consumer span, the one that did the work and links to the producer, under
// it. The wrapper lasts until a message arrives or the poll times out: as an
// entry point it made a worker whose work took 50ms read as a 950ms service.
// Kept as an internal span it stays in the trace and leaves every rollup. Only
// that instrumentation's bare "recv" is touched: a receive span that names its
// messaging system is a message, whoever made it.
func isPollWrapper(s *model.Span) bool {
	return s.Kind == model.KindConsumer &&
		s.ScopeName == "opentelemetry.instrumentation.confluent_kafka" &&
		s.Name == "recv" &&
		s.MessagingSystem == ""
}

// promote moves a semantic-convention attribute into its typed field and
// reports whether it did. A promoted attribute is not also stored in the map:
// these are the highest-cardinality keys in a trace, and duplicating them
// roughly doubles the bytes on disk for no query benefit.
//
// Both the legacy and current semantic conventions are accepted, because a
// real deployment always has a mix of SDK versions.
func promote(span *model.Span, key string, value *commonv1.AnyValue) bool {
	switch key {
	case "http.method", "http.request.method":
		span.HTTPMethod = attributeValue(value)
	case "http.route":
		span.HTTPRoute = attributeValue(value)
	case "http.url", "url.full":
		span.HTTPURL = redactText(attributeValue(value))
	case "http.status_code", "http.response.status_code":
		span.HTTPStatusCode = uint16(attributeInt(value))
	case "rpc.system":
		span.RPCSystem = attributeValue(value)
	case "rpc.service":
		span.RPCService = attributeValue(value)
	case "rpc.method":
		span.RPCMethod = attributeValue(value)
	case "db.system", "db.system.name":
		span.DBSystem = attributeValue(value)
	case "db.name", "db.namespace":
		span.DBName = attributeValue(value)
	case "db.operation", "db.operation.name":
		span.DBOperation = attributeValue(value)
	case "db.statement", "db.query.text":
		span.DBStatement = redactText(attributeValue(value))
	case "messaging.system":
		span.MessagingSystem = attributeValue(value)
	case "messaging.operation", "messaging.operation.type":
		span.MessagingOperation = attributeValue(value)
	case "peer.service":
		span.PeerService = attributeValue(value)
	case "net.peer.name", "server.address":
		span.NetPeerName = attributeValue(value)
	default:
		return false
	}
	return true
}

func decodeEvents(events []*tracev1.Span_Event) []model.Event {
	if len(events) == 0 {
		return nil
	}
	out := make([]model.Event, 0, len(events))
	for _, e := range events {
		if e == nil {
			continue
		}
		attrs := make(map[string]string, len(e.Attributes))
		for _, kv := range e.Attributes {
			if kv != nil {
				attrs[kv.Key] = storedValue(kv.Key, kv.Value)
			}
		}
		out = append(out, model.Event{
			Timestamp:  unixNano(e.TimeUnixNano),
			Name:       e.Name,
			Attributes: attrs,
		})
	}
	return out
}

func decodeLinks(links []*tracev1.Span_Link) []model.Link {
	if len(links) == 0 {
		return nil
	}
	out := make([]model.Link, 0, len(links))
	for _, l := range links {
		if l == nil || len(l.TraceId) != 16 || len(l.SpanId) != 8 {
			continue
		}
		var link model.Link
		copy(link.TraceID[:], l.TraceId)
		copy(link.SpanID[:], l.SpanId)
		out = append(out, link)
	}
	return out
}

func decodeKind(k tracev1.Span_SpanKind) model.Kind {
	switch k {
	case tracev1.Span_SPAN_KIND_INTERNAL:
		return model.KindInternal
	case tracev1.Span_SPAN_KIND_SERVER:
		return model.KindServer
	case tracev1.Span_SPAN_KIND_CLIENT:
		return model.KindClient
	case tracev1.Span_SPAN_KIND_PRODUCER:
		return model.KindProducer
	case tracev1.Span_SPAN_KIND_CONSUMER:
		return model.KindConsumer
	default:
		return model.KindUnspecified
	}
}

func decodeStatus(c tracev1.Status_StatusCode) model.StatusCode {
	switch c {
	case tracev1.Status_STATUS_CODE_OK:
		return model.StatusOK
	case tracev1.Status_STATUS_CODE_ERROR:
		return model.StatusError
	default:
		return model.StatusUnset
	}
}

// duration guards against clock skew. An end before the start would underflow
// into an enormous uint64 and poison every latency percentile it reaches.
func duration(startNano, endNano uint64) uint64 {
	if endNano <= startNano {
		return 0
	}
	return endNano - startNano
}
