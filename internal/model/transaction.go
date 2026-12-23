package model

import (
	"sort"
	"strings"
	"time"
)

// How a transaction did, call by call, rather than on average.
//
// A percentile says where the middle and the tail were; it does not say how
// many people waited. "p95 is 1.2s" and "one call in twenty took over a
// second" are the same fact, but only the second one is a number of customers,
// and only the second one can be compared against last week without arguing
// about what a percentile of a different traffic mix means.
//
// So a transaction is also graded the way an operator grades it: against what
// it normally costs. Three times its usual is slow, five times is very slow,
// ten times is a call nobody waited for — those multiples are conventions
// rather than discoveries, and they are here because a fixed millisecond
// threshold cannot be right for both a cache read and a monthly report.

// Thresholds are multiples of the transaction's own baseline.
const (
	SlowMultiple     = 3
	VerySlowMultiple = 5
	StalledMultiple  = 10
)

// TransactionHealth is one transaction's calls, sorted into the four states an
// operator acts on plus the failures.
//
// The five counts add up to the call count, which is what makes it a
// scorecard: every call the window contains is in exactly one of them. A
// failed call is counted as failed and nowhere else, however long it took — a
// request that fails in 4ms served nobody, and counting it as "normal" because
// it was fast is how a broken transaction reads as healthy.
type TransactionHealth struct {
	Normal   uint64 `json:"normal"`
	Slow     uint64 `json:"slow"`
	VerySlow uint64 `json:"very_slow"`
	Stalled  uint64 `json:"stalled"`
	Failed   uint64 `json:"failed"`

	// BaselineNs is what the thresholds were derived from: this transaction's
	// median over a stretch of its own history. Reported because "slow" means
	// nothing without it — 900ms is slow for a cache and fast for a report.
	BaselineNs uint64 `json:"baseline_ns"`
	// The thresholds actually used, after snapping to the ladder the counts
	// are kept against. They are not exactly the multiples of the baseline,
	// and the difference is worth showing rather than hiding.
	SlowNs     uint64 `json:"slow_ns"`
	VerySlowNs uint64 `json:"very_slow_ns"`
	StalledNs  uint64 `json:"stalled_ns"`

	// Estimated is true when the baseline came from the window being graded
	// rather than from history: a transaction first seen an hour ago is graded
	// against itself, which can say "a fifth of these were slow" but cannot
	// say "slower than it used to be".
	Estimated bool `json:"estimated,omitempty"`
	// Static is true when the thresholds are an operator's, set for this
	// transaction, rather than multiples of its baseline.
	Static bool `json:"static,omitempty"`
}

// ClassifyTransaction sorts a window's calls into the scorecard.
//
// `under` is the cumulative count of successful calls at or below each rung of
// `ladderMs`, which is exactly what the rollups keep: under[i] is "how many
// finished inside ladderMs[i]". Everything here is subtraction between rungs,
// because that is the only arithmetic those counts support — there is no
// per-call duration left at this point, and there cannot be over a thirty-day
// window.
//
// A threshold that falls between two rungs snaps up to the higher one, so
// "slow" is the conservative reading: a call is only called slow when it is
// certainly past the multiple.
func ClassifyTransaction(calls, failed uint64, under []uint64, ladderMs []int, baselineNs uint64, estimated bool) TransactionHealth {
	return classify(calls, failed, under, ladderMs, baselineNs, estimated, nil)
}

// ClassifyTransactionWith is ClassifyTransaction against thresholds an
// operator set instead of multiples of the baseline, when there are any:
// a classic APM's static slow, very slow and stall thresholds for one business
// transaction. The baseline is still reported, so a page can show both.
func ClassifyTransactionWith(calls, failed uint64, under []uint64, ladderMs []int, baselineNs uint64, estimated bool, fixed *TransactionThresholds) TransactionHealth {
	return classify(calls, failed, under, ladderMs, baselineNs, estimated, fixed)
}

