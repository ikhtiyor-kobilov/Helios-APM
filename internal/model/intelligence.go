package model

import (
	"fmt"
	"time"
)

// This file holds the shapes the intelligence plane speaks in: the metric a
// question is asked about, the series an analyser reads, the regime shift a
// detector finds, the change events RCA joins against, and the ranked answer
// the console renders.
//
// Every number that went into a score is carried alongside the score. An
// operator at 3am will not act on a ranking they cannot check, so the API
// refuses to emit one.

// MetricKind names one series derivable from a RED rollup.
//
// The values match the `metric` column of `baseline_models`, so a model fitted
// against a series can be stored without a second vocabulary.
type MetricKind string

const (
	MetricLatencyP99 MetricKind = "latency_p99"
	MetricLatencyP95 MetricKind = "latency_p95"
	MetricLatencyP50 MetricKind = "latency_p50"
	MetricErrorRate  MetricKind = "error_rate"
	MetricRate       MetricKind = "rate"
)

// Unit is what one value of the metric is measured in, so a renderer does not
// have to infer it from the name.
func (m MetricKind) Unit() string {
	switch m {
	case MetricLatencyP99, MetricLatencyP95, MetricLatencyP50:
		return "ns"
	case MetricErrorRate:
		return "ratio"
	case MetricRate:
		return "per_second"
	default:
		return ""
	}
}

func (m MetricKind) Valid() bool { return m.Unit() != "" }

// ParseMetricKind accepts the wire form, defaulting to p99 latency: it is the
// metric an operator is looking at when they ask why something got slow.
func ParseMetricKind(s string) (MetricKind, error) {
	if s == "" {
		return MetricLatencyP99, nil
	}
	m := MetricKind(s)
	if !m.Valid() {
		return "", fmt.Errorf("unknown metric %q: want latency_p99, latency_p50, error_rate or rate", s)
	}
	return m, nil
}

// SeriesPoint is one bucket of a metric series.
type SeriesPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

// Series is one metric over time for one subject.
//
// Subject is a service, a service operation, or a call between two services;
// it is rendered as written rather than parsed, so a caller may name whatever
// it measured.
type Series struct {
	Subject     string        `json:"subject"`
	Metric      MetricKind    `json:"metric"`
	Range       TimeRange     `json:"range"`
	StepSeconds int           `json:"step_seconds"`
	Points      []SeriesPoint `json:"points"`
}

// Values drops the timestamps. Detectors work on the values alone; the index
// maps back to Points for the timestamp of anything they find.
func (s Series) Values() []float64 {
	out := make([]float64, len(s.Points))
	for i, p := range s.Points {
		out[i] = p.Value
	}
	return out
}

// MinCallsFor is the fewest calls a percentile means anything over: below
// 1/(1-q) of them the slowest call is the percentile. A p99 of 35 calls is
// their maximum, and on prod one 53ms request among them read as +7.9σ.
// Zero for a measure that is a count or a share, meaningful at any size.
func MinCallsFor(m MetricKind) uint64 {
	switch m {
	case MetricLatencyP99:
		return 100
	case MetricLatencyP95:
		return 20
	case MetricLatencyP50:
		return 2
	default:
		return 0
	}
}

// Metric projects one measure out of a RED series.
//
// A bucket in which nothing was called carries no measurement — an error rate
// of zero over zero calls is not an observation — so those buckets are left
// out rather than emitted as zeroes that a correlation would treat as data.
// So is a percentile of a bucket with fewer calls than MinCallsFor: it is the
// bucket's slowest call, and a detector would read one slow request as a
// shift.
func (s REDSeries) Metric(m MetricKind) Series {
	subject := s.Service
	if s.Operation != "" {
		subject = s.Service + " " + s.Operation
	}

	series := Series{
		Subject:     subject,
		Metric:      m,
		Range:       s.Range,
		StepSeconds: s.StepSeconds,
		Points:      make([]SeriesPoint, 0, len(s.Points)),
	}
	floor := MinCallsFor(m)
	for _, p := range s.Points {
		if p.Calls == 0 || p.Calls < floor {
			continue
		}
		var v float64
		switch m {
		case MetricLatencyP99:
			v = float64(p.Latency.P99)
		case MetricLatencyP95:
			v = float64(p.Latency.P95)
		case MetricLatencyP50:
			v = float64(p.Latency.P50)
		case MetricErrorRate:
			v = p.ErrorRate
		case MetricRate:
			v = p.CallsPerSec
		}
		series.Points = append(series.Points, SeriesPoint{Timestamp: p.Timestamp, Value: v})
	}
	return series
}

// EdgeREDFilter selects the series for one call relationship.
//
// It is the edge rollup's counterpart to REDFilter: a database or a broker
// emits no spans of its own, so the only series that exists for it is the one
// measured by its callers.
type EdgeREDFilter struct {
	Range TimeRange
	// Client is the caller. Empty is every caller of Server summed — a
	// database's own series, which is the only one a database has.
	Client         string
	Server         string
	ConnectionType string
	Environment    string
	Step           time.Duration
	// AllowedClients scopes an every-caller series to the callers a scoped
	// reader may see; nil is unscoped.
	AllowedClients []string
}

