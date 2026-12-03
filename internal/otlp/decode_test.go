package otlp

import (
	"strings"
	"testing"
	"time"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/helios-io/helios/internal/model"
)

func strAttr(k, v string) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: k, Value: &commonv1.AnyValue{
		Value: &commonv1.AnyValue_StringValue{StringValue: v}}}
}

func intAttr(k string, v int64) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: k, Value: &commonv1.AnyValue{
		Value: &commonv1.AnyValue_IntValue{IntValue: v}}}
}

var (
	traceID = []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
		0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	spanID   = []byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11}
	parentID = []byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22}
)

// resourceSpans wraps one span with the given resource and span attributes.
func resourceSpans(resAttrs []*commonv1.KeyValue, span *tracev1.Span) []*tracev1.ResourceSpans {
	return []*tracev1.ResourceSpans{{
		Resource: &resourcev1.Resource{Attributes: resAttrs},
		ScopeSpans: []*tracev1.ScopeSpans{{
			Scope: &commonv1.InstrumentationScope{Name: "test-scope", Version: "1.0"},
			Spans: []*tracev1.Span{span},
		}},
	}}
}

func basicSpan() *tracev1.Span {
	start := time.Date(2026, 8, 30, 14, 22, 10, 0, time.UTC)
	return &tracev1.Span{
		TraceId:           traceID,
		SpanId:            spanID,
		ParentSpanId:      parentID,
		Name:              "POST /checkout",
		Kind:              tracev1.Span_SPAN_KIND_SERVER,
		StartTimeUnixNano: uint64(start.UnixNano()),
		EndTimeUnixNano:   uint64(start.Add(310 * time.Millisecond).UnixNano()),
		Status:            &tracev1.Status{Code: tracev1.Status_STATUS_CODE_ERROR, Message: "boom"},
	}
}

func decodeOne(t *testing.T, resAttrs []*commonv1.KeyValue, span *tracev1.Span) model.Span {
	t.Helper()
	spans := Decode(resourceSpans(resAttrs, span))
	if len(spans) != 1 {
		t.Fatalf("decoded %d spans, want 1", len(spans))
	}
	return spans[0]
}

func TestDecode_CoreFields(t *testing.T) {
	got := decodeOne(t, []*commonv1.KeyValue{
		strAttr("service.name", "checkout"),
		strAttr("service.version", "v2.4.1"),
		strAttr("service.instance.id", "checkout-7d9"),
		strAttr("deployment.environment", "production"),
	}, basicSpan())

	if got.ServiceName != "checkout" {
		t.Errorf("ServiceName = %q", got.ServiceName)
	}
	if got.ServiceVersion != "v2.4.1" {
		t.Errorf("ServiceVersion = %q", got.ServiceVersion)
	}
	if got.ServiceInstanceID != "checkout-7d9" {
		t.Errorf("ServiceInstanceID = %q", got.ServiceInstanceID)
	}
	if got.DeploymentEnv != "production" {
		t.Errorf("DeploymentEnv = %q", got.DeploymentEnv)
	}
	if got.Name != "POST /checkout" {
		t.Errorf("Name = %q", got.Name)
	}
	if got.Kind != model.KindServer {
		t.Errorf("Kind = %v, want server", got.Kind)
	}
	if got.StatusCode != model.StatusError {
		t.Errorf("StatusCode = %v, want error", got.StatusCode)
	}
	if got.StatusMessage != "boom" {
		t.Errorf("StatusMessage = %q", got.StatusMessage)
	}
	if got.DurationNS != uint64(310*time.Millisecond) {
		t.Errorf("DurationNS = %d, want %d", got.DurationNS, 310*time.Millisecond)
	}
	if got.TraceID.String() != "0123456789abcdef0123456789abcdef" {
		t.Errorf("TraceID = %s", got.TraceID)
	}
	if got.SpanID.String() != "1111111111111111" {
		t.Errorf("SpanID = %s", got.SpanID)
	}
	if got.ScopeName != "test-scope" || got.ScopeVersion != "1.0" {
		t.Errorf("scope = %q/%q", got.ScopeName, got.ScopeVersion)
	}
}