func classify(calls, failed uint64, under []uint64, ladderMs []int, baselineNs uint64, estimated bool, fixed *TransactionThresholds) TransactionHealth {
	health := TransactionHealth{Failed: failed, BaselineNs: baselineNs, Estimated: estimated}
	if calls < failed {
		// Cannot happen from consistent rows; a merged aggregate and a sum read
		// at different granularities is exactly where it would.
		failed = calls
		health.Failed = calls
	}
	succeeded := calls - failed

	// With no baseline there is nothing to be three times slower than. Grading
	// against a threshold of zero would put every call past every rung and
	// report a healthy transaction as entirely stalled, so the calls stay
	// ungraded and the thresholds stay visibly absent.
	slowAt, verySlowAt, stalledAt := baselineNs*SlowMultiple, baselineNs*VerySlowMultiple, baselineNs*StalledMultiple
	if fixed != nil {
		// Thresholds somebody set do not need a baseline to mean something,
		// and they are not an estimate whatever the history.
		slowAt, verySlowAt, stalledAt = fixed.SlowNs(), fixed.VerySlowNs(), fixed.StalledNs()
		health.Static = true
		health.Estimated = false
	} else if baselineNs == 0 {
		health.Normal = succeeded
		return health
	}

	slowIndex, slowNs := rungAtLeast(ladderMs, slowAt)
	verySlowIndex, verySlowNs := rungAtLeast(ladderMs, verySlowAt)
	stalledIndex, stalledNs := rungAtLeast(ladderMs, stalledAt)
	health.SlowNs, health.VerySlowNs, health.StalledNs = slowNs, verySlowNs, stalledNs

	// Counts are cumulative and monotonic, so each band is the difference
	// between two rungs, clamped: a merge can leave a later rung marginally
	// below an earlier one, and an underflowed uint64 would report four
	// billion slow calls.
	normal := countUnder(under, slowIndex, succeeded)
	toVerySlow := countUnder(under, verySlowIndex, succeeded)
	toStalled := countUnder(under, stalledIndex, succeeded)

	health.Normal = min(normal, succeeded)
	health.Slow = saturatingSub(min(toVerySlow, succeeded), health.Normal)
	health.VerySlow = saturatingSub(min(toStalled, succeeded), health.Normal+health.Slow)
	health.Stalled = saturatingSub(succeeded, health.Normal+health.Slow+health.VerySlow)
	return health
}

// rungAtLeast is the first rung that is at or above a threshold, with its index
// and its value in nanoseconds.
//
// Past the top of the ladder there is no rung to snap to, so the answer is the
// count of rungs — an index past the end, which countUnder reads as "every
// successful call". A transaction whose baseline is already seconds long
// therefore has no stalled calls rather than fictional ones.
func rungAtLeast(ladderMs []int, thresholdNs uint64) (int, uint64) {
	for index, rung := range ladderMs {
		ns := uint64(rung) * 1_000_000
		if ns >= thresholdNs {
			return index, ns
		}
	}
	return len(ladderMs), 0
}

// countUnder reads a cumulative count at one rung, treating an index past the
// ladder as "all of them" and a short or missing array as "none of them known".
func countUnder(under []uint64, index int, succeeded uint64) uint64 {
	if index >= len(under) {
		return succeeded
	}
	return under[index]
}

func saturatingSub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// --- what one transaction is made of ----------------------------------------

