package rum

import (
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	collogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/otlp"
)

// The door is the collector's entrance for RUM: /v1/rum/traces and
// /v1/rum/logs, OTLP over HTTP, admitted by an app's public key instead of an
// API key.
//
// Browsers reach it from other origins, so it speaks CORS, and it takes JSON
// sent as text/plain: that keeps a request "simple" in CORS terms, so a page
// that is being closed can hand its last batch to navigator.sendBeacon, which
// cannot send headers or wait for a preflight. The key may therefore come in
// the query string. Phones (the OpenTelemetry Android and Swift SDKs) send
// protobuf or JSON with the key in a header, like any OTLP exporter.

const (
	// PathPrefix is where the door is mounted.
	PathPrefix = "/v1/rum/"
	// KeyHeader carries the public key when the sender can set headers.
	KeyHeader = "X-Helios-Rum-Key"
	// SentAtAttribute is the agent's clock when it sent the batch, in
	// milliseconds since the epoch, as a resource attribute. The difference
	// to the collector's clock is how far the device's clock is off.
	SentAtAttribute = "helios.rum.sent_at"

	defaultMaxBody = 1 << 20
	// A device clock within this of ours is left alone: correcting it
	// would add the network's latency as error.
	skewTolerance = 2 * time.Second
)

// EventConsumer receives RUM events. pipeline.Ingress[rum.Event] implements it.
type EventConsumer interface {
	Push(events []Event) error
}

// DoorOptions configures the door.
type DoorOptions struct {
	Keys *Keys
	// Spans receives the fetch, XHR, page and mobile spans: the same
	// pipeline every service's spans go through, so a browser's request and
	// the server span it caused are one trace.
	Spans otlp.Consumer
	// Events receives the RUM events.
	Events EventConsumer
	// Logs receives the log lines a mobile app sends that are not events.
	// Nil drops them, counted.
	Logs     otlp.LogConsumer
	Observer otlp.Observer
	Logger   *slog.Logger
	// MaxBody caps one request. Zero means 1 MiB: a browser batch is a few
	// kilobytes, and a public endpoint has no business reading more.
	MaxBody int64
	// Rate and Burst bound requests per app per second. Zero means 50 and 500.
	Rate, Burst float64
	Now         func() time.Time
}

// Door is the http.Handler for PathPrefix.
type Door struct {
	opts    DoorOptions
	limiter *rateLimiter
}

// NewDoor builds the handler.
func NewDoor(opts DoorOptions) *Door {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxBody <= 0 {
		opts.MaxBody = defaultMaxBody
	}
	if opts.Rate <= 0 {
		opts.Rate = 50
	}
	if opts.Burst <= 0 {
		opts.Burst = 500
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Door{opts: opts, limiter: newRateLimiter(opts.Rate, opts.Burst)}
}

func (d *Door) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" {
		// Echoed, not "*": the answer is per origin, and caches must know it.
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		// A preflight carries no key, so it cannot be checked against an
		// app; the request that follows is, and is refused there.
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Encoding, "+KeyHeader)
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	signal := strings.TrimPrefix(r.URL.Path, PathPrefix)
	if signal != "traces" && signal != "logs" {
		http.Error(w, "the RUM door serves /v1/rum/traces and /v1/rum/logs", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "only POST is supported", http.StatusMethodNotAllowed)
		return
	}

	app, status, detail := d.admit(r, origin)
	if status != 0 {
		d.refuse(w, r, app, status, detail)
		return
	}

	isJSON, ok := contentKind(r.Header.Get("Content-Type"))
	if !ok {
		d.refuse(w, r, app, http.StatusUnsupportedMediaType,
			"expected application/json, text/plain (JSON) or application/x-protobuf")
		return
	}
	body, err := otlp.ReadBody(r, d.opts.MaxBody)
	if err != nil {
		status := http.StatusBadRequest
		if otlp.IsBodyTooLarge(err) {
			status = http.StatusRequestEntityTooLarge
		}
		d.refuse(w, r, app, status, err.Error())
		return
	}

	now := d.opts.Now()
	userAgent := r.Header.Get("User-Agent")
	if signal == "traces" {
		d.traces(w, r, app, body, isJSON, now, userAgent)
		return
	}
	d.logs(w, r, app, body, isJSON, now, userAgent)
}

