package model

import (
	"errors"
	"time"
)

// This file holds the shapes the read path speaks in: what the console asks
// for and what the query layer returns.
//
// They carry JSON tags and are served as-is rather than through a second set
// of API structs. One definition means the contract cannot drift between the
// query that fills it and the response that ships it.
//
// Durations are nanoseconds everywhere, named with an _ns suffix, because that
// is what the spans hold. Converting to milliseconds somewhere in the middle
// is how a p99 ends up a thousand times wrong.

// TimeRange is the half-open interval [From, To).
type TimeRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Duration is the width of the range, never negative.
func (r TimeRange) Duration() time.Duration {
	if !r.To.After(r.From) {
		return 0
	}
	return r.To.Sub(r.From)
}

// Previous is the window of the same width immediately before this one.
//
// Every comparison the console draws is against this and not against a fixed
// hour: "worse than before" has to mean worse than a stretch of the same
// length, or a widened window would invent a regression out of arithmetic.
func (r TimeRange) Previous() TimeRange {
	d := r.Duration()
	return TimeRange{From: r.From.Add(-d), To: r.From}
}

// Quantiles are latency percentiles in nanoseconds.
type Quantiles struct {
	P50 uint64 `json:"p50_ns"`
	P95 uint64 `json:"p95_ns"`
	P99 uint64 `json:"p99_ns"`
}

// RED is the request/error/duration trio every rollup carries.
type RED struct {
	Calls       uint64    `json:"calls"`
	Errors      uint64    `json:"errors"`
	ErrorRate   float64   `json:"error_rate"`
	CallsPerSec float64   `json:"calls_per_sec"`
	Latency     Quantiles `json:"latency"`
}

// ServiceFilter selects the services a rollup covers.
type ServiceFilter struct {
	Range       TimeRange
	Environment string
	// AllowedServices restricts the answer to the services the caller may see.
	//
	// Nil means unrestricted. An empty non-nil slice means "scoped to nothing"
	// and must match no rows — collapsing the two would promote a user scoped
	// to no teams into one who sees everything.
	AllowedServices []string
}

// ServiceSummary is one row of the service list.
type ServiceSummary struct {
	Name         string    `json:"name"`
	Environments []string  `json:"environments"`
	Versions     []string  `json:"versions"`
	LastSeen     time.Time `json:"last_seen"`
	RED
}

// OperationSummary is one endpoint of a service.
type OperationSummary struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	RED
}

// Dependency is one neighbour of a service in the graph.
type Dependency struct {
	Service        string `json:"service"`
	ConnectionType string `json:"connection_type"`
	RED
}

// ServiceDetail is everything the service page needs in one response.
type ServiceDetail struct {
	ServiceSummary
	Range       TimeRange          `json:"range"`
	Operations  []OperationSummary `json:"operations"`
	Upstreams   []Dependency       `json:"upstreams"`
	Downstreams []Dependency       `json:"downstreams"`
}

// NodeKind separates instrumented services from the databases and brokers the
// graph only knows about through the calls made to them.
const (
	NodeService        = "service"
	NodeInfrastructure = "infrastructure"
)

// TopologyNode is one vertex of the service map.
type TopologyNode struct {
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Environments []string  `json:"environments"`
	Versions     []string  `json:"versions"`
	LastSeen     time.Time `json:"last_seen"`
	RED
	// Previous is the same rollup over the window immediately before, or nil
	// when nothing was reported then. Nil rather than a zeroed RED: a service
	// that did not exist an hour ago has no error rate to be compared against,
	// and a zero there would read as a service that was perfectly healthy.
	Previous *RED `json:"previous,omitempty"`
}

// TopologyEdge is one directed call relationship.
type TopologyEdge struct {
	Client         string `json:"client"`
	Server         string `json:"server"`
	ConnectionType string `json:"connection_type"`
	RED
	// TimeoutRate is the share of calls on this edge that the caller gave up
	// on. It is separate from the error rate because the two have different
	// fixes: a refused connection is the callee's problem and a timeout is a
	// disagreement between the callee's latency and the caller's budget.
	TimeoutRate float64 `json:"timeout_rate"`
	// Previous carries the same meaning it does on a node: nil is "not seen
	// before", not "was fine before".
	Previous *RED `json:"previous,omitempty"`
}

// timeoutWeight is how much more a timeout costs an edge's health than a plain
// error. Two: a call that failed immediately released its connection, and one
// that timed out held it for the caller's whole budget first and is what
// exhausts a pool.
const timeoutWeight = 2.0