// TransactionHotspot is one place a transaction's time goes.
//
// The time is exclusive: a span's own duration minus what its children took.
// Inclusive time would say the entry point accounts for all of it, which is
// true and useless — the root span of a checkout is by definition as slow as
// the checkout. Exclusive time is the only measure under which the row that
// tops the list is the row somebody should go and look at.
type TransactionHotspot struct {
	Service   string `json:"service"`
	Operation string `json:"operation"`
	// Kind is the span kind: a `client` row is time spent waiting for
	// something else, a `server` or `internal` row is time spent here.
	Kind string `json:"kind"`
	// Backend names what a client span was talking to — the database, the
	// broker, the other service — and is empty for work done in process.
	Backend string `json:"backend,omitempty"`

	// Calls is how many spans the sample contained, and PerTransaction is what
	// that works out to per transaction. The second is the one that finds a
	// loop: forty database calls per checkout is a bug whatever the total is.
	Calls          uint64  `json:"calls"`
	PerTransaction float64 `json:"per_transaction"`
	Errors         uint64  `json:"errors"`

	// SelfNs is the exclusive time over the whole sample, AvgNs the same per
	// transaction, and Share the fraction of the transaction's time that lands
	// here.
	SelfNs uint64  `json:"self_ns"`
	AvgNs  uint64  `json:"avg_ns"`
	Share  float64 `json:"share"`
}

// TransactionSnapshot is one trace kept as evidence for a transaction.
//
// The panel shows the ones worth opening rather than the most recent: a list of
// normal traces of a working transaction is a list nobody clicks. Which is why
// each one says why it was kept.
type TransactionSnapshot struct {
	TraceID    TraceID   `json:"trace_id"`
	Start      time.Time `json:"start"`
	DurationNS uint64    `json:"duration_ns"`
	SpanCount  uint64    `json:"span_count"`
	ErrorCount uint64    `json:"error_count"`
	Services   []string  `json:"services,omitempty"`
	// Reason is why this trace is in the list: SnapshotFailed or
	// SnapshotSlowest.
	Reason string `json:"reason"`
}

// Why a snapshot was kept.
const (
	SnapshotFailed  = "failed"
	SnapshotSlowest = "slowest"
)

// TransactionDetail is everything about one transaction that the row in the
// table cannot hold.
type TransactionDetail struct {
	Service string    `json:"service"`
	Name    string    `json:"name"`
	Range   TimeRange `json:"range"`

	// Sampled is how many traces the breakdown was computed over. It is
	// reported because the breakdown is a sample and a sample that does not
	// say its size is a number people over-read.
	Sampled uint64 `json:"sampled"`
	// SampleFrom and SampleTo are when the oldest and newest sampled traces
	// started. The sample is the newest traces, so on a busy transaction it
	// covers minutes of a day-long window, and the breakdown describes those.
	SampleFrom *time.Time            `json:"sample_from,omitempty"`
	SampleTo   *time.Time            `json:"sample_to,omitempty"`
	Hotspots   []TransactionHotspot  `json:"hotspots"`
	Snapshots  []TransactionSnapshot `json:"snapshots"`
	// Flow is the transaction's own map: which tier called which, and what
	// it called outside the estate, as measured in the sample.
	Flow []TransactionEdge `json:"flow"`
	// Errors are the failures inside the sampled traces, grouped by kind. A
	// checkout can fail in four different services for four different
	// reasons, and the service pages each show one of them.
	Errors []ErrorClass `json:"errors"`
}

// TransactionEdge is one hop of a transaction's flow map.
//
// From is always a service. To is a service when the callee reported its own
// spans, and a backend — a database, a broker — when it did not, which is what
// Backend says. Calls are per sampled transaction as well as in total,
// because "forty calls to postgres per checkout" is the finding and the total
// is only the evidence.
type TransactionEdge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Backend bool   `json:"backend,omitempty"`

	Calls          uint64  `json:"calls"`
	PerTransaction float64 `json:"per_transaction"`
	Errors         uint64  `json:"errors"`
	// AvgNs is the callee's time per call, as the callee measured it for a
	// service and as the caller waited for it for a backend.
	AvgNs uint64 `json:"avg_ns"`
}

// TransactionPoint is one bucket of a transaction's series: its RED numbers
// and its calls graded against the transaction's own baseline, so the chart
// under the scorecard is the scorecard over time.
type TransactionPoint struct {
	Timestamp time.Time `json:"timestamp"`
	RED
	Normal   uint64 `json:"normal"`
	Slow     uint64 `json:"slow"`
	VerySlow uint64 `json:"very_slow"`
	Stalled  uint64 `json:"stalled"`
	Failed   uint64 `json:"failed"`
}