// admit checks the key, the app and the origin, and charges the rate.
func (d *Door) admit(r *http.Request, origin string) (App, int, string) {
	key := r.Header.Get(KeyHeader)
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	if key == "" {
		return App{}, http.StatusUnauthorized, "no RUM key: send ?key= or the " + KeyHeader + " header"
	}
	if !LooksLikeKey(key) {
		return App{}, http.StatusUnauthorized, "the credential is not a HELIOS RUM key"
	}
	app, found, loaded := d.opts.Keys.Lookup(key)
	switch {
	case !loaded:
		return App{}, http.StatusServiceUnavailable, "the control plane is unavailable, so RUM keys cannot be checked yet"
	case !found:
		return App{}, http.StatusUnauthorized, "unknown RUM key: it was never issued, or was rotated or deleted"
	case !app.Enabled:
		return app, http.StatusForbidden, "the RUM app " + app.Name + " is turned off"
	case !app.OriginAllowed(origin):
		return app, http.StatusForbidden, "origin " + origin + " is not allowed for the RUM app " + app.Name
	case !d.limiter.allow(app.ID, d.opts.Now()):
		return app, http.StatusTooManyRequests, "the RUM app " + app.Name + " is sending faster than its limit"
	}
	return app, 0, ""
}

func (d *Door) refuse(w http.ResponseWriter, r *http.Request, app App, status int, detail string) {
	if d.opts.Observer != nil {
		d.opts.Observer.IngestRejected(observerKey(app), detail)
	}
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	// Refusals of a public endpoint are logged at debug: a site with a stale
	// key in its HTML would otherwise write a warning per visitor.
	d.opts.Logger.Debug("RUM request refused", "status", status, "app", app.Name, "reason", detail,
		"origin", r.Header.Get("Origin"))
	http.Error(w, detail, status)
}

func (d *Door) traces(w http.ResponseWriter, r *http.Request, app App, body []byte, isJSON bool, now time.Time, userAgent string) {
	var req coltracev1.ExportTraceServiceRequest
	if err := otlp.Unmarshal(body, isJSON, &req); err != nil {
		d.refuse(w, r, app, http.StatusBadRequest, "malformed OTLP payload: "+err.Error())
		return
	}
	for _, rs := range req.ResourceSpans {
		if rs == nil {
			continue
		}
		rs.Resource = d.resource(rs.Resource, app, userAgent)
		moveSession(rs.Resource.Attributes)
		skew := takeSkew(rs.Resource, now)
		for _, ss := range rs.ScopeSpans {
			if ss == nil {
				continue
			}
			for _, s := range ss.Spans {
				if s == nil {
					continue
				}
				moveSession(s.Attributes)
				s.Name = ScrubURLs(s.Name)
				s.Attributes = scrubAttrs(s.Attributes)
				s.StartTimeUnixNano = shift(s.StartTimeUnixNano, skew, now)
				s.EndTimeUnixNano = shift(s.EndTimeUnixNano, skew, now)
				for _, ev := range s.Events {
					if ev != nil {
						ev.Attributes = scrubAttrs(ev.Attributes)
						ev.TimeUnixNano = shift(ev.TimeUnixNano, skew, now)
					}
				}
			}
		}
	}
	spans := otlp.Decode(req.ResourceSpans)
	if len(spans) > 0 {
		if err := d.opts.Spans.Push(spans); err != nil {
			d.overloaded(w, app, err)
			return
		}
		d.accepted(app, len(spans), spans[0].DeploymentEnv)
	}
	respond(w, isJSON)
}

