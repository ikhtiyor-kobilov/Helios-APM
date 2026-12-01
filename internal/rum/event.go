package rum

import (
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Event is one thing that happened to a user: a page or screen shown, a vital
// measured, an error thrown, an app crashed. It is a row of rum_events.
//
// Every field is what the agent or SDK recorded, put in a column so the
// Experience pages filter and group on it without reading maps. A field the
// sender did not record stays empty; Value is nil rather than zero when there
// was nothing to measure, because a page that was closed before it loaded did
// not load in 0 ms.
type Event struct {
	Timestamp  time.Time
	App        string
	Platform   Platform
	Env        string
	AppVersion string
	SessionID  string
	ViewID     string
	// Name is the event's name as sent: browser.page_view, browser.web_vital,
	// exception, app.crash, device.anr, ...
	Name string

	// PageRoute is the page's path with identifiers masked (/orders/{id}),
	// what pages group by; PageURL is the path as the user had it, without
	// query or fragment. On a phone both carry the screen name.
	PageRoute string
	PageURL   string

	// Metric is what Value measures: a vital's name (lcp, inp, cls, fcp,
	// ttfb), "load" for a page view, a jank threshold.
	Metric string
	Value  *float64
	// Rating is good, needs-improvement or poor, as web-vitals rates it.
	Rating string

	ErrorType   string
	Message     string
	Stack       string
	Source      string
	Fingerprint uint64

	TraceID model.TraceID
	SpanID  model.SpanID

	Browser        string
	BrowserVersion string
	OS             string
	OSVersion      string
	DeviceType     string
	DeviceModel    string

	Attributes map[string]string
}

// Event names the Experience pages read. Anything else an agent sends is kept
// under its own name and shown as such.
const (
	EventPageView     = "browser.page_view"
	EventRouteChange  = "browser.route_change"
	EventWebVital     = "browser.web_vital"
	EventException    = "exception"
	EventAppCrash     = "app.crash"
	EventDeviceCrash  = "device.crash"
	EventANR          = "device.anr"
	EventJank         = "app.jank"
	EventSessionStart = "session.start"
	EventSessionEnd   = "session.end"
	EventNetwork      = "network.change"
	EventLifecycle    = "device.app.lifecycle"
	EventScreenClick  = "app.screen.click"
	EventWidgetClick  = "app.widget.click"
)

// IsEvent reports whether a log record is a RUM event rather than a line an
// app logged: it has an event name. A mobile app's own log lines go on to the
// log pillar like anybody else's.
func IsEvent(rec *model.LogRecord) bool {
	return rec.Attributes[model.EventNameAttribute] != ""
}

// Attribute keys, OpenTelemetry's where one exists.
const (
	// SessionAttribute is where the door puts a sender's session.id. The
	// OpenTelemetry name reads as a credential to ingest redaction (a server's
	// "session id" often is one); a RUM session id is a random number the agent
	// drew, and the Experience pages group by it.
	SessionAttribute  = "rum.session.id"
	attrSessionID     = SessionAttribute
	attrViewID        = "helios.rum.view.id"
	attrURLPath       = "url.path"
	attrScreenName    = "app.screen.name"
	attrVitalName     = "browser.web_vital.name"
	attrVitalValue    = "browser.web_vital.value"
	attrVitalRating   = "browser.web_vital.rating"
	attrLoadMS        = "helios.rum.timing.load_ms"
	attrExcType       = "exception.type"
	attrExcMessage    = "exception.message"
	attrExcStack      = "exception.stacktrace"
	attrJankThreshold = "app.jank.threshold"
	attrJankFrames    = "app.jank.frame_count"
	attrUserAgent     = "user_agent.original"
	attrEnv           = "deployment.environment"
	attrEnvName       = "deployment.environment.name"

	// PlatformAttribute is set on every resource the RUM door admits, so
	// anything downstream can tell an app's users from its servers.
	PlatformAttribute = "helios.rum.platform"
)

// FromLog turns a log event into a RUM event for app. userAgent is the
// request's User-Agent, used when the sender named no browser itself; now
// stamps an event that carried no time at all.
func FromLog(rec *model.LogRecord, app App, userAgent string, now time.Time) Event {
	a := rec.Attributes
	res := rec.ResourceAttributes
	get := func(key string) string {
		if v := a[key]; v != "" {
			return v
		}
		return res[key]
	}

	ev := Event{
		Timestamp:  rec.EffectiveTimestamp(now),
		App:        app.Name,
		Platform:   app.Platform,
		Env:        rec.DeploymentEnv,
		AppVersion: rec.ServiceVersion,
		SessionID:  get(attrSessionID),
		ViewID:     get(attrViewID),
		Name:       a[model.EventNameAttribute],
		TraceID:    rec.TraceID,
		SpanID:     rec.SpanID,
	}
	if ev.Env == "" {
		ev.Env = firstNonEmpty(res[attrEnvName], res[attrEnv])
	}

	if path := get(attrURLPath); path != "" {
		ev.PageURL = StripQuery(path)
		ev.PageRoute = MaskRoute(ev.PageURL)
	} else if screen := get(attrScreenName); screen != "" {
		ev.PageURL, ev.PageRoute = screen, screen
	}

	switch ev.Name {
	case EventWebVital:
		ev.Metric = strings.ToLower(a[attrVitalName])
		ev.Value = number(a[attrVitalValue])
		ev.Rating = a[attrVitalRating]
	case EventPageView:
		ev.Metric = "load"
		ev.Value = number(a[attrLoadMS])
	case EventJank:
		ev.Metric = a[attrJankThreshold]
		ev.Value = number(a[attrJankFrames])
	case EventException, EventAppCrash, EventDeviceCrash, EventANR:
		ev.ErrorType = a[attrExcType]
		ev.Message = ScrubURLs(a[attrExcMessage])
		ev.Stack = ScrubURLs(a[attrExcStack])
		if ev.Name == EventANR && ev.ErrorType == "" {
			// An ANR is the main thread not answering; the SDK sends only
			// its stack, and the name says what it was.
			ev.ErrorType = "ANR"
		}
		if ev.Message == "" && ev.ErrorType == "" && rec.Body != ev.Name {
			ev.Message = ScrubURLs(rec.Body)
		}
		ev.Source = FirstFrame(ev.Stack)
		ev.Fingerprint = Fingerprint(ev.ErrorType, ev.Message, ev.Stack)
	}

	ev.OS = firstNonEmpty(res["os.name"], a["os.name"])
	ev.OSVersion = firstNonEmpty(res["os.version"], a["os.version"])
	ev.DeviceModel = firstNonEmpty(res["device.model.name"], res["device.model.identifier"])
	if app.Platform.Mobile() {
		ev.DeviceType = "mobile"
		if ev.OS == "" {
			if app.Platform == PlatformIOS {
				ev.OS = "iOS"
			} else {
				ev.OS = "Android"
			}
		}
	} else {
		ua := ParseUserAgent(firstNonEmpty(get(attrUserAgent), userAgent))
		ev.Browser, ev.BrowserVersion = ua.Browser, ua.BrowserVersion
		if ev.OS == "" {
			ev.OS, ev.OSVersion = ua.OS, ua.OSVersion
		}
		ev.DeviceType = ua.DeviceType
	}

	ev.Attributes = make(map[string]string, len(a))
	for k, v := range a {
		switch k {
		case model.EventNameAttribute, attrSessionID, attrViewID, attrURLPath, attrExcMessage, attrExcStack, attrExcType:
			continue
		}
		if k == "url.full" {
			v = StripQuery(v)
		}
		ev.Attributes[k] = v
	}
	return ev
}

func number(s string) *float64 {
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != f || f < 0 || f > 1e12 {
		return nil
	}
	return &f
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