// TransactionSeries is one transaction over time.
type TransactionSeries struct {
	Service     string    `json:"service"`
	Name        string    `json:"name"`
	Range       TimeRange `json:"range"`
	StepSeconds int       `json:"step_seconds"`
	// Health carries the baseline and the thresholds every point was graded
	// against, which is what the chart draws its reference lines from. Absent
	// when the window held no calls.
	Health *TransactionHealth `json:"health,omitempty"`
	Points []TransactionPoint `json:"points"`
}

// TransactionSeriesFilter selects one transaction's series.
type TransactionSeriesFilter struct {
	Range       TimeRange
	Service     string
	Name        string
	Environment string
	Step        time.Duration
	// Thresholds, when set, grade the series instead of the baseline.
	Thresholds *TransactionThresholds
}

// TransactionDetailFilter selects the one transaction to take apart.
type TransactionDetailFilter struct {
	Range       TimeRange
	Service     string
	Name        string
	Environment string
	// Sample bounds how many traces the breakdown reads. The whole window
	// would be every span of every checkout in an hour, which is the one
	// unbounded query a console page could make.
	Sample int
}

// --- what a service talks to ------------------------------------------------

// Backend is something the estate calls that never reports for itself: a
// database, a cache, a broker, a third-party API.
//
// It is measured entirely from the calls made to it, because there is nothing
// else to measure it from. That is also what makes it worth a page of its own:
// a database is usually the busiest thing in a system and the only one with no
// dashboard, and "the database is slow" is the most expensive sentence in
// operations precisely because nobody can put a number on it.
type Backend struct {
	Name string `json:"name"`
	// Technology is what the callers said it was — postgresql, redis, kafka —
	// and is empty when nothing said.
	Technology string `json:"technology,omitempty"`
	// ConnectionType is how it is reached: db, messaging, grpc, http.
	ConnectionType string `json:"connection_type,omitempty"`
	RED
	// Callers is who talks to it. A backend with one caller is that team's
	// problem; a backend with nine is everybody's.
	Callers []string `json:"callers,omitempty"`
	// TotalNs is the time the estate spent waiting on it over the window,
	// which is the only number that ranks backends against each other: a 2ms
	// cache read taken a million times costs more than a 4s report taken
	// twice.
	TotalNs uint64 `json:"total_ns"`

	// Previous is the same rollup over the window before, absent when it was
	// not called then.
	Previous *RED `json:"previous,omitempty"`
}

// BackendCaller is one service's share of a backend.
type BackendCaller struct {
	Service string `json:"service"`
	RED
	TotalNs uint64 `json:"total_ns"`
}

// BackendStatement is one shape of call made to a backend.
//
// For a database that is a SQL statement with its literals replaced: the
// thousand queries that differ only in an order id are one statement, and a
// list that does not collapse them is a list of one thousand rows each taken
// once. For a broker or an API it is the operation.
type BackendStatement struct {
	// Statement is the normalized text, and Operation the verb where the
	// instrumentation recorded one: SELECT, INSERT, publish, GET.
	Statement string `json:"statement"`
	Operation string `json:"operation,omitempty"`
	// Database is the schema, or the topic or queue, the call was against.
	Database string `json:"database,omitempty"`
	// Services is who made these calls, a consumer's receive included.
	Services []string `json:"services,omitempty"`

	Calls   uint64 `json:"calls"`
	Errors  uint64 `json:"errors"`
	TotalNs uint64 `json:"total_ns"`
	AvgNs   uint64 `json:"avg_ns"`
	P95Ns   uint64 `json:"p95_ns"`
	MaxNs   uint64 `json:"max_ns"`
}