// Health grades one edge, 0..1.
//
// Every term is measured and the arithmetic is here rather than behind a
// constant somebody has to go and find: an operator who cannot check a score
// will not act on it.
func (e TopologyEdge) Health() float64 {
	if e.Calls == 0 {
		return 1
	}
	penalty := e.ErrorRate + timeoutWeight*e.TimeoutRate
	if penalty >= 1 {
		return 0
	}
	if penalty < 0 {
		return 1
	}
	return 1 - penalty
}

// Topology is the service map over a window.
type Topology struct {
	Range TimeRange      `json:"range"`
	Nodes []TopologyNode `json:"nodes"`
	Edges []TopologyEdge `json:"edges"`
}

// TopologyFilter selects the window and environment of a service map.
type TopologyFilter struct {
	Range       TimeRange
	Environment string
	// AllowedServices restricts the graph. Nil is unrestricted; see
	// ServiceFilter for why empty is not.
	AllowedServices []string
}

// Status values accepted by TraceFilter.
const (
	StatusFilterAny   = ""
	StatusFilterError = "error"
	StatusFilterOK    = "ok"
)

// TraceFilter selects traces for the trace list.
type TraceFilter struct {
	Range         TimeRange
	Service       string
	Operation     string
	Environment   string
	MinDurationNS uint64
	Status        string
	Limit         int
	// AllowedServices restricts the list. Nil is unrestricted; see
	// ServiceFilter for why empty is not.
	AllowedServices []string
}

// TraceSummary is one row of the trace list.
type TraceSummary struct {
	TraceID       TraceID   `json:"trace_id"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	DurationNS    uint64    `json:"duration_ns"`
	RootService   string    `json:"root_service"`
	RootOperation string    `json:"root_operation"`
	SpanCount     uint64    `json:"span_count"`
	ErrorCount    uint64    `json:"error_count"`
	Services      []string  `json:"services"`
	Environment   string    `json:"environment"`
}

// TraceSpan is one span as the waterfall draws it.
//
// It is not model.Span: the waterfall needs the identifiers, the timing and
// the few attributes that explain a slow call, and sending the full span with
// its statement text and every resource attribute would multiply the payload
// of a thousand-span trace for nothing.
type TraceSpan struct {
	SpanID       SpanID `json:"span_id"`
	ParentSpanID SpanID `json:"parent_span_id"`

	Service        string `json:"service"`
	ServiceVersion string `json:"service_version"`
	Operation      string `json:"operation"`
	Kind           string `json:"kind"`

	Start      time.Time `json:"start"`
	DurationNS uint64    `json:"duration_ns"`

	Status        string `json:"status"`
	StatusMessage string `json:"status_message,omitempty"`

	HTTPMethod     string `json:"http_method,omitempty"`
	HTTPRoute      string `json:"http_route,omitempty"`
	HTTPStatusCode uint16 `json:"http_status_code,omitempty"`
	DBSystem       string `json:"db_system,omitempty"`
	DBOperation    string `json:"db_operation,omitempty"`
	DBStatement    string `json:"db_statement,omitempty"`
	PeerService    string `json:"peer_service,omitempty"`

	Attributes map[string]string `json:"attributes,omitempty"`
}

// Trace is one trace with every span the store kept for it.
type Trace struct {
	TraceSummary
	Spans []TraceSpan `json:"spans"`
}

// REDFilter selects one time series.
type REDFilter struct {
	Range       TimeRange
	Service     string
	Operation   string
	Environment string
	// Kind restricts to one span kind. Server is the meaningful default: a
	// service's own throughput is what was asked of it, not what it asked of
	// others.
	Kind string
	Step time.Duration
}

// REDPoint is one bucket of a RED series.
type REDPoint struct {
	Timestamp time.Time `json:"timestamp"`
	RED
}

// REDSeries is the time series behind a RED chart.
type REDSeries struct {
	Service     string     `json:"service"`
	Operation   string     `json:"operation,omitempty"`
	Range       TimeRange  `json:"range"`
	StepSeconds int        `json:"step_seconds"`
	Points      []REDPoint `json:"points"`
}

// ErrNotFound means a query found nothing for the identifier it was given.
//
// It lives here because both the store that raises it and the API that turns
// it into a 404 need it, and neither should have to import the other.
var ErrNotFound = errors.New("not found")

// ErrConflict means the write would collide with something already stored — a
// second account on one email address, a second team on one slug. It is
// separate from a validation error because the request was well formed and the
// caller can act on it, which is a 409 rather than a 400.
var ErrConflict = errors.New("already exists")

// ErrInvalid means the request was understood and refused: a team name with no
// letters in it, a tier outside the range the schema allows. It is a 400, and
// it exists so a store can refuse without every caller having to know which of
// its rules it broke.
var ErrInvalid = errors.New("invalid")