// ChangePoint is the bucket at which a series changed regime.
//
// Index is into the series the detector was given, so the caller can recover
// the timestamp and the surrounding values without the detector carrying them.
type ChangePoint struct {
	Index     int       `json:"index"`
	Timestamp time.Time `json:"timestamp"`
	// Direction is +1 for a rise and -1 for a fall.
	Direction int     `json:"direction"`
	Before    float64 `json:"before"`
	After     float64 `json:"after"`
	// Magnitude is the shift in standard deviations of the preceding regime.
	Magnitude float64 `json:"magnitude"`
}

// Delta is the size of the shift in the units of the series.
func (c ChangePoint) Delta() float64 { return c.After - c.Before }

// ChangeEventKind values accepted by the change log, matching the CHECK
// constraint on `change_events.kind`.
const (
	ChangeDeploy         = "deploy"
	ChangeRollback       = "rollback"
	ChangeConfig         = "config"
	ChangeFeatureFlag    = "feature_flag"
	ChangeScale          = "scale"
	ChangeInfrastructure = "infrastructure"
	ChangeManual         = "manual"
)

// changeKinds is every kind the schema accepts, so a webhook posting a typo
// gets a 400 that names the alternatives rather than a constraint violation
// from three layers down.
var changeKinds = map[string]bool{
	ChangeDeploy: true, ChangeRollback: true, ChangeConfig: true,
	ChangeFeatureFlag: true, ChangeScale: true, ChangeInfrastructure: true,
	ChangeManual: true,
}

// ValidChangeKind reports whether a kind can be stored.
func ValidChangeKind(kind string) bool { return changeKinds[kind] }

// ChangeKinds lists the accepted kinds in a stable order, for an error message
// and for the console's filter.
func ChangeKinds() []string {
	return []string{
		ChangeDeploy, ChangeRollback, ChangeConfig, ChangeFeatureFlag,
		ChangeScale, ChangeInfrastructure, ChangeManual,
	}
}

