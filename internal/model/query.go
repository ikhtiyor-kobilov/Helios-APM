package model

import (
	"context"
	"errors"
	"fmt"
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

// ServiceTrendFilter asks for every service's window cut into buckets of Step.
type ServiceTrendFilter struct {
	ServiceFilter
	Step time.Duration
}

// ServiceTrend is one service's window in buckets, oldest first: the shape
// behind a row of the service list, which the list's own totals cannot show.
// A bucket the service reported nothing in is absent rather than zero — no
// measurement is not a measurement of none.
type ServiceTrend struct {
	Service string       `json:"service"`
	Points  []TrendPoint `json:"points"`
}

// TrendPoint is one bucket of a ServiceTrend. Counts rather than rates, so a
// reader can add buckets up; the bucket's width is the response's step.
type TrendPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Calls     uint64    `json:"calls"`
	Errors    uint64    `json:"errors"`
	P95       uint64    `json:"p95_ns"`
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

// EntityFacet is what a node is made of, as opposed to how it is doing.
//
// It answers the question a rollup cannot: is this thing a Go service or a
// PostgreSQL database. Every field is optional because every field comes from
// an attribute the instrumentation may simply not have set, and an absent one
// is reported as absent rather than guessed — a node drawn as a database
// because its name ends in "-db" would be a claim the telemetry never made.
type EntityFacet struct {
	// Technology is the db.system, messaging.system or rpc.system of the calls
	// made to a node that never reports for itself: postgresql, redis, kafka.
	Technology string `json:"technology,omitempty"`
	// Language, Runtime and SDK come off an instrumented service's own
	// resource, so they describe the process rather than one call.
	Language       string `json:"language,omitempty"`
	Runtime        string `json:"runtime,omitempty"`
	RuntimeVersion string `json:"runtime_version,omitempty"`
	SDK            string `json:"sdk,omitempty"`
}

// Empty is true when nothing was ever reported about what this node is, which
// is a different fact from a node nobody asked about.
func (f EntityFacet) Empty() bool {
	return f.Technology == "" && f.Language == "" && f.Runtime == "" && f.SDK == ""
}

// TopologyNode is one vertex of the service map.
type TopologyNode struct {
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Environments []string  `json:"environments"`
	Versions     []string  `json:"versions"`
	LastSeen     time.Time `json:"last_seen"`
	// ConnectionType is how a node that never reports for itself was reached —
	// db, messaging, grpc, http — taken from the busiest edge into it. It is
	// empty on a service, which is reached in as many ways as it has callers.
	ConnectionType string `json:"connection_type,omitempty"`
	// Facet is what the node is built on, when anything said so.
	Facet *EntityFacet `json:"facet,omitempty"`
	RED
	// Previous is the same rollup over the window immediately before, or nil
	// when nothing was reported then. Nil rather than a zeroed RED: a service
	// that did not exist an hour ago has no error rate to be compared against,
	// and a zero there would read as a service that was perfectly healthy.
	Previous *RED `json:"previous,omitempty"`

	// Application and Boundary are set only on a map drawn for one
	// application (?app=). Application is the service's own application, or
	// UnassignedApplication when it has none; infrastructure carries none.
	// Boundary marks a service that is drawn because it talks to the
	// application without being part of it.
	Application string `json:"application,omitempty"`
	Boundary    bool   `json:"boundary,omitempty"`
	// Databases names what an infrastructure node holds, on an application's
	// map: the db.name of the application's calls to it. A node without
	// peer.service is named after its engine, and "postgresql" alone does not
	// say which of an estate's PostgreSQLs this is.
	Databases []string `json:"databases,omitempty"`
}

// DatabaseNamesFilter reads the database names an application's services
// call, for the labels on its map.
type DatabaseNamesFilter struct {
	Range       TimeRange
	Environment string
	Services    []string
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

// BusinessTransaction is one thing the system is asked to do, measured end to
// end.
//
// It is the root operation of a trace rather than an endpoint of a service:
// "POST /checkout" is what a customer did, and the twelve service calls under
// it are how it was done. A service rollup cannot say this — it measures each
// of the twelve separately and none of them is the thing that either worked or
// did not.
type BusinessTransaction struct {
	// Service and Name are the root span's service and operation: who was
	// asked, and what for.
	Service string `json:"service"`
	Name    string `json:"name"`
	RED

	// Services are the services the traces under this transaction touched,
	// which is what makes it a path across the map rather than a row in a
	// table. Scoped: a caller sees the ones they are allowed to see.
	Services []string `json:"services,omitempty"`
	// SpansPerCall is the average number of spans in one of these
	// transactions. A checkout that became 40 spans overnight is a fan-out
	// regression, and no per-service number shows it.
	SpansPerCall float64 `json:"spans_per_call,omitempty"`

	// Previous is the same rollup over the window immediately before, nil when
	// the transaction was not seen then. Same meaning as everywhere else: nil
	// is "not seen", not "was fine".
	Previous *RED `json:"previous,omitempty"`

	// Health is the same window graded call by call against what this
	// transaction normally costs, rather than summarised as a percentile. A
	// p95 says where the tail was; the scorecard says how many people waited.
	Health *TransactionHealth `json:"health,omitempty"`

	// Status is the verdict the rules in transaction_status.go reach on the
	// numbers above, with the rule and the numbers behind it.
	Status *TransactionStatus `json:"status,omitempty"`
}

// TransactionFilter selects the transactions a window contains.
type TransactionFilter struct {
	Range       TimeRange
	Environment string
	// Service narrows to the transactions one service is the entry point for,
	// which is what the map asks when a node is selected.
	Service string
	// Name narrows to one transaction, which is what its own page asks. It is
	// the normalized name the rollup keys on.
	Name  string
	Limit int

	// AllowedServices restricts both the transactions returned and the service
	// lists inside them. Nil is unrestricted; see ServiceFilter for why empty
	// is not.
	AllowedServices []string
	// Services restricts only which transactions are returned — those entering
	// one of these services, the selected application's. Unlike
	// AllowedServices it does not redact the paths: a transaction that crosses
	// into another application keeps that application's services for a
	// caller allowed to see them. Nil is unrestricted.
	Services []string

	// Exclude are the detection rules a list leaves out. A lookup by Name
	// ignores them: an excluded transaction's own page still answers.
	Exclude []TransactionRule

	// Thresholds are the static thresholds operators set; a transaction with
	// some is graded against them instead of against its baseline.
	Thresholds []TransactionThresholds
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
	// Attributes keeps traces with at least one span carrying every one of
	// these attribute values: "the trace where user 42 got the error".
	Attributes map[string]string
	// Keywords keeps traces in which every word appears, in any case, in
	// some span's name, route, statement, status message or attribute
	// values: a search people can use without knowing attribute keys.
	Keywords []string
	Limit    int
	// Order picks which traces fill the limit: the newest (the default) or
	// the slowest in the window. Sorting the newest hundred by duration in the
	// browser is not the same question: on a busy hour they are the last two
	// minutes.
	Order TraceOrder
	// AllowedServices restricts the list. Nil is unrestricted; see
	// ServiceFilter for why empty is not.
	AllowedServices []string
}

// TraceOrder is which end of the window's traces the list is cut from.
type TraceOrder string

const (
	TraceOrderRecent   TraceOrder = ""
	TraceOrderDuration TraceOrder = "duration"
)

// ParseTraceOrder reads the order parameter: empty or "recent" for newest
// first, "duration" for slowest first.
func ParseTraceOrder(raw string) (TraceOrder, error) {
	switch raw {
	case "", "recent":
		return TraceOrderRecent, nil
	case string(TraceOrderDuration):
		return TraceOrderDuration, nil
	}
	return "", fmt.Errorf("%q is not recent or duration", raw)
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

	// Links are the spans in other traces this one continues: the message a
	// consumer span processed, the requests a batch span gathered. Without
	// them a queue cuts every flow through it into two traces nobody can join.
	Links []Link `json:"links,omitempty"`

	// Failure is set on a failed span only: what failed and where, read the
	// way the errors page reads it, so the span opens that page's problem card.
	Failure *SpanFailure `json:"failure,omitempty"`
}

// SpanFailure is one failed span's failure.
type SpanFailure struct {
	// Type is the exception type, or the error.type the instrumentation set.
	Type string `json:"type,omitempty"`
	// Location is where the code failed: "app.py:48 · product". Empty when the
	// span carried no stack and no code attributes.
	Location  string `json:"location,omitempty"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	InLibrary bool   `json:"in_library,omitempty"`
	// Plain is the failure in words when the runtime reported a network code,
	// as ErrorClass.Plain.
	Plain *Phrase `json:"plain,omitempty"`
	// LogMessage is the ERROR line the request wrote to its log, for a span
	// that recorded no exception and no message, found as ErrorClass's is: the
	// span's own line first, then its service's in the same trace.
	LogMessage string `json:"log_message,omitempty"`
	// Logs says why such a span has no line, as ErrorClass.Logs.
	Logs FailureLogs `json:"logs,omitempty"`
	// Problem is the key of the errors page row this failure is counted in.
	Problem ProblemKey `json:"problem"`
}

// ProblemKey names one error class: the row of the errors page and its card.
type ProblemKey struct {
	Operation string `json:"operation"`
	Type      string `json:"type"`
	Message   string `json:"message"`
}

// LinkedSpan is a span in another trace that names a span of this one as its
// cause: the consumer that picked up what this trace published.
type LinkedSpan struct {
	TraceID   TraceID   `json:"trace_id"`
	SpanID    SpanID    `json:"span_id"`
	Service   string    `json:"service"`
	Operation string    `json:"operation"`
	Start     time.Time `json:"start"`
	// Target is the span of this trace it links to.
	Target SpanID `json:"target_span_id"`
}

// Trace is one trace with every span the store kept for it.
type Trace struct {
	TraceSummary
	Spans []TraceSpan `json:"spans"`
	// LinkedFrom is the other end of Links: spans elsewhere that link here.
	// They are found by a scan near the trace's own time, so a consumer that
	// ran long after the producer is not among them (LinkedFromWindow). The
	// API fills it; the store's Trace leaves it nil.
	LinkedFrom []LinkedSpan `json:"linked_from"`
	// LinkedFromUnavailable says the search for LinkedFrom failed, so an
	// empty list is "could not look", not "nothing links here".
	LinkedFromUnavailable bool `json:"linked_from_unavailable,omitempty"`
}

// MaxSlowTraceSpans is the largest trace the slow-methods panel reads the
// spans of. A larger one is counted and skipped.
const MaxSlowTraceSpans = 2000

// LinkedFromWindow is how long after a trace ends a span that links to it is
// still looked for. A queue that holds a message longer than this has a
// consumer the trace page does not show; its own trace still links back.
const LinkedFromWindow = time.Hour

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

	// AllowedServices restricts an unnamed series to the services the caller
	// may see. It is what makes Service optional: with no service named the
	// answer is every service at once, which is the line the service map draws
	// under itself, and that line must not be summed over services the caller
	// was never given.
	AllowedServices []string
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
	// Grades sorts one edge's calls the way a transaction's are sorted, so a
	// picked line on the map says how many of its calls were slow, very
	// slow or stalled. Only an edge's series carries it.
	Grades *TransactionHealth `json:"grades,omitempty"`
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

// ErrQueryBudget means the store refused a read for reading more than one
// request may. The question was valid and too wide: a 422 that says to
// narrow it, not a 500 that says something broke.
var ErrQueryBudget = errors.New("query read budget exceeded")

// ErrQueryTimeout means the store stopped a read at its time limit. Unlike
// the budget it depends on load, so it is a 503: the same question may pass
// on a quieter minute, and a narrower one more likely.
var ErrQueryTimeout = errors.New("query time limit exceeded")

// ErrInvalid means the request was understood and refused: a team name with no
// letters in it, a tier outside the range the schema allows. It is a 400, and
// it exists so a store can refuse without every caller having to know which of
// its rules it broke.
var ErrInvalid = errors.New("invalid")

// REDReader reads a rate, errors and duration series.
type REDReader interface {
	RED(ctx context.Context, f REDFilter) (REDSeries, error)
}

// EntryRED reads what a service was asked to do: the calls it answered, or for a
// service nothing calls, the messages it consumed.
//
// A queue worker has no server spans, so asking for them alone made it look idle
// through its own outage. Server wins when both exist: a service that serves and
// also consumes is judged by the callers it can keep waiting. f.Kind is ignored.
func EntryRED(ctx context.Context, reader REDReader, f REDFilter) (REDSeries, error) {
	f.Kind = KindServer.String()
	server, err := reader.RED(ctx, f)
	if err != nil {
		return server, err
	}
	if server.hasCalls() {
		return server, nil
	}
	f.Kind = KindConsumer.String()
	consumer, err := reader.RED(ctx, f)
	if err != nil || !consumer.hasCalls() {
		// A consumer read that failed is no reason to lose the good answer:
		// nothing was served, which is true.
		return server, nil
	}
	return consumer, nil
}

func (s REDSeries) hasCalls() bool {
	for _, point := range s.Points {
		if point.Calls > 0 {
			return true
		}
	}
	return false
}
