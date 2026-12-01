package rum

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	collogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/otlp"
)

type fixedApps []App

func (f fixedApps) RUMApps(context.Context) ([]App, error) { return f, nil }

type spanSink struct {
	mu    sync.Mutex
	spans []model.Span
}

func (s *spanSink) Push(spans []model.Span) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, spans...)
	return nil
}

type eventSink struct{ events []Event }

func (s *eventSink) Push(events []Event) error { s.events = append(s.events, events...); return nil }

type logSink struct{ records []model.LogRecord }

func (s *logSink) Push(records []model.LogRecord) error {
	s.records = append(s.records, records...)
	return nil
}

type observer struct {
	accepted []string
	rejected []string
}

func (o *observer) IngestAccepted(key string, signal otlp.Signal, services []otlp.ServiceRef, n int) {
	o.accepted = append(o.accepted, fmt.Sprintf("%s %s %s %d", key, signal, services[0].Name, n))
}
func (o *observer) IngestRejected(key, detail string) { o.rejected = append(o.rejected, detail) }

const (
	webKey     = "hrum_AAAAAAAAAAAAAAAAAAAAAAAA"
	phoneKey   = "hrum_BBBBBBBBBBBBBBBBBBBBBBBB"
	offKey     = "hrum_CCCCCCCCCCCCCCCCCCCCCCCC"
	chromeUA   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	pageOrigin = "https://shop.example.com"
)

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type harness struct {
	door   *Door
	spans  *spanSink
	events *eventSink
	logs   *logSink
	obs    *observer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	keys := NewKeys(fixedApps{
		{ID: 1, Name: "shop-web", Platform: PlatformWeb, PublicKey: webKey, Enabled: true,
			AllowedOrigins: []string{pageOrigin}},
		{ID: 2, Name: "shop-android", Platform: PlatformAndroid, PublicKey: phoneKey, Enabled: true},
		{ID: 3, Name: "old-site", Platform: PlatformWeb, PublicKey: offKey, Enabled: false},
	}, time.Minute, nil)
	if err := keys.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := &harness{spans: &spanSink{}, events: &eventSink{}, logs: &logSink{}, obs: &observer{}}
	h.door = NewDoor(DoorOptions{Keys: keys, Spans: h.spans, Events: h.events, Logs: h.logs, Observer: h.obs,
		Rate: 2, Burst: 3, Now: func() time.Time { return now }})
	return h
}

func (h *harness) post(path, contentType string, body []byte, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.door.ServeHTTP(rec, req)
	return rec
}

// sentAt is the browser's clock: 90 seconds behind ours.
var sentAt = now.Add(-90 * time.Second).UnixMilli()

func browserLogs() string {
	at := func(d time.Duration) string {
		return fmt.Sprint(now.Add(-90 * time.Second).Add(d).UnixNano())
	}
	return `{"resourceLogs":[{"resource":{"attributes":[
		{"key":"service.name","value":{"stringValue":"someone-else"}},
		{"key":"helios.rum.platform","value":{"stringValue":"android"}},
		{"key":"deployment.environment.name","value":{"stringValue":"production"}},
		{"key":"service.version","value":{"stringValue":"2.4.1"}},
		{"key":"helios.rum.sent_at","value":{"intValue":"` + fmt.Sprint(sentAt) + `"}}]},
	"scopeLogs":[{"scope":{"name":"helios-rum"},"logRecords":[
		{"timeUnixNano":"` + at(-5*time.Second) + `","eventName":"browser.page_view","attributes":[
			{"key":"session.id","value":{"stringValue":"s-1"}},
			{"key":"helios.rum.view.id","value":{"stringValue":"v-1"}},
			{"key":"url.path","value":{"stringValue":"/orders/1842?token=secret"}},
			{"key":"url.full","value":{"stringValue":"https://shop.example.com/orders/1842?token=secret"}},
			{"key":"helios.rum.timing.load_ms","value":{"doubleValue":1830.5}}]},
		{"timeUnixNano":"` + at(-4*time.Second) + `","eventName":"browser.web_vital","attributes":[
			{"key":"session.id","value":{"stringValue":"s-1"}},
			{"key":"url.path","value":{"stringValue":"/orders/1842"}},
			{"key":"browser.web_vital.name","value":{"stringValue":"LCP"}},
			{"key":"browser.web_vital.value","value":{"doubleValue":2650}},
			{"key":"browser.web_vital.rating","value":{"stringValue":"needs-improvement"}}]},
		{"timeUnixNano":"` + at(-3*time.Second) + `","traceId":"0af7651916cd43dd8448eb211c80319c","spanId":"b7ad6b7169203331",
			"eventName":"exception","attributes":[
			{"key":"session.id","value":{"stringValue":"s-1"}},
			{"key":"url.path","value":{"stringValue":"/orders/1842"}},
			{"key":"exception.type","value":{"stringValue":"TypeError"}},
			{"key":"exception.message","value":{"stringValue":"Cannot read properties of undefined (reading 'id')"}},
			{"key":"exception.stacktrace","value":{"stringValue":"TypeError: Cannot read properties of undefined (reading 'id')\n    at render (https://shop.example.com/assets/index-D7zvQ9LB.js?v=7&session=secret:1:2345)"}}]},
		{"timeUnixNano":"` + at(-2*time.Second) + `","body":{"stringValue":"a plain console line about https://shop.example.com/a?token=secret"},
			"attributes":[{"key":"url.query","value":{"stringValue":"token=secret"}}]}
	]}]}]}`
}