func TestDecode_MissingServiceNameGetsFallback(t *testing.T) {
	got := decodeOne(t, nil, basicSpan())
	if got.ServiceName != "unknown_service" {
		t.Errorf("ServiceName = %q, want unknown_service", got.ServiceName)
	}
}

func TestDecode_DeploymentEnvironmentAcceptsBothConventions(t *testing.T) {
	// The attribute was renamed in semconv 1.27. Agents in the wild send both.
	oldKey := decodeOne(t, []*commonv1.KeyValue{
		strAttr("deployment.environment", "staging")}, basicSpan())
	newKey := decodeOne(t, []*commonv1.KeyValue{
		strAttr("deployment.environment.name", "staging")}, basicSpan())

	if oldKey.DeploymentEnv != "staging" {
		t.Errorf("deployment.environment ignored: %q", oldKey.DeploymentEnv)
	}
	if newKey.DeploymentEnv != "staging" {
		t.Errorf("deployment.environment.name ignored: %q", newKey.DeploymentEnv)
	}
}

func TestDecode_HoistsHTTPAttributes_LegacyConvention(t *testing.T) {
	span := basicSpan()
	span.Attributes = []*commonv1.KeyValue{
		strAttr("http.method", "POST"),
		strAttr("http.route", "/checkout"),
		strAttr("http.url", "https://shop.example/checkout"),
		intAttr("http.status_code", 500),
		strAttr("net.peer.name", "payment.internal"),
	}

	got := decodeOne(t, nil, span)

	if got.HTTPMethod != "POST" {
		t.Errorf("HTTPMethod = %q", got.HTTPMethod)
	}
	if got.HTTPRoute != "/checkout" {
		t.Errorf("HTTPRoute = %q", got.HTTPRoute)
	}
	if got.HTTPURL != "https://shop.example/checkout" {
		t.Errorf("HTTPURL = %q", got.HTTPURL)
	}
	if got.HTTPStatusCode != 500 {
		t.Errorf("HTTPStatusCode = %d", got.HTTPStatusCode)
	}
	if got.NetPeerName != "payment.internal" {
		t.Errorf("NetPeerName = %q", got.NetPeerName)
	}
}

func TestDecode_HoistsHTTPAttributes_CurrentConvention(t *testing.T) {
	span := basicSpan()
	span.Attributes = []*commonv1.KeyValue{
		strAttr("http.request.method", "POST"),
		strAttr("http.route", "/checkout"),
		strAttr("url.full", "https://shop.example/checkout"),
		intAttr("http.response.status_code", 500),
		strAttr("server.address", "payment.internal"),
	}

	got := decodeOne(t, nil, span)

	if got.HTTPMethod != "POST" {
		t.Errorf("HTTPMethod = %q", got.HTTPMethod)
	}
	if got.HTTPURL != "https://shop.example/checkout" {
		t.Errorf("HTTPURL = %q", got.HTTPURL)
	}
	if got.HTTPStatusCode != 500 {
		t.Errorf("HTTPStatusCode = %d", got.HTTPStatusCode)
	}
	if got.NetPeerName != "payment.internal" {
		t.Errorf("NetPeerName = %q", got.NetPeerName)
	}
}

func TestDecode_HoistsDatabaseAttributes_BothConventions(t *testing.T) {
	legacy := basicSpan()
	legacy.Attributes = []*commonv1.KeyValue{
		strAttr("db.system", "postgresql"),
		strAttr("db.name", "orders"),
		strAttr("db.operation", "SELECT"),
		strAttr("db.statement", "SELECT * FROM orders WHERE id = $1"),
	}
	current := basicSpan()
	current.Attributes = []*commonv1.KeyValue{
		strAttr("db.system.name", "postgresql"),
		strAttr("db.namespace", "orders"),
		strAttr("db.operation.name", "SELECT"),
		strAttr("db.query.text", "SELECT * FROM orders WHERE id = $1"),
	}

	for name, span := range map[string]*tracev1.Span{"legacy": legacy, "current": current} {
		t.Run(name, func(t *testing.T) {
			got := decodeOne(t, nil, span)
			if got.DBSystem != "postgresql" {
				t.Errorf("DBSystem = %q", got.DBSystem)
			}
			if got.DBName != "orders" {
				t.Errorf("DBName = %q", got.DBName)
			}
			if got.DBOperation != "SELECT" {
				t.Errorf("DBOperation = %q", got.DBOperation)
			}
			if got.DBStatement == "" {
				t.Error("DBStatement is empty")
			}
		})
	}
}