// BackendDetail is one backend and everything measurable about it.
type BackendDetail struct {
	Backend
	Range TimeRange `json:"range"`
	// Callers, worst share first.
	CallerDetail []BackendCaller `json:"caller_detail,omitempty"`
	// Statements ranked by total time, which is where the time actually goes:
	// the slowest single query is usually a nightly report nobody waits for.
	Statements []BackendStatement `json:"statements,omitempty"`
	// StatementsFrom is the oldest span the statements were computed from,
	// which is not where the window starts: statements are read from spans,
	// and spans are kept for days where the rollups above them keep weeks. A
	// month-long window over a week of spans is honest only if it says so.
	StatementsFrom time.Time `json:"statements_from,omitempty"`
}

// BackendFilter selects the backends a window contains.
type BackendFilter struct {
	Range       TimeRange
	Environment string
	// Name selects one backend for the detail read.
	Name  string
	Limit int
	// AllowedServices restricts the callers a backend is measured over. A
	// caller scoped to one team sees the database as their team uses it, which
	// is the honest answer: the rest of its traffic is not theirs to see.
	AllowedServices []string
}

// --- what is actually failing -----------------------------------------------

// ErrorClass is one kind of failure, with every occurrence of it collapsed
// into a single row.
//
// An error rate says a service is failing. It does not say what the failure
// is, and the distance between those two facts is most of an incident: four
// hundred timeouts against one database and four hundred null dereferences in
// one handler are the same 2% on a chart and two completely different
// afternoons.
//
// The identity of a class is the exception type and the shape of its message.
// The shape, not the text: `order 8412 not found` and `order 8413 not found`
// are one failure that happened twice, and a list that does not say so is a
// list of unique strings.
type ErrorClass struct {
	Service   string `json:"service"`
	Operation string `json:"operation"`
	// Type is the exception class where the instrumentation recorded one. It
	// is empty for a span that failed without an exception event — a returned
	// error, an HTTP status — and those are grouped by their status message
	// instead.
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
	// Source is "log" for a row read from ERROR lines alone, no failed span
	// behind them: Operation is then the logger that wrote them and Message
	// the line's shape. Empty for a row of failed spans.
	Source string `json:"source,omitempty"`

	Occurrences uint64    `json:"occurrences"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	// SampleTrace is the most recent trace this happened in, so the row is one
	// click from the thing itself rather than from a search that might not
	// find it.
	SampleTrace TraceID `json:"sample_trace"`
	// Location is where in the application's own code it was thrown —
	// `OrderService.java:142 · place` — read from the most recent stack, or
	// from the span's code attributes when it carried no stack. Empty when
	// the telemetry said neither.
	Location string `json:"location,omitempty"`
	// File, Line and Function are Location's parts, so the console can open that
	// line. InLibrary says the only frame known is a library's: not a place
	// anybody can fix, and worth saying so rather than sending them there.
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	InLibrary bool   `json:"in_library,omitempty"`
	// Kind is the span kind the row was read from.
	Kind string `json:"kind,omitempty"`
	// HTTPStatuses are the HTTP status codes the row's spans recorded, at most
	// four, smallest first. For a failure with no exception they are the only
	// account of what went wrong.
	HTTPStatuses []int `json:"http_statuses,omitempty"`
	// Target is what a client span called — `payments:7000/charge`,
	// `203.0.113.50:443/api/health` — as the most recent span recorded it.
	// Empty for a server span, or when the span named nothing.
	Target string `json:"target,omitempty"`
	// SampleMessage is the most recent real message with its secrets removed,
	// when the shape in Message hid part of it: which host, which port.
	SampleMessage string `json:"sample_message,omitempty"`
	// Plain says what happened in words, for a failure the runtime reported by
	// an operating-system code (ECONNREFUSED, ENOTFOUND...): the code's meaning
	// with the address and name the row recorded. Nil when there is no code.
	Plain *Phrase `json:"plain,omitempty"`
	// Advice is what kind of bug this is, the key of its steps in the console's
	// catalogues.
	Advice string `json:"advice,omitempty"`
	// AlsoOn names the client spans that recorded this same failure.
	AlsoOn []string `json:"also_on,omitempty"`
	// CausedBy is set when most of this row's traces fail further down, with a
	// failure that says what went wrong. The row is its symptom.
	CausedBy *ErrorCause `json:"caused_by,omitempty"`
	// Stack is the most recent occurrence's stack trace, as it was recorded.
	Stack string `json:"stack,omitempty"`
	// LogMessage is the error the sampled request wrote to its own log, for a
	// row whose spans recorded no exception and no message: a line of the same
	// span first, then of the same service in the same trace, the earliest one.
	// Secrets removed. A sample, never part of what groups the row.
	LogMessage string `json:"log_message,omitempty"`
	// Logs says why a row with no message from any source has none, one of
	// the FailureLogs values. Empty when it has a message.
	Logs FailureLogs `json:"logs,omitempty"`
	// URL is the address the most recent span that recorded one was about:
	// the URL a client called, or the path a server was asked for. Query
	// string and fragment cut, since that is where tokens travel.
	URL string `json:"url,omitempty"`
	// ServiceVersion is the release the most recent occurrence ran, which is
	// the one its file and line are true of.
	ServiceVersion string `json:"service_version,omitempty"`
	// Hosts are the host.name values the row's spans or lines carried, at
	// most three. Empty when the telemetry named no host.
	Hosts []string `json:"hosts,omitempty"`
	// Trend is the row's occurrences in TrendBuckets equal slices of the
	// window, oldest first: whether it is still happening, and since when.
	Trend []uint64 `json:"trend,omitempty"`
	// Transaction is the business transaction the most recent occurrence's
	// trace was: its root span's service and name. Nil when no trace was kept
	// or its root was not.
	Transaction *ErrorTransaction `json:"transaction,omitempty"`
}

// ErrorTransaction is the root of a failure's trace: the request the system
// was asked, in which the failure happened.
type ErrorTransaction struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	// Path is the root span's route, or its path without query string, for a
	// root named by its method alone (`GET`).
	Path string `json:"path,omitempty"`
}

// TrendBuckets is how many slices an error row's trend splits its window into.
const TrendBuckets = 24

// FailureLogs is what a service's logs could say about a failure that
// recorded nothing else. Each has a different fix, so the console names it.
type FailureLogs string

const (
	// FailureLogsNone: the service sent no log line in the window.
	FailureLogsNone FailureLogs = "none"
	// FailureLogsUntraced: it sent logs, and none carried a trace id, so no
	// line can be tied to the request that failed.
	FailureLogsUntraced FailureLogs = "untraced"
	// FailureLogsNoError: its logs carry trace ids, and the failed request
	// wrote no line at ERROR or above.
	FailureLogsNoError FailureLogs = "no_error"
)

// ErrorFilter selects the failures a window contains.
type ErrorFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	Limit       int

	AllowedServices []string
}

// ExceptionGroup is one kind of exception in one service, over every endpoint
// and message it was thrown with: a row of the errors page's Exceptions view,
// as a classic APM's Exceptions tab lists them.
type ExceptionGroup struct {
	Service string `json:"service"`
	// Type is the exception type, `HTTP 503` for a failure that recorded only
	// a status, empty for one that recorded neither.
	Type string `json:"type,omitempty"`
	// Logger names an ERROR line's logger when the line carried no exception
	// type: a logged error is grouped by who wrote it.
	Logger string `json:"logger,omitempty"`
	// Source is "log" when every occurrence was an ERROR line with no failed
	// span behind it.
	Source      string `json:"source,omitempty"`
	Occurrences uint64 `json:"occurrences"`
	// Ignored is how many of them an error rule took out of the error count:
	// listed, as a classic APM lists an ignored exception, never counted
	// against an endpoint.
	Ignored    uint64    `json:"ignored,omitempty"`
	PerMinute  float64   `json:"per_minute"`
	Operations uint64    `json:"operations"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	// SampleMessage is the most recent real message, secrets removed.
	SampleMessage string `json:"sample_message,omitempty"`
}