func TestDoorStoresBrowserEventsAsTheAppAndOnOurClock(t *testing.T) {
	h := newHarness(t)
	rec := h.post("/v1/rum/logs?key="+webKey, "text/plain;charset=UTF-8", []byte(browserLogs()),
		map[string]string{"Origin": pageOrigin, "User-Agent": chromeUA})
	if rec.Code != http.StatusOK || rec.Body.String() != "{}" {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != pageOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
	if len(h.events.events) != 3 {
		t.Fatalf("events = %d, want the 3 named ones", len(h.events.events))
	}
	if len(h.logs.records) != 1 || h.logs.records[0].ServiceName != "shop-web" {
		t.Fatalf("plain lines = %+v, want one, under the app's name", h.logs.records)
	}

	view, vital, exc := h.events.events[0], h.events.events[1], h.events.events[2]
	if view.App != "shop-web" || view.Platform != PlatformWeb || view.Env != "production" || view.AppVersion != "2.4.1" {
		t.Errorf("identity = %+v; the key decides the app, not the agent", view)
	}
	if view.PageURL != "/orders/1842" || view.PageRoute != "/orders/{id}" || view.Metric != "load" ||
		view.Value == nil || *view.Value != 1830.5 || view.SessionID != "s-1" || view.ViewID != "v-1" {
		t.Errorf("page view = %+v", view)
	}
	if strings.Contains(view.Attributes["url.full"], "secret") {
		t.Errorf("a query string reached storage: %q", view.Attributes["url.full"])
	}
	// The browser was 90 s behind: the page view happened 5 s before it sent.
	if want := now.Add(-5 * time.Second); !view.Timestamp.Equal(want) {
		t.Errorf("timestamp = %v, want %v (device clock corrected)", view.Timestamp, want)
	}
	if view.Browser != "Chrome" || view.OS != "Windows" || view.DeviceType != "desktop" {
		t.Errorf("user agent = %s %s %s", view.Browser, view.OS, view.DeviceType)
	}
	if vital.Metric != "lcp" || vital.Value == nil || *vital.Value != 2650 || vital.Rating != "needs-improvement" {
		t.Errorf("vital = %+v", vital)
	}
	if exc.ErrorType != "TypeError" || exc.Source != "https://shop.example.com/assets/index-D7zvQ9LB.js:1" ||
		exc.Fingerprint == 0 || exc.TraceID.IsZero() || !strings.Contains(exc.Stack, "at render") ||
		!strings.Contains(exc.Stack, "index-D7zvQ9LB.js:1:2345") || strings.Contains(exc.Stack, "secret") {
		t.Errorf("exception = %+v", exc)
	}
	if line := h.logs.records[0]; strings.Contains(line.Body, "secret") || line.Attributes["url.query"] != "" {
		t.Errorf("a query string reached storage in a plain line: %q %v", line.Body, line.Attributes)
	}
	if len(h.obs.accepted) != 1 || !strings.Contains(h.obs.accepted[0], " rum shop-web 4") {
		t.Errorf("observer = %v; want one RUM acceptance of 4 records", h.obs.accepted)
	}
}

func TestDoorTracesJoinTheSpanPipelineAsTheApp(t *testing.T) {
	h := newHarness(t)
	start := now.Add(-92 * time.Second).UnixNano()
	body := `{"resourceSpans":[{"resource":{"attributes":[
		{"key":"service.name","value":{"stringValue":"checkout-api"}},
		{"key":"helios.rum.sent_at","value":{"stringValue":"` + fmt.Sprint(sentAt) + `"}}]},
	"scopeSpans":[{"spans":[{"traceId":"0af7651916cd43dd8448eb211c80319c","spanId":"b7ad6b7169203331",
		"name":"POST https://shop.example.com/api/orders?token=secret","kind":3,"startTimeUnixNano":"` + fmt.Sprint(start) + `",
		"endTimeUnixNano":"` + fmt.Sprint(start+int64(420*time.Millisecond)) + `",
		"attributes":[{"key":"http.request.method","value":{"stringValue":"POST"}},
		{"key":"http.response.status_code","value":{"intValue":"502"}},
		{"key":"url.full","value":{"stringValue":"https://shop.example.com/api/orders?token=secret"}},
		{"key":"url.query","value":{"stringValue":"token=secret"}}],
		"events":[{"name":"exception","attributes":[
			{"key":"exception.message","value":{"stringValue":"502 from https://shop.example.com/api/orders?token=secret"}}]}]}]}]}]}`
	rec := h.post("/v1/rum/traces", "application/json", []byte(body),
		map[string]string{KeyHeader: webKey, "Origin": pageOrigin, "User-Agent": chromeUA})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(h.spans.spans) != 1 {
		t.Fatalf("spans = %d", len(h.spans.spans))
	}
	s := h.spans.spans[0]
	if s.ServiceName != "shop-web" || s.ResourceAttributes[PlatformAttribute] != "web" ||
		s.ResourceAttributes[attrUserAgent] != chromeUA {
		t.Errorf("span identity = %s %v", s.ServiceName, s.ResourceAttributes)
	}
	if strings.Contains(fmt.Sprintf("%s %s %v %v", s.Name, s.HTTPURL, s.Attributes, s.Events), "secret") ||
		s.HTTPURL != "https://shop.example.com/api/orders" {
		t.Errorf("a query string reached storage in a span: %s %s %v %v", s.Name, s.HTTPURL, s.Attributes, s.Events)
	}
	if _, kept := s.ResourceAttributes[SentAtAttribute]; kept {
		t.Error("the agent's clock reading was stored")
	}
	if want := now.Add(-2 * time.Second); !s.Timestamp.Equal(want) || s.DurationNS != uint64(420*time.Millisecond) {
		t.Errorf("span at %v for %d ns, want %v for 420ms", s.Timestamp, s.DurationNS, want)
	}
}

func TestDoorAdmitsPhonesByHeaderWithProtobuf(t *testing.T) {
	h := newHarness(t)
	str := func(k, v string) *commonv1.KeyValue {
		return &commonv1.KeyValue{Key: k, Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: v}}}
	}
	at := uint64(now.Add(-time.Minute).UnixNano())
	req := &collogsv1.ExportLogsServiceRequest{ResourceLogs: []*logsv1.ResourceLogs{{
		Resource: &resourcev1.Resource{Attributes: []*commonv1.KeyValue{
			str("service.name", "com.shop.app"), str("os.name", "Android"), str("os.version", "14"),
			str("device.model.name", "Pixel 8"), str("service.version", "5.2.0"),
		}},
		ScopeLogs: []*logsv1.ScopeLogs{{LogRecords: []*logsv1.LogRecord{
			{TimeUnixNano: at, EventName: "app.crash", Attributes: []*commonv1.KeyValue{
				str("session.id", "a-1"), str("exception.type", "java.lang.IllegalStateException"),
				str("exception.message", "cart is empty"),
				str("exception.stacktrace", "java.lang.IllegalStateException: cart is empty\n\tat com.shop.Cart.checkout(Cart.java:42)"),
				str("app.screen.name", "CheckoutActivity"),
			}},
			{TimeUnixNano: at, EventName: "device.anr", Attributes: []*commonv1.KeyValue{
				str("exception.stacktrace", "\tat android.os.MessageQueue.nativePollOnce(MessageQueue.java)\n\tat com.shop.Sync.run(Sync.java:88)"),
			}},
		}}},
	}}}
	body, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	// No Origin: a phone is not a page.
	rec := h.post("/v1/rum/logs", "application/x-protobuf", body, map[string]string{KeyHeader: phoneKey})
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("status %d %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if len(h.events.events) != 2 {
		t.Fatalf("events = %d", len(h.events.events))
	}
	crash, anr := h.events.events[0], h.events.events[1]
	if crash.App != "shop-android" || crash.Platform != PlatformAndroid || crash.OS != "Android" ||
		crash.OSVersion != "14" || crash.DeviceModel != "Pixel 8" || crash.DeviceType != "mobile" ||
		crash.AppVersion != "5.2.0" || crash.PageRoute != "CheckoutActivity" || crash.Source != "Cart.java:42" {
		t.Errorf("crash = %+v", crash)
	}
	if anr.ErrorType != "ANR" || anr.Source != "Sync.java:88" || anr.Fingerprint == 0 {
		t.Errorf("anr = %+v", anr)
	}
}