func TestDecode_PromotedAttributesAreRemovedFromTheMap(t *testing.T) {
	// Storing a promoted attribute in both the column and the map would double
	// the bytes on disk for the highest-cardinality fields.
	span := basicSpan()
	span.Attributes = []*commonv1.KeyValue{
		strAttr("http.method", "POST"),
		strAttr("db.system", "postgresql"),
		strAttr("user.tier", "gold"),
	}

	got := decodeOne(t, nil, span)

	for _, promoted := range []string{"http.method", "db.system"} {
		if _, ok := got.Attributes[promoted]; ok {
			t.Errorf("promoted attribute %q was also kept in the map", promoted)
		}
	}
	if got.Attributes["user.tier"] != "gold" {
		t.Errorf("unpromoted attribute lost: %v", got.Attributes)
	}
}

func TestDecode_ResourceAttributesAreKept(t *testing.T) {
	got := decodeOne(t, []*commonv1.KeyValue{
		strAttr("service.name", "checkout"),
		strAttr("k8s.pod.name", "checkout-7d9-abc"),
	}, basicSpan())

	if got.ResourceAttributes["k8s.pod.name"] != "checkout-7d9-abc" {
		t.Errorf("resource attributes = %v", got.ResourceAttributes)
	}
}

func TestDecode_SpanKindMapping(t *testing.T) {
	tests := map[tracev1.Span_SpanKind]model.Kind{
		tracev1.Span_SPAN_KIND_UNSPECIFIED: model.KindUnspecified,
		tracev1.Span_SPAN_KIND_INTERNAL:    model.KindInternal,
		tracev1.Span_SPAN_KIND_SERVER:      model.KindServer,
		tracev1.Span_SPAN_KIND_CLIENT:      model.KindClient,
		tracev1.Span_SPAN_KIND_PRODUCER:    model.KindProducer,
		tracev1.Span_SPAN_KIND_CONSUMER:    model.KindConsumer,
	}
	for in, want := range tests {
		span := basicSpan()
		span.Kind = in
		if got := decodeOne(t, nil, span).Kind; got != want {
			t.Errorf("kind %v decoded to %v, want %v", in, got, want)
		}
	}
}

// confluent-kafka's Python instrumentation wraps every poll in a consumer
// span named "recv", with no attributes, and starts each message's own
// consumer span under it. The wrapper is the time spent waiting for a message,
// up to the poll timeout: counted as an entry point, a worker whose real work
// took 50ms read as a 950ms service (seen on a real broker).
func TestDecode_ConfluentKafkaPollWrapperIsNotAnEntryPoint(t *testing.T) {
	decode := func(name string, attrs ...*commonv1.KeyValue) model.Span {
		span := basicSpan()
		span.ParentSpanId = nil
		span.Name = name
		span.Kind = tracev1.Span_SPAN_KIND_CONSUMER
		span.Attributes = attrs
		rs := resourceSpans(nil, span)
		rs[0].ScopeSpans[0].Scope.Name = "opentelemetry.instrumentation.confluent_kafka"
		spans := Decode(rs)
		if len(spans) != 1 {
			t.Fatalf("decoded %d spans, want 1", len(spans))
		}
		return spans[0]
	}
	if got := decode("recv").Kind; got != model.KindInternal {
		t.Errorf("poll wrapper decoded as %v, want internal", got)
	}
	// The message's own span is the work, and stays a consumer.
	if got := decode("orders process", strAttr("messaging.system", "kafka")).Kind; got != model.KindConsumer {
		t.Errorf("processing span decoded as %v, want consumer", got)
	}
	// A "recv" that says what it received is a message, not a wait.
	if got := decode("recv", strAttr("messaging.system", "kafka")).Kind; got != model.KindConsumer {
		t.Errorf("recv with messaging attributes decoded as %v, want consumer", got)
	}
}