// --- the processes behind a service -----------------------------------------

// ServiceInstance is one process of a service: one pod, one container, one
// machine.
//
// A service is a pool, and every other rollup here measures the pool. That
// hides the failure mode that wastes the most time in practice — one instance
// is broken and nineteen others are answering, so the average is fine, no
// endpoint is to blame, and the afternoon goes into traces.
type ServiceInstance struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	RED
	LastSeen time.Time `json:"last_seen"`
	// Previous is the same rollup over the window before, absent when this
	// instance was not answering then — which is what a new pod looks like,
	// and is a different fact from one that got worse.
	Previous *RED `json:"previous,omitempty"`
	// Resources is what the process's own runtime reported beside its spans.
	// Absent when it sends no metrics: an instance that reports nothing is not
	// an instance at 0% CPU.
	Resources *InstanceResources `json:"resources,omitempty"`
}

// InstanceResources is one process's machine, read from its runtime metrics.
//
// The question it answers is the one the RED row cannot: this instance is
// slow — is it busy, full, or collecting garbage? Each field is zero when no
// metric for it arrived, and the console shows a dash rather than a zero.
type InstanceResources struct {
	// CPU is the process's share of the machine, 0..1: its mean and its peak
	// over the window. The peak finds the spike, the mean says whether it is
	// the normal state.
	CPUMean float64 `json:"cpu_mean,omitempty"`
	CPUPeak float64 `json:"cpu_peak,omitempty"`
	// MemoryBytes is the peak resident or runtime memory in use.
	MemoryBytes float64 `json:"memory_bytes,omitempty"`
	// HeapUsed and HeapLimit are the managed heap, where the runtime reports
	// one with a ceiling (the JVM does, Go with GOMEMLIMIT does). HeapLimit
	// is what turns "1.8 GB" into "96% of what it may have".
	HeapUsedBytes  float64 `json:"heap_used_bytes,omitempty"`
	HeapLimitBytes float64 `json:"heap_limit_bytes,omitempty"`
	// HeapCommittedBytes is what the runtime took from the operating system for
	// its heap, in use or not: the gap between this and the heap's floor is
	// why a JVM can look full and need a fraction of it.
	HeapCommittedBytes float64 `json:"heap_committed_bytes,omitempty"`
	// NonHeapBytes is the runtime's own memory outside the heap: metaspace,
	// code cache, buffer pools.
	NonHeapBytes float64 `json:"non_heap_bytes,omitempty"`
	// GCShare is the fraction of wall time spent in garbage collection, 0..1.
	// Above a few per cent a runtime is working for itself rather than for
	// its callers.
	GCShare float64 `json:"gc_share,omitempty"`
	// Threads is the peak count of threads, goroutines or pool workers.
	Threads float64 `json:"threads,omitempty"`
}