func TestDoorRefusals(t *testing.T) {
	h := newHarness(t)
	ok := browserLogs()
	for name, c := range map[string]struct {
		path, contentType, body string
		header                  map[string]string
		want                    int
	}{
		"no key":      {"/v1/rum/logs", "application/json", ok, nil, http.StatusUnauthorized},
		"not a key":   {"/v1/rum/logs?key=hk_live_abc", "application/json", ok, nil, http.StatusUnauthorized},
		"unknown key": {"/v1/rum/logs?key=hrum_ZZZZZZZZZZZZZZZZZZZZZZZZ", "application/json", ok, nil, http.StatusUnauthorized},
		"turned off":  {"/v1/rum/logs?key=" + offKey, "application/json", ok, nil, http.StatusForbidden},
		"other site":  {"/v1/rum/logs?key=" + webKey, "application/json", ok, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		"form post":   {"/v1/rum/logs?key=" + webKey, "application/x-www-form-urlencoded", ok, nil, http.StatusUnsupportedMediaType},
		"garbage":     {"/v1/rum/logs?key=" + webKey, "application/json", "{not json", nil, http.StatusBadRequest},
		"too large":   {"/v1/rum/logs?key=" + webKey, "application/json", strings.Repeat(" ", 1<<20+1), nil, http.StatusRequestEntityTooLarge},
		"metrics":     {"/v1/rum/metrics?key=" + webKey, "application/json", ok, nil, http.StatusNotFound},
	} {
		h := newHarness(t)
		if rec := h.post(c.path, c.contentType, []byte(c.body), c.header); rec.Code != c.want {
			t.Errorf("%s: status %d, want %d (%s)", name, rec.Code, c.want, rec.Body)
		}
		if len(h.events.events)+len(h.spans.spans) != 0 {
			t.Errorf("%s: data was stored", name)
		}
	}

	// The rate: burst 3, then refused until tokens come back.
	codes := []int{}
	for range 4 {
		codes = append(codes, h.post("/v1/rum/logs?key="+webKey, "application/json", []byte(`{}`), nil).Code)
	}
	if fmt.Sprint(codes) != "[200 200 200 429]" {
		t.Errorf("rate = %v, want the fourth refused", codes)
	}
}

func TestDoorPreflightAndUnloadedKeys(t *testing.T) {
	h := newHarness(t)
	req := httptest.NewRequest(http.MethodOptions, "/v1/rum/traces", nil)
	req.Header.Set("Origin", pageOrigin)
	rec := httptest.NewRecorder()
	h.door.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != pageOrigin ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), KeyHeader) {
		t.Fatalf("preflight = %d %v", rec.Code, rec.Header())
	}

	cold := NewDoor(DoorOptions{Keys: NewKeys(fixedApps{}, time.Minute, nil), Spans: &spanSink{}, Events: &eventSink{}})
	req = httptest.NewRequest(http.MethodPost, "/v1/rum/logs?key="+webKey, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	cold.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("before any app list was read = %d; want 503 so the sender retries", rec.Code)
	}
}