// Next.js opens a server span for each pass it makes over a request, and a
// pass that hands the request on ends its span with next.bubble=true. That span
// answered nothing: counted as a server span it doubles the service's calls and
// lists a second transaction for every request.
func TestDecode_BubbledNextJSServerSpanIsNotAnEntryPoint(t *testing.T) {
	span := basicSpan()
	span.ParentSpanId = nil
	span.Name = "GET"
	span.Attributes = []*commonv1.KeyValue{
		{Key: "next.bubble", Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_BoolValue{BoolValue: true}}},
		strAttr("next.span_type", "BaseServer.handleRequest"),
	}
	got := decodeOne(t, nil, span)
	if got.Kind != model.KindInternal {
		t.Errorf("bubbled server span decoded as %v, want internal", got.Kind)
	}
	if got.Attributes["next.bubble"] != "true" {
		t.Errorf("next.bubble = %q, want it kept so the span still says why", got.Attributes["next.bubble"])
	}

	// The pass that did answer is left alone.
	served := basicSpan()
	served.Attributes = []*commonv1.KeyValue{strAttr("next.span_type", "BaseServer.handleRequest")}
	if got := decodeOne(t, nil, served).Kind; got != model.KindServer {
		t.Errorf("served request decoded as %v, want server", got)
	}
}

// An HTTP server with no router (Node's http module, a bare WSGI app) cannot
// name a route, so its SDK names the span after the method alone. Every request
// to the service was one transaction called "GET": bugshop's gateway served
// six endpoints and listed two transactions, GET and POST.
func TestDecode_MethodOnlyServerSpanIsNamedByItsPath(t *testing.T) {
	cases := []struct {
		name  string
		attrs []*commonv1.KeyValue
		want  string
	}{
		{"current semconv", []*commonv1.KeyValue{strAttr("http.request.method", "GET"), strAttr("url.path", "/api/products/27")}, "GET /api/products/{id}"},
		{"legacy target with query", []*commonv1.KeyValue{strAttr("http.method", "POST"), strAttr("http.target", "/api/checkout?coupon=X#top")}, "POST /api/checkout"},
		{"full url only", []*commonv1.KeyValue{strAttr("http.method", "GET"), strAttr("http.url", "http://shop:8300/orders/0f8fad5b-d9cb-469f-a165-70867728950e")}, "GET /orders/{uuid}"},
		{"route wins", []*commonv1.KeyValue{strAttr("http.method", "GET"), strAttr("http.route", "/p/:id"), strAttr("url.path", "/p/3")}, "GET"},
		{"no path", []*commonv1.KeyValue{strAttr("http.method", "GET")}, "GET"},
	}
	for _, c := range cases {
		span := basicSpan()
		span.Name = "GET"
		if c.attrs[0].Value.GetStringValue() == "POST" {
			span.Name = "POST"
		}
		span.Attributes = c.attrs
		if got := decodeOne(t, nil, span).Name; got != c.want {
			t.Errorf("%s: name = %q, want %q", c.name, got, c.want)
		}
	}

	// A span already named by its SDK, and a client span, keep their names.
	named := basicSpan()
	named.Attributes = []*commonv1.KeyValue{strAttr("http.method", "POST"), strAttr("url.path", "/checkout/9")}
	if got := decodeOne(t, nil, named).Name; got != "POST /checkout" {
		t.Errorf("named span renamed to %q", got)
	}
	client := basicSpan()
	client.Name = "GET"
	client.Kind = tracev1.Span_SPAN_KIND_CLIENT
	client.Attributes = []*commonv1.KeyValue{strAttr("http.method", "GET"), strAttr("url.full", "http://x/a/1")}
	if got := decodeOne(t, nil, client).Name; got != "GET" {
		t.Errorf("client span renamed to %q", got)
	}
}