// ChangeEvent is one entry of the Change Intelligence log: a deploy, a config
// edit, a flag flip, anything a human or a pipeline did to the system.
type ChangeEvent struct {
	ID              int64             `json:"id"`
	Kind            string            `json:"kind"`
	Service         string            `json:"service"`
	Environment     string            `json:"environment"`
	Version         string            `json:"version,omitempty"`
	PreviousVersion string            `json:"previous_version,omitempty"`
	Title           string            `json:"title,omitempty"`
	Description     string            `json:"description,omitempty"`
	Author          string            `json:"author,omitempty"`
	Source          string            `json:"source,omitempty"`
	CommitSHA       string            `json:"commit_sha,omitempty"`
	Links           map[string]string `json:"links,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	OccurredAt      time.Time         `json:"occurred_at"`
	CreatedAt       time.Time         `json:"created_at,omitempty"`
	// Verdict is how a deploy went, once the deploy watcher has judged it;
	// nil before then and for every other kind of change.
	Verdict *DeployVerdict `json:"verdict,omitempty"`
}

// ChangeSourceTelemetry marks a change Sirius recorded from the telemetry
// itself rather than one a pipeline posted.
const ChangeSourceTelemetry = "telemetry"

// VersionAppearance is a build of a service seen for the first time: its
// first span, which is the evidence, and the build that served most in the
// hour before it, which it replaced ("" when that one sent no version).
type VersionAppearance struct {
	Service         string
	Environment     string
	Version         string
	PreviousVersion string
	FirstSeen       time.Time
	FirstTraceID    string
}

// Label is how a change is named in a sentence: `payment@v2.4.1`, or the title
// when there is no version to name.
func (c ChangeEvent) Label() string {
	switch {
	case c.Version != "" && c.Service != "":
		return c.Service + "@" + c.Version
	case c.Title != "":
		return c.Title
	case c.Service != "":
		return c.Service + " " + c.Kind
	default:
		return c.Kind
	}
}

// ChangeFilter selects entries of the change log.
type ChangeFilter struct {
	Range       TimeRange
	Services    []string
	Environment string
	Kinds       []string
	Limit       int
	// KeepServiceless keeps the changes that name no service — a config push,
	// a feature flag flipped for everyone — alongside those of Services. A
	// page narrowed to one application still has to show what changed for
	// all of them.
	KeepServiceless bool
}

// RCASymptom is what is wrong: one metric of one service, optionally narrowed
// to a single operation.
type RCASymptom struct {
	Service   string     `json:"service"`
	Operation string     `json:"operation,omitempty"`
	Metric    MetricKind `json:"metric"`
}

// RCARequest asks why a symptom happened.
type RCARequest struct {
	Symptom     RCASymptom `json:"symptom"`
	Range       TimeRange  `json:"range"`
	Environment string     `json:"environment,omitempty"`
	// MaxHops bounds how far downstream a candidate may be. Beyond three hops
	// a correlation is more likely to be shared load than causation.
	MaxHops int `json:"max_hops,omitempty"`
	// MaxCauses bounds the ranked list. An operator reads the top few.
	MaxCauses int `json:"max_causes,omitempty"`
	Step      time.Duration
}

// RCAWeights are the scoring weights, served with every result so a score can
// be recomputed by hand from the evidence beside it.
type RCAWeights struct {
	Correlation     float64 `json:"correlation"`
	Contribution    float64 `json:"contribution"`
	LeadTime        float64 `json:"lead_time"`
	ChangeProximity float64 `json:"change_proximity"`
}

// RCAComponents is each weighted term of one candidate's score. They sum to
// the score exactly.
type RCAComponents struct {
	Correlation     float64 `json:"correlation"`
	Contribution    float64 `json:"contribution"`
	LeadTime        float64 `json:"lead_time"`
	ChangeProximity float64 `json:"change_proximity"`
}

// RCAEvidence is every number behind one candidate's score.
type RCAEvidence struct {
	// Correlation is Pearson's r between the candidate and symptom series on
	// aligned buckets. It is reported raw, including when negative: a negative
	// correlation is evidence too, evidence against.
	Correlation float64 `json:"correlation"`
	// Contribution is the candidate's change as a fraction of the symptom's.
	Contribution float64 `json:"contribution"`
	// LeadSeconds is symptom.changepoint - candidate.changepoint. Positive
	// means the candidate moved first, which is the direction causation runs.
	LeadSeconds float64 `json:"lead_seconds"`
	// ChangeProximitySeconds is the gap to the nearest change event, absent
	// when no change was logged near the window.
	ChangeProximitySeconds *float64 `json:"change_proximity_seconds,omitempty"`

	SampleCount int          `json:"sample_count"`
	ChangePoint *ChangePoint `json:"change_point,omitempty"`
	Before      float64      `json:"before"`
	After       float64      `json:"after"`
	Delta       float64      `json:"delta"`

	Components RCAComponents `json:"components"`
}

// Candidate kinds. A service is something that reports spans of its own; a
// call is an edge, and the only way an uninstrumented dependency can be named.
const (
	CauseService = "service"
	CauseCall    = "call"
)

// RCACause is one ranked candidate with its evidence and its sentence.
type RCACause struct {
	Kind      string `json:"kind"`
	Service   string `json:"service"`
	Operation string `json:"operation,omitempty"`
	// Client and Server name the two ends of a call candidate.
	Client string `json:"client,omitempty"`
	Server string `json:"server,omitempty"`
	// Hops is the distance from the symptom service in the graph.
	Hops        int           `json:"hops"`
	Score       float64       `json:"score"`
	Evidence    RCAEvidence   `json:"evidence"`
	Change      *ChangeEvent  `json:"change,omitempty"`
	Summary     string        `json:"summary"`
	Series      []SeriesPoint `json:"series,omitempty"`
	MetricLabel MetricKind    `json:"metric"`
	// SummaryPhrase is Summary for the console to say in the reader's
	// language (see Phrase).
	SummaryPhrase *Phrase `json:"summary_phrase,omitempty"`
}

// Subject is how the candidate is named in a sentence.
func (c RCACause) Subject() string {
	if c.Kind == CauseCall {
		return c.Client + " -> " + c.Server
	}
	if c.Operation != "" {
		return c.Service + " " + c.Operation
	}
	return c.Service
}

// RCAResult is the ranked answer to one question.
// RCAAlgorithm is the version every RCAResult carries.
const RCAAlgorithm = "rca/1"

// RCAInsufficient is an RCAResult's status when the window held too few
// buckets of the symptom: an answer ("not enough yet"), not a missing thing.
const RCAInsufficient = "insufficient"

type RCAResult struct {
	// Status is RCAInsufficient when the window held too little of the
	// symptom to rank anything; empty for an analysis.
	Status string `json:"status,omitempty"`
	// Algorithm names the arithmetic that produced the ranking, so a stored or
	// pasted answer says which rules it was computed by. Bump RCAAlgorithm
	// whenever a weight or a rule in internal/intelligence/rca changes.
	Algorithm   string        `json:"algorithm"`
	Symptom     RCASymptom    `json:"symptom"`
	Range       TimeRange     `json:"range"`
	StepSeconds int           `json:"step_seconds"`
	Environment string        `json:"environment,omitempty"`
	ChangePoint *ChangePoint  `json:"change_point,omitempty"`
	Symptoms    []SeriesPoint `json:"symptom_series,omitempty"`
	Weights     RCAWeights    `json:"weights"`
	Causes      []RCACause    `json:"causes"`
	// Narrative is the one-sentence answer, with the numbers in it. It is
	// generated here rather than in the console so an alert, a webhook and the
	// UI all say the same thing.
	Narrative string `json:"narrative"`
	// NarrativePhrase is Narrative in catalogue form (see Phrase).
	NarrativePhrase *Phrase `json:"narrative_phrase,omitempty"`
	// Notes explain a thin answer: no regime shift found, no downstream
	// neighbours, no change log configured. Silence would look like a bug.
	Notes []string `json:"notes,omitempty"`
	// NotePhrases is Notes in catalogue form, one for one.
	NotePhrases []*Phrase `json:"note_phrases,omitempty"`
}
