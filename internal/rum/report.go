package rum

import (
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The read side: what the Experience pages are drawn from. Every number is
// counted from stored rows; a figure that could not be measured is nil, never
// zero.

// Filter narrows every read to one app, one window, and optionally one slice
// of its users.
type Filter struct {
	App   string
	Range model.TimeRange
	Env   string
	// Optional slices, as the breakdowns name them.
	Route      string
	Browser    string
	OS         string
	DeviceType string
	AppVersion string
}

// Summary is one app's figures over a window: the row on the Experience list
// and the top of its overview.
type Summary struct {
	App       string   `json:"app"`
	Platform  Platform `json:"platform"`
	Sessions  uint64   `json:"sessions"`
	PageViews uint64   `json:"page_views"`
	// Errors counts script errors on the web, crashes and ANRs on a phone.
	Errors        uint64 `json:"errors"`
	ErrorSessions uint64 `json:"error_sessions"`
	Crashes       uint64 `json:"crashes"`
	ANRs          uint64 `json:"anrs"`
	// Vitals are p75 values, as Google rates a site: ms, except CLS.
	LoadP75 *float64 `json:"load_p75_ms"`
	LCPP75  *float64 `json:"lcp_p75_ms"`
	INPP75  *float64 `json:"inp_p75_ms"`
	CLSP75  *float64 `json:"cls_p75"`
	FCPP75  *float64 `json:"fcp_p75_ms"`
	TTFBP75 *float64 `json:"ttfb_p75_ms"`
	// Requests are the app's own fetch/XHR/network spans.
	Requests       uint64     `json:"requests"`
	FailedRequests uint64     `json:"failed_requests"`
	LastSeen       *time.Time `json:"last_seen,omitempty"`
}

// VitalRatings is how many measurements of a vital Google's thresholds call
// good, needs improvement, and poor.
type VitalRatings struct {
	Metric           string `json:"metric"`
	Good             uint64 `json:"good"`
	NeedsImprovement uint64 `json:"needs_improvement"`
	Poor             uint64 `json:"poor"`
}

// SeriesPoint is one bucket of an app's activity.
type SeriesPoint struct {
	At        time.Time `json:"at"`
	Sessions  uint64    `json:"sessions"`
	PageViews uint64    `json:"page_views"`
	Errors    uint64    `json:"errors"`
	LoadP75   *float64  `json:"load_p75_ms"`
	LCPP75    *float64  `json:"lcp_p75_ms"`
	INPP75    *float64  `json:"inp_p75_ms"`
	CLSP75    *float64  `json:"cls_p75"`
}

// Overview is one app's page head: totals, ratings, and the series.
type Overview struct {
	Summary Summary        `json:"summary"`
	Ratings []VitalRatings `json:"ratings"`
	Series  []SeriesPoint  `json:"series"`
	Step    string         `json:"step"`
}

// PageRow is one page route (or one screen on a phone).
type PageRow struct {
	Route     string   `json:"route"`
	Views     uint64   `json:"views"`
	Sessions  uint64   `json:"sessions"`
	Errors    uint64   `json:"errors"`
	LoadP75   *float64 `json:"load_p75_ms"`
	LCPP75    *float64 `json:"lcp_p75_ms"`
	INPP75    *float64 `json:"inp_p75_ms"`
	CLSP75    *float64 `json:"cls_p75"`
	SampleURL string   `json:"sample_url"`
}

// ErrorGroup is every occurrence of one error (or crash, or ANR), grouped by
// its fingerprint.
type ErrorGroup struct {
	Fingerprint string    `json:"fingerprint"`
	Event       string    `json:"event"`
	Type        string    `json:"type"`
	Message     string    `json:"message"`
	Source      string    `json:"source"`
	Count       uint64    `json:"count"`
	Sessions    uint64    `json:"sessions"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	Pages       []string  `json:"pages"`
	Versions    []string  `json:"versions"`
}

// Count is one value of a breakdown.
type Count struct {
	Value string `json:"value"`
	Count uint64 `json:"count"`
}

// Occurrence is one time an error happened, with what joins it to the rest.
type Occurrence struct {
	At         time.Time `json:"at"`
	SessionID  string    `json:"session_id"`
	Page       string    `json:"page"`
	Browser    string    `json:"browser"`
	OS         string    `json:"os"`
	AppVersion string    `json:"app_version"`
	Device     string    `json:"device"`
	TraceID    string    `json:"trace_id,omitempty"`
	Message    string    `json:"message"`
}

// ErrorDetail is one group opened: a full stack and where it happens.
type ErrorDetail struct {
	Group       ErrorGroup   `json:"group"`
	Stack       string       `json:"stack"`
	Browsers    []Count      `json:"browsers"`
	OSes        []Count      `json:"oses"`
	Versions    []Count      `json:"versions"`
	Pages       []Count      `json:"pages"`
	Occurrences []Occurrence `json:"occurrences"`
}

// RequestRow is one remote call the app makes, grouped by method, host and
// masked path: a classic APM's Ajax requests, and a phone's network requests.
type RequestRow struct {
	Method string  `json:"method"`
	Host   string  `json:"host"`
	Path   string  `json:"path"`
	Calls  uint64  `json:"calls"`
	Failed uint64  `json:"failed"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	// Statuses are the HTTP statuses seen, most frequent first.
	Statuses    []uint16 `json:"statuses"`
	SampleTrace string   `json:"sample_trace_id"`
	// SlowTrace is the slowest call's trace: the one to open to see which
	// server hop it waited on.
	SlowTrace string `json:"slow_trace_id"`
}

// SessionRow is one user session.
type SessionRow struct {
	ID         string    `json:"id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Views      uint64    `json:"views"`
	Errors     uint64    `json:"errors"`
	Browser    string    `json:"browser"`
	OS         string    `json:"os"`
	Device     string    `json:"device"`
	AppVersion string    `json:"app_version"`
	EntryPage  string    `json:"entry_page"`
	LastPage   string    `json:"last_page"`
	User       string    `json:"user,omitempty"`
}

// TimelineItem is one step of a session, an event or a span, in time order.
type TimelineItem struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Name   string    `json:"name"`
	Page   string    `json:"page,omitempty"`
	Metric string    `json:"metric,omitempty"`
	Value  *float64  `json:"value,omitempty"`
	Rating string    `json:"rating,omitempty"`
	// Detail is an error's message or a request's method and URL.
	Detail      string   `json:"detail,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	DurationMs  *float64 `json:"duration_ms,omitempty"`
	Status      uint16   `json:"status,omitempty"`
	Failed      bool     `json:"failed,omitempty"`
	TraceID     string   `json:"trace_id,omitempty"`
}

// Session is one session opened.
type Session struct {
	Session  SessionRow     `json:"session"`
	Timeline []TimelineItem `json:"timeline"`
	// Truncated says the timeline was cut at its limit.
	Truncated bool `json:"truncated"`
}

// Breakdown is one dimension of the app's users.
type BreakdownRow struct {
	Value     string   `json:"value"`
	Sessions  uint64   `json:"sessions"`
	PageViews uint64   `json:"page_views"`
	Errors    uint64   `json:"errors"`
	LCPP75    *float64 `json:"lcp_p75_ms"`
	LoadP75   *float64 `json:"load_p75_ms"`
}

// Environments is the app's users by browser, system, device and version.
type Environments struct {
	Browsers []BreakdownRow `json:"browsers"`
	OSes     []BreakdownRow `json:"oses"`
	Devices  []BreakdownRow `json:"devices"`
	Versions []BreakdownRow `json:"versions"`
	Models   []BreakdownRow `json:"models"`
}

// AppStartRow is a phone app's start time by type (cold, warm, hot).
type AppStartRow struct {
	Type  string  `json:"type"`
	Count uint64  `json:"count"`
	P50Ms float64 `json:"p50_ms"`
	P90Ms float64 `json:"p90_ms"`
	// SlowTrace is the slowest start's trace, with its child spans.
	SlowTrace string `json:"slow_trace_id"`
}