func TestDecode_EventsAndLinks(t *testing.T) {
	eventTime := time.Date(2026, 8, 30, 14, 22, 11, 0, time.UTC)
	span := basicSpan()
	span.Events = []*tracev1.Span_Event{{
		TimeUnixNano: uint64(eventTime.UnixNano()),
		Name:         "exception",
		Attributes:   []*commonv1.KeyValue{strAttr("exception.type", "TimeoutError")},
	}}
	span.Links = []*tracev1.Span_Link{{TraceId: traceID, SpanId: parentID}}

	got := decodeOne(t, nil, span)

	if len(got.Events) != 1 {
		t.Fatalf("decoded %d events, want 1", len(got.Events))
	}
	if got.Events[0].Name != "exception" {
		t.Errorf("event name = %q", got.Events[0].Name)
	}
	if !got.Events[0].Timestamp.Equal(eventTime) {
		t.Errorf("event time = %v, want %v", got.Events[0].Timestamp, eventTime)
	}
	if got.Events[0].Attributes["exception.type"] != "TimeoutError" {
		t.Errorf("event attributes = %v", got.Events[0].Attributes)
	}
	if len(got.Links) != 1 || got.Links[0].SpanID.String() != "2222222222222222" {
		t.Errorf("links = %+v", got.Links)
	}
}

func TestDecode_SkipsSpansWithInvalidIdentifiers(t *testing.T) {
	// A span with no trace id cannot be joined to anything. Storing it would
	// only pollute the trace index.
	bad := basicSpan()
	bad.TraceId = nil

	if got := Decode(resourceSpans(nil, bad)); len(got) != 0 {
		t.Errorf("decoded %d spans from an invalid one, want 0", len(got))
	}

	shortID := basicSpan()
	shortID.SpanId = []byte{1, 2, 3}
	if got := Decode(resourceSpans(nil, shortID)); len(got) != 0 {
		t.Errorf("decoded a span with a %d-byte span id, want 0", len(shortID.SpanId))
	}
}

func TestDecode_ClampsNegativeDuration(t *testing.T) {
	// Clock skew between start and end is common with badly instrumented
	// services; an underflowed uint64 duration would poison every percentile.
	span := basicSpan()
	span.EndTimeUnixNano = span.StartTimeUnixNano - 1000

	if got := decodeOne(t, nil, span).DurationNS; got != 0 {
		t.Errorf("DurationNS = %d, want 0 for an end before the start", got)
	}
}

func TestDecode_FlattensMultipleResourceAndScopeBatches(t *testing.T) {
	rs := []*tracev1.ResourceSpans{
		{
			Resource: &resourcev1.Resource{Attributes: []*commonv1.KeyValue{strAttr("service.name", "a")}},
			ScopeSpans: []*tracev1.ScopeSpans{
				{Spans: []*tracev1.Span{basicSpan(), basicSpan()}},
				{Spans: []*tracev1.Span{basicSpan()}},
			},
		},
		{
			Resource:   &resourcev1.Resource{Attributes: []*commonv1.KeyValue{strAttr("service.name", "b")}},
			ScopeSpans: []*tracev1.ScopeSpans{{Spans: []*tracev1.Span{basicSpan()}}},
		},
	}

	got := Decode(rs)

	if len(got) != 4 {
		t.Fatalf("decoded %d spans, want 4", len(got))
	}
	if got[0].ServiceName != "a" || got[3].ServiceName != "b" {
		t.Errorf("resource attribution wrong: %q ... %q", got[0].ServiceName, got[3].ServiceName)
	}
}

