package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// This file holds the one vocabulary the incident-engineering layer reasons
// in. A span, a log line, a metric anomaly and a deploy are four shapes in
// three stores; nothing could put them on a single timeline until they became
// the same kind of thing.
//
// SignalEvent is a read-side projection. Nothing writes it: it is built when
// an investigation runs, from rows the collector already stored. That is the
// whole reason this layer could be added without touching the hot path.

// EventType is what a signal event is. The set is closed: a type nothing can
// produce is a type no rule can be written against, and a rules engine over an
// open vocabulary is a rules engine that silently does nothing.
type EventType string

const (
	// The four primitives, projected straight from storage.
	EventRequest    EventType = "request"
	EventSpan       EventType = "span"
	EventLog        EventType = "log"
	EventError      EventType = "error"
	EventDeployment EventType = "deployment"

	// The derived types. Each is a classification a rule applies to one of the
	// primitives above; the rules live in causal.Classify, in one place, so
	// that "what counts as a timeout" has exactly one answer.
	EventMetricAnomaly     EventType = "metric_anomaly"
	EventDependencyFailure EventType = "dependency_failure"
	EventTimeout           EventType = "timeout"
	EventDBSlowQuery       EventType = "db_slow_query"
	EventPoolExhaustion    EventType = "connection_pool_exhaustion"
	EventQueueLag          EventType = "queue_lag"
	EventCacheFailure      EventType = "cache_failure"
	EventInfraAnomaly      EventType = "infrastructure_anomaly"
)

// eventTypes is every type in the order they are rendered in a legend, and the
// set a parser accepts.
var eventTypes = []EventType{
	EventRequest, EventSpan, EventLog, EventError, EventMetricAnomaly,
	EventDeployment, EventDependencyFailure, EventTimeout, EventDBSlowQuery,
	EventPoolExhaustion, EventQueueLag, EventCacheFailure, EventInfraAnomaly,
}

// EventTypes lists every type, for a filter and for an error message.
func EventTypes() []EventType { return append([]EventType(nil), eventTypes...) }

// Valid reports whether the type is one this build knows.
func (t EventType) Valid() bool {
	for _, known := range eventTypes {
		if known == t {
			return true
		}
	}
	return false
}

// IsFailure reports whether the type is one that, on its own, says something
// went wrong. It is what separates the events a first-bad-event search
// considers from the ones that are only context.
func (t EventType) IsFailure() bool {
	switch t {
	case EventError, EventTimeout, EventDependencyFailure, EventPoolExhaustion,
		EventCacheFailure, EventQueueLag, EventDBSlowQuery:
		return true
	default:
		return false
	}
}

// AnomalySeverity grades how far outside its baseline a measurement sits.
//
// It is a separate type from the log Severity and from alerting's: those two
// are levels somebody declared, and this one is computed. Conflating them
// would let a rule written for one be applied to the other.
type AnomalySeverity string

const (
	SeverityNone     AnomalySeverity = "none"
	SeverityLow      AnomalySeverity = "low"
	SeverityMedium   AnomalySeverity = "medium"
	SeverityHigh     AnomalySeverity = "high"
	SeverityCritical AnomalySeverity = "critical"
)

var anomalyRank = map[AnomalySeverity]int{
	SeverityNone: 0, SeverityLow: 1, SeverityMedium: 2, SeverityHigh: 3, SeverityCritical: 4,
}

// Rank orders severities, so "at least medium" is a comparison rather than a
// list of cases repeated at every call site.
func (s AnomalySeverity) Rank() int { return anomalyRank[s] }

// AtLeast reports whether this severity is as bad as another.
func (s AnomalySeverity) AtLeast(other AnomalySeverity) bool { return s.Rank() >= other.Rank() }