// HeapFraction is the heap's peak share of its limit, or zero without one.
func (r InstanceResources) HeapFraction() float64 {
	if r.HeapLimitBytes <= 0 {
		return 0
	}
	return r.HeapUsedBytes / r.HeapLimitBytes
}

// HeapFilter selects the heap floors of one service's processes.
type HeapFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	Step        time.Duration
}

// HeapFloor is a heap's lowest reading in one bucket: what survived the
// collections in it.
type HeapFloor struct {
	Timestamp time.Time `json:"timestamp"`
	Bytes     float64   `json:"bytes"`
}

// HeapSeries is one process's heap floors over the window, from the first
// heap metric its runtime reports, and the heap's ceiling where it has one.
type HeapSeries struct {
	Instance   string      `json:"instance"`
	Metric     string      `json:"metric"`
	LimitBytes float64     `json:"limit_bytes,omitempty"`
	Floors     []HeapFloor `json:"floors"`
}

// InstanceFilter selects the processes behind one service.
type InstanceFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	Limit       int
}

// ErrorCause is the failure further down that a row of errors reports.
type ErrorCause struct {
	Service   string `json:"service"`
	Operation string `json:"operation,omitempty"`
	Type      string `json:"type,omitempty"`
	// Message is the cause's row key: its message with the numbers and ids
	// made `?`, so it groups and is not for reading.
	Message string `json:"message,omitempty"`
	// SampleMessage is the cause row's most recent real message, secrets out.
	SampleMessage string `json:"sample_message,omitempty"`
	// Plain is the cause row's Plain.
	Plain    *Phrase `json:"plain,omitempty"`
	Location string  `json:"location,omitempty"`
	// InLibrary is the cause row's InLibrary: Location is not a line to fix.
	InLibrary bool `json:"in_library,omitempty"`
	// Share is the fraction of the symptom's traces that end in this failure.
	Share float64 `json:"share"`
}