func (d *Door) logs(w http.ResponseWriter, r *http.Request, app App, body []byte, isJSON bool, now time.Time, userAgent string) {
	var req collogsv1.ExportLogsServiceRequest
	if err := otlp.Unmarshal(body, isJSON, &req); err != nil {
		d.refuse(w, r, app, http.StatusBadRequest, "malformed OTLP payload: "+err.Error())
		return
	}
	for _, rl := range req.ResourceLogs {
		if rl == nil {
			continue
		}
		rl.Resource = d.resource(rl.Resource, app, userAgent)
		moveSession(rl.Resource.Attributes)
		skew := takeSkew(rl.Resource, now)
		for _, sl := range rl.ScopeLogs {
			if sl == nil {
				continue
			}
			for _, lr := range sl.LogRecords {
				if lr != nil {
					moveSession(lr.Attributes)
					lr.Attributes = scrubAttrs(lr.Attributes)
					if body, ok := lr.Body.GetValue().(*commonv1.AnyValue_StringValue); ok {
						body.StringValue = ScrubURLs(body.StringValue)
					}
					lr.TimeUnixNano = shift(lr.TimeUnixNano, skew, now)
					lr.ObservedTimeUnixNano = shift(lr.ObservedTimeUnixNano, skew, now)
				}
			}
		}
	}

	records := otlp.DecodeLogs(req.ResourceLogs)
	events := make([]Event, 0, len(records))
	var lines []model.LogRecord
	for i := range records {
		if IsEvent(&records[i]) {
			events = append(events, FromLog(&records[i], app, userAgent, now))
			continue
		}
		lines = append(lines, records[i])
	}
	if len(events) > 0 {
		if err := d.opts.Events.Push(events); err != nil {
			d.overloaded(w, app, err)
			return
		}
	}
	if len(lines) > 0 && d.opts.Logs != nil {
		if err := d.opts.Logs.Push(lines); err != nil {
			d.overloaded(w, app, err)
			return
		}
	}
	if n := len(events) + len(lines); n > 0 {
		d.accepted(app, n, records[0].DeploymentEnv)
	}
	respond(w, isJSON)
}

func (d *Door) accepted(app App, records int, env string) {
	if d.opts.Observer == nil {
		return
	}
	d.opts.Observer.IngestAccepted(observerKey(app), otlp.SignalRUM,
		[]otlp.ServiceRef{{Name: app.Name, Environment: env}}, records)
}

func (d *Door) overloaded(w http.ResponseWriter, app App, err error) {
	d.opts.Logger.Warn("RUM data refused by a full pipeline", "app", app.Name, "error", err)
	w.Header().Set("Retry-After", "5")
	http.Error(w, "the collector is overloaded, retry later", http.StatusServiceUnavailable)
}

// observerKey labels the app's requests in the ingest counters the way an
// API key's prefix labels a service's.
func observerKey(app App) string {
	if app.PublicKey == "" {
		return ""
	}
	return app.PublicKey[:len(KeyPrefix)+8]
}

// resource makes the app's identity the door's to set: service.name is the
// app's name whatever the agent wrote, the platform is recorded, and any
// helios.* key the sender set is dropped (it could claim to be another app
// otherwise), except the sending clock read just after.
func (d *Door) resource(res *resourcev1.Resource, app App, userAgent string) *resourcev1.Resource {
	if res == nil {
		res = &resourcev1.Resource{}
	}
	attrs := make([]*commonv1.KeyValue, 0, len(res.Attributes)+3)
	hasUA := false
	for _, kv := range res.Attributes {
		if kv == nil || kv.Key == "service.name" {
			continue
		}
		if strings.HasPrefix(kv.Key, "helios.") && kv.Key != SentAtAttribute {
			continue
		}
		if kv.Key == attrUserAgent {
			hasUA = true
		}
		attrs = append(attrs, kv)
	}
	attrs = append(attrs, stringAttr("service.name", app.Name), stringAttr(PlatformAttribute, string(app.Platform)))
	if app.Platform == PlatformWeb && !hasUA && userAgent != "" {
		attrs = append(attrs, stringAttr(attrUserAgent, userAgent))
	}
	res.Attributes = attrs
	return res
}