// SignalEvent is one thing that happened, in the one shape everything happens
// in.
//
// Every field is optional except Timestamp and Type: a log line has no
// duration, a metric anomaly has no trace, and a deploy has neither. A shape
// per source would mean a timeline that cannot be sorted.
type SignalEvent struct {
	// ID is derived from the content, not assigned. Two investigations over
	// the same window must produce the same identifiers or a causal edge
	// stored by one cannot be resolved by the other.
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Type      EventType `json:"type"`
	// Severity is the computed grade for an anomaly, and the mapped log level
	// for a log line. It is what a timeline colours by.
	Severity AnomalySeverity `json:"severity,omitempty"`

	TraceID      string `json:"trace_id,omitempty"`
	SpanID       string `json:"span_id,omitempty"`
	ParentSpanID string `json:"parent_span_id,omitempty"`

	Service        string `json:"service,omitempty"`
	ServiceVersion string `json:"service_version,omitempty"`
	Environment    string `json:"environment,omitempty"`
	// Host is whatever identified the process: a hostname, a container id, a
	// pod name. One field, because an operator wants to know *where* and does
	// not care which orchestrator supplied the answer.
	Host string `json:"host,omitempty"`

	// Endpoint is the route template, never a filled-in path: a path with an
	// id in it is a new endpoint every request.
	Endpoint string `json:"endpoint,omitempty"`
	// Dependency is what was called — a database, a cache, a broker, another
	// service. It is the edge an event sits on, when it sits on one.
	Dependency string `json:"dependency,omitempty"`

	DurationNS uint64 `json:"duration_ns,omitempty"`
	HTTPStatus uint16 `json:"http_status,omitempty"`
	Status     string `json:"status,omitempty"`

	// Fingerprint is the issue identity, set on error-bearing events. It is
	// what collapses a hundred thousand rows into one line.
	Fingerprint string `json:"fingerprint,omitempty"`
	// DeploymentID references change_events.id when this event is a change.
	DeploymentID int64 `json:"deployment_id,omitempty"`

	// Value, Baseline and Deviation are the numbers behind an anomaly, and are
	// zero on everything else. Deviation is in standard deviations where the
	// detector has them and in multiples of the baseline where it does not;
	// Detector says which, so a reader is never left guessing at the unit.
	Value     float64 `json:"value,omitempty"`
	Baseline  float64 `json:"baseline,omitempty"`
	Deviation float64 `json:"deviation,omitempty"`
	Detector  string  `json:"detector,omitempty"`

	// Message is the human-readable line: a log body, a status message, a
	// deploy title. Already redacted by the time it is in here.
	Message string `json:"message,omitempty"`
	// MessagePhrase is Message in catalogue form where the engine wrote it
	// (an anomaly's summary); a log body or a deploy title has none.
	MessagePhrase *Phrase `json:"message_phrase,omitempty"`

	// FirstBad marks the one event a first-bad-event search selected. At most
	// one event in an investigation carries it.
	FirstBad bool `json:"first_bad,omitempty"`

	// Chronic marks a failure that was already happening before the incident
	// started, at the rate it happens since. It stays on the timeline and is
	// left out of the reasoning about what started the incident.
	Chronic bool `json:"chronic,omitempty"`

	// Attributes carries whatever else mattered, redacted. It is a map rather
	// than typed fields because the interesting attribute during an incident
	// is always the one nobody thought to model.
	Attributes map[string]string `json:"attributes,omitempty"`
}

// Subject is how the event is named in a sentence.
func (e SignalEvent) Subject() string {
	switch {
	case e.Service != "" && e.Dependency != "":
		return e.Service + " → " + e.Dependency
	case e.Service != "" && e.Endpoint != "":
		return e.Service + " " + e.Endpoint
	case e.Service != "":
		return e.Service
	case e.Dependency != "":
		return e.Dependency
	default:
		return string(e.Type)
	}
}

// Component is the thing an event is evidence *about*: the dependency when
// there is one, the service otherwise.
//
// Root-cause candidates are components, not events, and this is the function
// that says which component an event votes for. A slow call from order to
// PostgreSQL is evidence about PostgreSQL, not about order.
func (e SignalEvent) Component() string {
	if e.Dependency != "" {
		return e.Dependency
	}
	return e.Service
}