// Text is the cause's message to show: a real one when the row kept it.
// `connect ECONNREFUSED ?.?.?.?:?` says less than the address it replaced.
func (c ErrorCause) Text() string {
	if c.SampleMessage != "" {
		return c.SampleMessage
	}
	return c.Message
}

// CacheWriterFilter selects one service's writes to a cache.
type CacheWriterFilter struct {
	Range       TimeRange
	Service     string
	Environment string
}

// CacheWriter is one place a service writes to a cache, by the command it uses.
type CacheWriter struct {
	Command   string `json:"command"`
	Operation string `json:"operation"`
	// Type is the Redis value type the command stores: string, hash, list,
	// set or zset.
	Type     string    `json:"type"`
	Calls    uint64    `json:"calls"`
	LastSeen time.Time `json:"last_seen"`
}

// cacheWrites is the Redis value type each write command stores, and
// cacheReads the type each read command requires. WRONGTYPE is exactly a read
// of one type finding a key that holds another, so a write that stores the
// type the failing read needs cannot have caused it.
var (
	cacheWrites = map[string]string{
		"SET": "string", "SETEX": "string", "MSET": "string", "APPEND": "string", "GETSET": "string",
		"HSET": "hash", "HMSET": "hash",
		"LPUSH": "list", "RPUSH": "list",
		"SADD": "set",
		"ZADD": "zset",
	}
	cacheReads = map[string]string{
		"GET": "string", "MGET": "string", "GETRANGE": "string", "STRLEN": "string", "INCR": "string", "INCRBY": "string", "DECR": "string",
		"HGET": "hash", "HGETALL": "hash", "HMGET": "hash", "HKEYS": "hash", "HVALS": "hash", "HLEN": "hash", "HINCRBY": "hash",
		"LRANGE": "list", "LLEN": "list", "LPOP": "list", "RPOP": "list", "LINDEX": "list",
		"SMEMBERS": "set", "SISMEMBER": "set", "SCARD": "set",
		"ZRANGE": "zset", "ZSCORE": "zset", "ZCARD": "zset", "ZRANK": "zset",
	}
)

// CacheWriteCommands is every write command whose stored type is known, sorted.
func CacheWriteCommands() []string {
	out := make([]string, 0, len(cacheWrites))
	for command := range cacheWrites {
		out = append(out, command)
	}
	sort.Strings(out)
	return out
}

// CacheWritesNotStoring is every write command that stores a type other than
// valueType, sorted: the writes that can leave a key a read of valueType
// fails on with WRONGTYPE.
func CacheWritesNotStoring(valueType string) []string {
	out := []string{}
	for _, command := range CacheWriteCommands() {
		if cacheWrites[command] != valueType {
			out = append(out, command)
		}
	}
	return out
}

// CacheWriteType is the type a write command stores, "" when unknown.
func CacheWriteType(command string) string { return cacheWrites[strings.ToUpper(command)] }

// CacheReadType is the type a read command requires, "" when unknown.
func CacheReadType(command string) string { return cacheReads[strings.ToUpper(command)] }

// LatencyLadder is the set of thresholds, in milliseconds, requests are counted
// under per minute at write time. It is fixed because the counts are
// pre-aggregated: a threshold off the ladder would have to be interpolated.
var LatencyLadder = []int{5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000}