// takeSkew reads and removes the agent's send time and returns how far the
// device clock is behind ours (negative: ahead). Zero when it is not sent or
// within tolerance.
func takeSkew(res *resourcev1.Resource, now time.Time) time.Duration {
	var sentAt int64
	kept := res.Attributes[:0]
	for _, kv := range res.Attributes {
		if kv.Key != SentAtAttribute {
			kept = append(kept, kv)
			continue
		}
		switch v := kv.GetValue().GetValue().(type) {
		case *commonv1.AnyValue_IntValue:
			sentAt = v.IntValue
		case *commonv1.AnyValue_DoubleValue:
			sentAt = int64(v.DoubleValue)
		case *commonv1.AnyValue_StringValue:
			sentAt, _ = strconv.ParseInt(v.StringValue, 10, 64)
		}
	}
	res.Attributes = kept
	if sentAt <= 0 {
		return 0
	}
	skew := now.Sub(time.UnixMilli(sentAt))
	if skew > -skewTolerance && skew < skewTolerance {
		return 0
	}
	return skew
}

// shift moves a device timestamp onto our clock, and never into the future:
// a phone set a day ahead must not write events the charts draw tomorrow.
func shift(ts uint64, skew time.Duration, now time.Time) uint64 {
	if ts == 0 {
		return 0
	}
	shifted := int64(ts) + int64(skew)
	if limit := now.Add(time.Minute).UnixNano(); shifted > limit {
		shifted = now.UnixNano()
	}
	if shifted <= 0 {
		return ts
	}
	return uint64(shifted)
}

// moveSession renames session.id to SessionAttribute in place, before
// decoding, so redaction leaves a RUM session id readable.
func moveSession(attrs []*commonv1.KeyValue) {
	for _, kv := range attrs {
		if kv != nil && kv.Key == "session.id" {
			kv.Key = SessionAttribute
		}
	}
}

// scrubAttrs keeps query strings, fragments and credentials in URLs out of
// storage whatever sent them: the browser agent drops them in the page, but a
// phone SDK or a hand-written exporter need not. url.query and url.fragment go
// whole; a path keeps only its path; any other text loses them from every URL
// it holds.
func scrubAttrs(attrs []*commonv1.KeyValue) []*commonv1.KeyValue {
	kept := attrs[:0]
	for _, kv := range attrs {
		if kv == nil || kv.Key == "url.query" || kv.Key == "url.fragment" {
			continue
		}
		if sv, ok := kv.Value.GetValue().(*commonv1.AnyValue_StringValue); ok {
			switch kv.Key {
			case "url.path", "http.target":
				sv.StringValue = StripQuery(sv.StringValue)
			default:
				sv.StringValue = ScrubURLs(sv.StringValue)
			}
		}
		kept = append(kept, kv)
	}
	return kept
}

func stringAttr(key, value string) *commonv1.KeyValue {
	return &commonv1.KeyValue{Key: key, Value: &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: value}}}
}

// contentKind accepts JSON under its own type and under text/plain (what
// sendBeacon can send without a preflight), and protobuf.
func contentKind(contentType string) (isJSON, ok bool) {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false, false
	}
	switch mediaType {
	case "application/json", "text/plain":
		return true, true
	case "application/x-protobuf":
		return false, true
	}
	return false, false
}

// respond answers success in the request's encoding. An empty export
// response is "{}" in JSON and zero bytes in protobuf.
func respond(w http.ResponseWriter, isJSON bool) {
	if isJSON {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{}"))
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(mustEmpty())
}

func mustEmpty() []byte {
	b, _ := proto.Marshal(&coltracev1.ExportTraceServiceResponse{})
	return b
}