// DeriveID computes the deterministic identifier and stores it.
//
// The inputs are everything that distinguishes one event from another at the
// same instant. Timestamps go in at nanosecond resolution because two errors
// in the same millisecond on the same endpoint are two errors.
func (e SignalEvent) DeriveID() SignalEvent {
	parts := []string{
		string(e.Type),
		strconv.FormatInt(e.Timestamp.UTC().UnixNano(), 10),
		e.Service, e.Environment, e.Endpoint, e.Dependency,
		e.TraceID, e.SpanID, e.Fingerprint, e.Detector,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	e.ID = hex.EncodeToString(sum[:8])
	return e
}

// Issue is one error identity and everything counted under it.
//
// It is what turns "12,431 errors" into "three problems", which is the only
// form of that number anybody can act on.
type Issue struct {
	Fingerprint string `json:"fingerprint"`
	Service     string `json:"service"`
	Environment string `json:"environment,omitempty"`
	// Exception is the type name where one was reported, and the normalised
	// message shape where it was not.
	Exception string `json:"exception,omitempty"`
	// Message is the identity's shape, every number and id made `?`: it
	// groups, it is not for reading.
	Message string `json:"message,omitempty"`
	// SampleMessage is one real message of it with secrets removed, when the
	// shape hid part of it: which host, which port. As ErrorClass's.
	SampleMessage string `json:"sample_message,omitempty"`
	// Plain says it in words when it names a network code, as ErrorClass's.
	Plain *Phrase `json:"plain,omitempty"`
	// Location is where in the code it was thrown, `app.py:48 · product`: the
	// application's own innermost frame of the most recent stack, or the span's
	// code.* attributes. Empty when the telemetry said neither; the endpoint is
	// not a code position and is never put here.
	Location string `json:"location,omitempty"`
	// File and Line are Location's parts, so the console can open that line.
	// InLibrary says the only frame known is a library's.
	File       string `json:"file,omitempty"`
	Line       int    `json:"line,omitempty"`
	InLibrary  bool   `json:"in_library,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	Dependency string `json:"dependency,omitempty"`
	HTTPStatus uint16 `json:"http_status,omitempty"`
	// LogMessage and Logs are ErrorClass's: what a sampled request wrote to
	// its log when its spans recorded no exception and no message, or why
	// there is no such line.
	LogMessage string      `json:"log_message,omitempty"`
	Logs       FailureLogs `json:"logs,omitempty"`

	OccurrenceCount uint64    `json:"occurrence_count"`
	FirstSeen       time.Time `json:"first_seen"`
	LastSeen        time.Time `json:"last_seen"`

	// AffectedTraces is a sample, not the whole set: an issue with a million
	// occurrences has a million traces and nobody opens more than a handful.
	AffectedTraces    []string `json:"affected_traces,omitempty"`
	AffectedEndpoints []string `json:"affected_endpoints,omitempty"`
	// TraceCount and EndpointCount are the real cardinalities behind those
	// samples, so a list of five traces cannot be read as "this happened five
	// times".
	TraceCount    uint64 `json:"trace_count,omitempty"`
	EndpointCount uint64 `json:"endpoint_count,omitempty"`
}

// IssueFilter selects issues over a window.
type IssueFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	Endpoint    string
	// Fingerprint narrows to one issue, which is how the detail page is read.
	Fingerprint string
	Limit       int

	AllowedServices []string
}

// Anomaly is one measurement outside its baseline, with everything needed to
// check that judgement by hand.
type Anomaly struct {
	Subject string    `json:"subject"`
	Service string    `json:"service,omitempty"`
	Metric  string    `json:"metric"`
	Kind    EventType `json:"kind"`

	Timestamp time.Time `json:"timestamp"`
	// DurationSeconds is how long the series stayed outside the band. Zero
	// means it was a single bucket, which is a different fact from "it is
	// still going".
	DurationSeconds float64 `json:"duration_seconds,omitempty"`

	Baseline  float64 `json:"baseline"`
	Current   float64 `json:"current"`
	Deviation float64 `json:"deviation"`
	// Unit names what Deviation is measured in: "sigma" for the z-score and
	// MAD detectors, "ratio" for the ones that compare against a level.
	Unit     string `json:"unit"`
	Detector string `json:"detector"`

	Severity AnomalySeverity `json:"severity"`
	// Confirmations are the independent signals that agreed, and the reason a
	// severity was promoted. An anomaly with none of them stays low however
	// large its deviation, because one detector on one series is one opinion.
	Confirmations []string `json:"confirmations,omitempty"`
	// Summary is the sentence the timeline shows.
	Summary string `json:"summary"`
	// SummaryPhrase is Summary in catalogue form (see Phrase).
	SummaryPhrase *Phrase `json:"summary_phrase,omitempty"`
}

// Event projects an anomaly into the common vocabulary.
func (a Anomaly) Event() SignalEvent {
	return SignalEvent{
		Timestamp:     a.Timestamp,
		Type:          a.Kind,
		Severity:      a.Severity,
		Service:       a.Service,
		Value:         a.Current,
		Baseline:      a.Baseline,
		Deviation:     a.Deviation,
		Detector:      a.Detector,
		Message:       a.Summary,
		MessagePhrase: a.SummaryPhrase,
	}.DeriveID()
}

// SignalFilter selects the telemetry an investigation reads.
//
// It is one filter for every signal query rather than one per query, because
// an investigation asks the same question — this window, these services, this
// environment — of spans, logs and metrics in turn, and three filters that can
// drift apart would eventually be pointed at three different windows.
type SignalFilter struct {
	Range       TimeRange
	Environment string
	// Service narrows to one; Services narrows to the set an incident covers.
	// Both empty means the whole estate, which is what the first pass of an
	// investigation wants.
	Service  string
	Services []string
	// Operation narrows to one endpoint.
	Operation string
	// SlowThresholdNS is the duration above which a dependency call counts as
	// slow. It is passed in rather than fixed here because it is a property of
	// the caller's timeout budget, not of the storage layer.
	SlowThresholdNS uint64
	Limit           int

	AllowedServices []string
}

// TraceCoverage is how much of the failing traffic each component touched.
//
// It is the trace-evidence term's only honest input: a share that was counted
// rather than inferred from which services happen to appear in a sample of
// events.
type TraceCoverage struct {
	// FailingTraces is the denominator: how many failing traces were sampled.
	FailingTraces uint64 `json:"failing_traces"`
	// Counts is per component; Shares is Counts over FailingTraces.
	Counts map[string]uint64  `json:"counts"`
	Shares map[string]float64 `json:"shares"`
}

// SignalCounts are the aggregates behind a blast radius, counted in the store
// over the whole window rather than derived from a sample.
type SignalCounts struct {
	Traces    uint64 `json:"traces"`
	Requests  uint64 `json:"requests"`
	Errors    uint64 `json:"errors"`
	Timeouts  uint64 `json:"timeouts"`
	Services  uint64 `json:"services"`
	Endpoints uint64 `json:"endpoints"`
	// LatencyImpactNS is how much p95 rose across the affected services, in
	// nanoseconds, summed.
	LatencyImpactNS int64 `json:"latency_impact_ns"`

	// ClientCalls and DistinctClientCalls are the two halves of the retry
	// ratio. A logical call is one (trace, service, operation): a client that
	// attempts it four times contributes four to the first and one to the
	// second, which is the only way to tell a retry storm from ordinary load.
	//
	// Only calls with a failed attempt count: a retry follows a failure, and the
	// same query made twenty times in a healthy request is a loop, not a retry.
	// Calls to a database or a cache are left out for the same reason.
	ClientCalls         uint64 `json:"client_calls,omitempty"`
	DistinctClientCalls uint64 `json:"distinct_client_calls,omitempty"`

	// HTTPRequests and HTTP5xx are the server spans with a status, and those
	// with a 5xx. Errors counts every failed span of any kind.
	HTTPRequests uint64 `json:"http_requests,omitempty"`
	HTTP5xx      uint64 `json:"http_5xx,omitempty"`
}

// RetryRatio is retries over first attempts. Zero means either no retries or
// nothing measured, and the rules that read it treat both the same way: a
// storm is a positive number, not the absence of one.
func (c SignalCounts) RetryRatio() float64 {
	if c.DistinctClientCalls == 0 || c.ClientCalls <= c.DistinctClientCalls {
		return 0
	}
	return float64(c.ClientCalls-c.DistinctClientCalls) / float64(c.DistinctClientCalls)
}

// ResourceSnapshot is the worst utilisation each resource of one service
// reached in the window.
//
// Every field is a fraction of a limit, 0..1, whatever unit the exporter used:
// an instance emitting percentages and one emitting ratios must produce the
// same saturation judgement, and normalising at read time is the only place
// that can be guaranteed.
type ResourceSnapshot struct {
	Service            string  `json:"service"`
	CPU                float64 `json:"cpu,omitempty"`
	Memory             float64 `json:"memory,omitempty"`
	Disk               float64 `json:"disk,omitempty"`
	PoolUtilisation    float64 `json:"pool_utilisation,omitempty"`
	WaitingConnections float64 `json:"waiting_connections,omitempty"`
	QueueLagSeconds    float64 `json:"queue_lag_seconds,omitempty"`
	QueueLagMessages   float64 `json:"queue_lag_messages,omitempty"`
	// CacheHitRatio is the window's *lowest* hit ratio, not its highest: this
	// is the one measurement here whose bad direction is down. Zero means
	// nothing reported one.
	CacheHitRatio float64 `json:"cache_hit_ratio,omitempty"`
	// CPUThrottled is the share of CFS scheduling periods in which a container
	// hit its CPU quota. It is not a utilisation: a container limited to two
	// cores on a host of sixteen reads 12% busy to the host while every thread
	// in it waits for the next period.
	CPUThrottled float64 `json:"cpu_throttled,omitempty"`
}

// ThrottledSaturation is the share of throttled periods that counts as
// running out. Each throttled period stalls every runnable thread in the
// container until the next one begins — up to 100ms at Docker's default — so
// with a quarter of them throttled, a request that spans a handful of periods
// is more likely than not to wait in at least one.
const ThrottledSaturation = 0.25

// Saturated reports whether any resource is close enough to its limit to be
// worth calling out. 0.85 is where queueing theory stops being kind: latency
// rises faster than utilisation from there on.
func (r ResourceSnapshot) Saturated() bool {
	return r.CPU >= 0.85 || r.Memory >= 0.85 || r.Disk >= 0.85 || r.PoolUtilisation >= 0.85 ||
		r.CPUThrottled >= ThrottledSaturation
}
