package main

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"time"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
)

// One request through the estate, as the spans its services would report:
// a server span in every service it reaches, a client span in the caller
// for every call, and a client span for every database call (databases are
// not instrumented, which is why the collector infers them from the caller).

const maxDepth = 8

type spanOut struct {
	service int // index into estate.services
	span    *tracev1.Span
}

type tracer struct {
	e   *estate
	rng *rand.Rand
}

func (t *tracer) id8() []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, t.rng.Uint64()|1)
	return b
}

func (t *tracer) id16() []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint64(b, t.rng.Uint64()|1)
	binary.BigEndian.PutUint64(b[8:], t.rng.Uint64())
	return b
}

// trace builds one request entering at a door. end is when it finished.
func (t *tracer) trace(door int, end time.Time) []spanOut {
	var out []spanOut
	traceID := t.id16()
	t.serve(door, traceID, nil, end, 0, &out)
	return out
}

// serve emits the server span of svc and everything it calls, finishing at
// end, and returns the span's duration.
func (t *tracer) serve(idx int, traceID, parent []byte, end time.Time, depth int, out *[]spanOut) time.Duration {
	svc := &t.e.services[idx]
	spanID := t.id8()
	own := jitter(t.rng, svc.baseMs)
	failed := t.rng.Float64() < svc.errRate

	// Children run one after another inside the parent, ending before it.
	cursor := end.Add(-time.Duration(own * 0.3 * float64(time.Millisecond)))
	var children time.Duration
	if depth < maxDepth {
		for _, callee := range svc.calls {
			if t.rng.IntN(10) < 2 { // not every request calls everything
				continue
			}
			clientID := t.id8()
			child := t.serve(callee, traceID, clientID, cursor.Add(-time.Millisecond/2), depth+1, out)
			span := t.span(traceID, clientID, spanID, "HTTP POST", tracev1.Span_SPAN_KIND_CLIENT, cursor.Add(-child-time.Millisecond), cursor, false)
			span.Attributes = append(span.Attributes, str("http.request.method", "POST"), str("peer.service", t.e.services[callee].name))
			*out = append(*out, spanOut{service: idx, span: span})
			cursor = cursor.Add(-child - time.Millisecond)
			children += child + time.Millisecond
		}
		for _, b := range svc.backends {
			db := &t.e.backends[b]
			d := time.Duration(jitter(t.rng, 1.5) * float64(time.Millisecond))
			op := db.ops[t.rng.IntN(len(db.ops))]
			kind := tracev1.Span_SPAN_KIND_CLIENT
			if db.kind == "messaging" {
				kind = tracev1.Span_SPAN_KIND_PRODUCER
			}
			span := t.span(traceID, t.id8(), spanID, op, kind, cursor.Add(-d), cursor, false)
			if db.kind == "messaging" {
				span.Attributes = append(span.Attributes, str("messaging.system", db.system), str("messaging.operation", op))
			} else {
				span.Attributes = append(span.Attributes, str("db.system", db.system), str("db.operation", op), str("db.statement", op+" ... WHERE id = ?"))
			}
			span.Attributes = append(span.Attributes, str("peer.service", db.name))
			*out = append(*out, spanOut{service: idx, span: span})
			cursor = cursor.Add(-d)
			children += d
		}
	}

	total := time.Duration(own*float64(time.Millisecond)) + children
	route := svc.routes[t.rng.IntN(len(svc.routes))]
	span := t.span(traceID, spanID, parent, "POST "+route, tracev1.Span_SPAN_KIND_SERVER, end.Add(-total), end, failed)
	code := int64(200)
	if failed {
		code = 500
		if t.rng.IntN(4) == 0 {
			code = 503
		}
	} else if t.rng.IntN(100) == 0 {
		code = 404
	}
	span.Attributes = append(span.Attributes,
		str("http.request.method", "POST"), str("http.route", route), num("http.response.status_code", code))
	if failed {
		span.Events = append(span.Events, &tracev1.Span_Event{
			TimeUnixNano: uint64(end.UnixNano()),
			Name:         "exception",
			Attributes:   []*commonv1.KeyValue{str("exception.type", "UpstreamError"), str("exception.message", "upstream returned 500")},
		})
	}
	*out = append(*out, spanOut{service: idx, span: span})
	return total
}

func (t *tracer) span(traceID, spanID, parent []byte, name string, kind tracev1.Span_SpanKind, start, end time.Time, failed bool) *tracev1.Span {
	s := &tracev1.Span{
		TraceId:           traceID,
		SpanId:            spanID,
		ParentSpanId:      parent,
		Name:              name,
		Kind:              kind,
		StartTimeUnixNano: uint64(start.UnixNano()),
		EndTimeUnixNano:   uint64(end.UnixNano()),
	}
	if failed {
		s.Status = &tracev1.Status{Code: tracev1.Status_STATUS_CODE_ERROR, Message: "internal error"}
	}
	return s
}

// jitter is a long-tailed duration around a base, in milliseconds: most
// requests near the base, a few several times it — the shape real latency has.
func jitter(rng *rand.Rand, base float64) float64 {
	return base * math.Exp(rng.NormFloat64()*0.45)
}

func resourceOf(svc *service, env string) *resourcev1.Resource {
	return &resourcev1.Resource{Attributes: []*commonv1.KeyValue{
		str("service.name", svc.name),
		str("service.namespace", svc.app),
		str("deployment.environment", env),
		str("service.version", "1.0.0"),
		str("telemetry.sdk.language", svc.language),
	}}
}

func str(key, value string) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: key, Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: value}}}
}

func num(key string, value int64) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: key, Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: value}}}
}
