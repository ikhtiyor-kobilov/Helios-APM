package model

import "time"

// Requests, one by one, sorted into what an operator acts on.
//
// The transaction scorecard answers "how did checkout do"; it is kept in a
// rollup, so it can grade a month but cannot hand over the requests behind a
// number. The map's side panel and the charts under it ask the other
// question — "show me the slow ones, the 5xx ones, the ones that hid an
// exception" — and that can only be answered from the spans themselves, which
// is what these types describe.
//
// A request is an entry span: a server or consumer span, which is where a
// service was asked to do something. Every request is in exactly one of the
// five grades (normal, slow, very slow, stalled, error). The HTTP classes and
// "suspicious" are a second, overlapping view of the same requests: a 503 is
// both an error and a 5xx, a 404 is normal-or-slow and a 4xx.

// Request categories, as the API names them.
const (
	RequestNormal     = "normal"
	RequestSlow       = "slow"
	RequestVerySlow   = "very_slow"
	RequestStalled    = "stalled"
	RequestError      = "error"
	RequestHTTP4xx    = "4xx"
	RequestHTTP5xx    = "5xx"
	RequestSuspicious = "suspicious"
)

// RequestCategories lists every category a request list can be filtered by.
var RequestCategories = []string{
	RequestNormal, RequestSlow, RequestVerySlow, RequestStalled,
	RequestError, RequestHTTP4xx, RequestHTTP5xx, RequestSuspicious,
}

// IsRequestCategory reports whether c names a category.
func IsRequestCategory(c string) bool {
	for _, known := range RequestCategories {
		if known == c {
			return true
		}
	}
	return false
}

// RequestFilter selects the requests a breakdown or a list is about.
type RequestFilter struct {
	Range       TimeRange
	Environment string
	// Services narrows to requests these services received. Empty is every
	// service the caller may see.
	Services []string
	// Operation narrows to one operation (span name) of those services.
	Operation string
	// Entry keeps only requests that began a trace: what the system as a
	// whole was asked, rather than what each tier was asked on its behalf.
	// Without it a request crossing four services is counted four times.
	Entry bool
	// Step buckets a breakdown's series. Zero asks for totals only.
	Step time.Duration
	// CompareOffset is how far back the comparison window starts: the window
	// before (its own width) by default, a day, a week. Negative turns the
	// comparison off.
	CompareOffset time.Duration
	// Category narrows a list to one category; empty is every request.
	Category string
	Limit    int

	AllowedServices []string
	// Thresholds are the operators' static slow/very slow/stall thresholds,
	// which win over the baseline multiples for the transactions they name.
	Thresholds []TransactionThresholds
	// Attributes keep only requests whose span carries each value exactly:
	// "every request of tenant acme".
	Attributes map[string]string
	// Collect names the span attributes each listed request carries back
	// (the instance's data collectors).
	Collect []string
}

// RequestBreakdown counts a set of requests by category.
//
// Normal+Slow+VerySlow+Stalled+Errors is Calls. HTTP4xx, HTTP5xx and
// Suspicious overlap those.
type RequestBreakdown struct {
	Calls    uint64 `json:"calls"`
	Normal   uint64 `json:"normal"`
	Slow     uint64 `json:"slow"`
	VerySlow uint64 `json:"very_slow"`
	Stalled  uint64 `json:"stalled"`
	Errors   uint64 `json:"errors"`
	HTTP4xx  uint64 `json:"http_4xx"`
	HTTP5xx  uint64 `json:"http_5xx"`
	// Suspicious requests answered without an error but recorded an
	// exception on the way: a swallowed failure, a retry that hid one, a
	// fallback serving stale data. They look healthy on every rate.
	Suspicious uint64 `json:"suspicious"`
	// DurationSumNs and the quantiles describe how long the requests took.
	DurationSumNs uint64 `json:"duration_sum_ns"`
	P50Ns         uint64 `json:"p50_ns"`
	P95Ns         uint64 `json:"p95_ns"`
	P99Ns         uint64 `json:"p99_ns"`
}

// Add accumulates other into b. Quantiles cannot be summed, so they are left
// as they are; the caller that needs them over a sum asks the store.
func (b *RequestBreakdown) Add(other RequestBreakdown) {
	b.Calls += other.Calls
	b.Normal += other.Normal
	b.Slow += other.Slow
	b.VerySlow += other.VerySlow
	b.Stalled += other.Stalled
	b.Errors += other.Errors
	b.HTTP4xx += other.HTTP4xx
	b.HTTP5xx += other.HTTP5xx
	b.Suspicious += other.Suspicious
	b.DurationSumNs += other.DurationSumNs
}

// RequestBucket is one step of a breakdown's series.
type RequestBucket struct {
	Time time.Time `json:"ts"`
	RequestBreakdown
}

// RequestProblem is a group of failing or suspicious requests that share an
// operation, a status and a message: the line an operator reads to decide
// whether forty errors are one bug or forty.
type RequestProblem struct {
	Category   string `json:"category"`
	Service    string `json:"service"`
	Operation  string `json:"operation"`
	HTTPStatus uint16 `json:"http_status"`
	Message    string `json:"message"`
	// Plain says a network code in the message in words, as the errors
	// page does. Nil when the message names none.
	Plain       *Phrase   `json:"plain,omitempty"`
	Count       uint64    `json:"count"`
	LastSeen    time.Time `json:"last_seen"`
	SampleTrace TraceID   `json:"sample_trace_id"`
}

// RequestSummary is the breakdown of a window, its series, the same totals
// over the window before, and the problems behind the bad counts.
type RequestSummary struct {
	Range    TimeRange         `json:"range"`
	Step     string            `json:"step,omitempty"`
	Totals   RequestBreakdown  `json:"totals"`
	Previous *RequestBreakdown `json:"previous,omitempty"`
	Series   []RequestBucket   `json:"series"`
	// PreviousSeries is the comparison window's series, bucket for bucket,
	// so a chart can draw it dashed under the window's own.
	PreviousSeries []RequestBucket `json:"previous_series,omitempty"`
	// Compare is the comparison window, when there is one.
	Compare  *TimeRange       `json:"compare,omitempty"`
	Problems []RequestProblem `json:"problems"`
}

// RequestSample is one request, as a list of them shows it.
type RequestSample struct {
	TraceID    TraceID   `json:"trace_id"`
	Time       time.Time `json:"ts"`
	Service    string    `json:"service"`
	Operation  string    `json:"operation"`
	DurationNs uint64    `json:"duration_ns"`
	HTTPMethod string    `json:"http_method,omitempty"`
	HTTPStatus uint16    `json:"http_status,omitempty"`
	Status     string    `json:"status"`
	Message    string    `json:"message,omitempty"`
	// Category is the grade (normal, slow, very_slow, stalled, error).
	Category string `json:"category"`
	// SlowNs is the threshold the request was graded against, so a list can
	// say "1.4s, slow above 300ms" rather than leave the reader to guess.
	SlowNs uint64 `json:"slow_ns,omitempty"`
	// Collected is the request's value for each data collector it set.
	Collected map[string]string `json:"collected,omitempty"`
}