func TestAttributeValue_AllTypesBecomeStrings(t *testing.T) {
	tests := []struct {
		name string
		in   *commonv1.AnyValue
		want string
	}{
		{"string", &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: "x"}}, "x"},
		{"int", &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: -42}}, "-42"},
		{"double", &commonv1.AnyValue{Value: &commonv1.AnyValue_DoubleValue{DoubleValue: 1.5}}, "1.5"},
		{"bool", &commonv1.AnyValue{Value: &commonv1.AnyValue_BoolValue{BoolValue: true}}, "true"},
		{"bytes", &commonv1.AnyValue{Value: &commonv1.AnyValue_BytesValue{BytesValue: []byte{0xde, 0xad}}}, "dead"},
		{"nil", nil, ""},
		{
			"array",
			&commonv1.AnyValue{Value: &commonv1.AnyValue_ArrayValue{ArrayValue: &commonv1.ArrayValue{
				Values: []*commonv1.AnyValue{
					{Value: &commonv1.AnyValue_StringValue{StringValue: "a"}},
					{Value: &commonv1.AnyValue_IntValue{IntValue: 2}},
				}}}},
			`["a","2"]`,
		},
		{
			"kvlist",
			&commonv1.AnyValue{Value: &commonv1.AnyValue_KvlistValue{KvlistValue: &commonv1.KeyValueList{
				Values: []*commonv1.KeyValue{strAttr("k", "v")}}}},
			`{"k":"v"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := attributeValue(tt.in); got != tt.want {
				t.Errorf("attributeValue = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDecode_HandlesNilInputsWithoutPanicking(t *testing.T) {
	if got := Decode(nil); len(got) != 0 {
		t.Errorf("Decode(nil) returned %d spans", len(got))
	}
	if got := Decode([]*tracev1.ResourceSpans{nil, {}}); len(got) != 0 {
		t.Errorf("Decode of empty batches returned %d spans", len(got))
	}
	if got := Decode(resourceSpans(nil, nil)); len(got) != 0 {
		t.Errorf("Decode of a nil span returned %d spans", len(got))
	}
}

// Credentials are replaced before anything stores them: by key in every
// attribute map, and inside the statement and the URL. A typed number under a
// credential-looking key is not a credential.
func TestDecode_RedactsCredentialsBeforeStorage(t *testing.T) {
	span := basicSpan()
	span.Attributes = []*commonv1.KeyValue{
		strAttr("http.request.header.authorization", "Bearer abcdefghijklmnop"),
		strAttr("db.statement", "SELECT * FROM users WHERE password = 'hunter2xyz'"),
		strAttr("url.full", "https://api.example.com/v1?api_key=hunter2xyz&page=2"),
		intAttr("gen_ai.usage.input_tokens", 812),
		strAttr("http.route", "/login"),
	}
	span.Events = []*tracev1.Span_Event{{Name: "exception", Attributes: []*commonv1.KeyValue{
		strAttr("session.token", "hunter2xyz"),
		// A failed connection quotes its connection string in the message,
		// the stack and the span status alike.
		strAttr("exception.message", "connect failed: postgres://app:hunter2xyz@db:5432/app"),
		strAttr("exception.stacktrace", "Error: connect failed: postgres://app:hunter2xyz@db:5432/app\n    at connect (db.js:12:3)"),
	}}}
	span.Status = &tracev1.Status{Code: tracev1.Status_STATUS_CODE_ERROR, Message: "connect failed: postgres://app:hunter2xyz@db:5432/app"}

	got := decodeOne(t, []*commonv1.KeyValue{strAttr("service.name", "auth"), strAttr("db.password", "hunter2xyz")}, span)

	all := []string{got.DBStatement, got.HTTPURL, got.Attributes["http.request.header.authorization"],
		got.ResourceAttributes["db.password"], got.Events[0].Attributes["session.token"],
		got.Events[0].Attributes["exception.message"], got.Events[0].Attributes["exception.stacktrace"], got.StatusMessage}
	for _, value := range all {
		if strings.Contains(value, "hunter2xyz") || strings.Contains(value, "abcdefghijklmnop") {
			t.Errorf("a credential survived decoding: %q", value)
		}
	}
	if !strings.Contains(got.HTTPURL, "page=2") || got.HTTPRoute != "/login" {
		t.Errorf("redaction took more than the secret: url %q route %q", got.HTTPURL, got.HTTPRoute)
	}
	if !strings.Contains(got.StatusMessage, "db:5432") || !strings.Contains(got.Events[0].Attributes["exception.stacktrace"], "db.js:12:3") {
		t.Errorf("redaction took more than the secret: status %q", got.StatusMessage)
	}
	if got.Attributes["gen_ai.usage.input_tokens"] != "812" {
		t.Errorf("a token count was redacted: %q", got.Attributes["gen_ai.usage.input_tokens"])
	}
}
