package model

import "time"

// This file holds what an investigation returns: the causal graph, the ranked
// candidates, the evidence behind them, the blast radius, and the autopsy.
//
// Every score here ships with its arithmetic. A number an operator cannot
// recompute from the fields beside it is a number they will not act on, and
// the whole point of doing this deterministically is that they can.

// Relationship is the kind of link between two events.
//
// The distinction that matters is caused versus correlated_with. Two series
// that moved together during the same outage are correlated; one of them
// caused the other only when there is also a dependency path and a trace that
// contains both. Blurring the two is how an RCA engine starts confidently
// blaming whatever happens to be noisiest.
type Relationship string

const (
	RelCaused       Relationship = "caused"
	RelPropagatedTo Relationship = "propagated_to"
	RelDependsOn    Relationship = "depends_on"
	RelPreceded     Relationship = "preceded"
	RelCorrelated   Relationship = "correlated_with"
	RelAmplifiedBy  Relationship = "amplified_by"
	RelBlockedBy    Relationship = "blocked_by"
)

// Causal reports whether the relationship asserts causation. Only these
// contribute to a root-cause score; the rest are context.
func (r Relationship) Causal() bool {
	return r == RelCaused || r == RelPropagatedTo || r == RelAmplifiedBy
}

// CausalEdge is one directed link in the incident's causal graph.
type CausalEdge struct {
	// Source and Target are SignalEvent IDs, not service names: the same pair
	// of services can be linked twice in one incident for different reasons,
	// and collapsing them onto the services would lose which.
	Source string       `json:"source_event"`
	Target string       `json:"target_event"`
	Type   Relationship `json:"relationship_type"`

	// TimeDeltaSeconds is target minus source, and is never negative on a
	// causal edge: an effect that precedes its cause is a mis-classification,
	// not a discovery.
	TimeDeltaSeconds float64 `json:"time_delta_seconds"`
	// EvidenceCount is how many independent facts support the edge — a shared
	// trace, a topology path, a correlation, a matching fingerprint.
	EvidenceCount int `json:"evidence_count"`
	// Confidence is 0..1 and is a function of EvidenceCount and the terms
	// below it, not a probability.
	Confidence  float64 `json:"confidence_score"`
	Explanation string  `json:"explanation"`

	// SourceComponent and TargetComponent are the services or dependencies the
	// two events are about, denormalised so a renderer does not have to resolve
	// every event to draw the chain.
	SourceComponent string `json:"source_component,omitempty"`
	TargetComponent string `json:"target_component,omitempty"`
}

// CausalGraph is the events of one incident and the links between them.
type CausalGraph struct {
	Events []SignalEvent `json:"events"`
	Edges  []CausalEdge  `json:"edges"`
	// Chain is the single path from the root cause to the loudest symptom, in
	// order. It is what the incident page draws; the full graph is behind it
	// for anyone who wants to check.
	Chain []string `json:"chain,omitempty"`
	// ChainLabels is Chain resolved to component names, so the common case —
	// drawing "PostgreSQL → order → gateway" — needs no lookups.
	ChainLabels []string `json:"chain_labels,omitempty"`
}

// EvidenceKind names what a piece of evidence is. A closed set, because the
// console renders an icon and a unit per kind.
type EvidenceKind string

const (
	EvidenceFirstAnomaly      EvidenceKind = "first_anomaly"
	EvidenceLatencySpike      EvidenceKind = "latency_spike"
	EvidenceErrorSpike        EvidenceKind = "error_spike"
	EvidenceDependencyFailure EvidenceKind = "dependency_failure"
	// EvidenceTimeout is separate from a dependency failure on purpose: a
	// dependency that refused a connection and one that answered too slowly
	// have different causes and different fixes, and collapsing them loses
	// the distinction at exactly the moment somebody needs it.
	EvidenceTimeout      EvidenceKind = "timeout"
	EvidenceTracePattern EvidenceKind = "trace_pattern"
	EvidenceDeployment   EvidenceKind = "deployment_correlation"
	EvidenceSaturation   EvidenceKind = "resource_saturation"
	EvidenceStackTrace   EvidenceKind = "stack_trace_location"
	EvidenceDatabase     EvidenceKind = "database_anomaly"
	EvidenceQueueLag     EvidenceKind = "queue_lag"
	EvidenceCache        EvidenceKind = "cache_anomaly"
	// EvidenceCodeHotspot is the runtime-to-code join: a source location the
	// failing traffic actually executed, scored from measurements rather than
	// from reading the file.
	EvidenceCodeHotspot EvidenceKind = "code_hotspot"
	// EvidenceCompeting is evidence *against*: another component with an
	// equally good story. It is carried rather than suppressed, because an
	// incident with two plausible causes is a fact an operator needs.
	EvidenceCompeting EvidenceKind = "competing_evidence"
)

// Evidence is one checkable fact behind a conclusion.
type Evidence struct {
	Kind   EvidenceKind `json:"kind"`
	Source string       `json:"source"`
	// Timestamp is when the fact was true. Zero for a fact with no moment —
	// "91% of failing traces touch this database" is about a window.
	Timestamp time.Time `json:"timestamp,omitempty"`

	Metric   string  `json:"metric,omitempty"`
	Expected float64 `json:"expected_value,omitempty"`
	Actual   float64 `json:"actual_value,omitempty"`
	Unit     string  `json:"unit,omitempty"`

	Severity AnomalySeverity `json:"severity,omitempty"`
	// Relation is how this fact bears on the conclusion: "supports" or
	// "contradicts". Contradicting evidence is shown, not filtered.
	Relation string `json:"relation"`
	// Summary is the fact as one sentence with its numbers in it, so it can be
	// pasted into a postmortem unedited.
	Summary string `json:"summary"`
	// EventID links back to the event it came from, when it came from one.
	EventID string `json:"event_id,omitempty"`
}

// Supporting and contradicting, the two values of Evidence.Relation.
const (
	RelationSupports    = "supports"
	RelationContradicts = "contradicts"
)

// ScoreTerm is one weighted component of a root-cause score.
//
// Weight is what the term could contribute and Earned is what it did, so a
// reader can see both "this counted for 30" and "this could have counted for
// 30 and counted for nothing".
type ScoreTerm struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
	Earned float64 `json:"earned"`
	// Evaluable is false when the term could not be judged at all — no change
	// log configured, no resource metrics stored. Those terms are removed from
	// the denominator rather than counted as zero, so an instance missing one
	// input does not score every candidate lower than it deserves.
	Evaluable bool `json:"evaluable"`
	// Why is the sentence rendered under "WHY THIS WAS SELECTED".
	Why string `json:"why,omitempty"`
}

// RootCauseCandidate is one component the evidence points at.
type RootCauseCandidate struct {
	Component string `json:"component"`
	// Kind is service, dependency or infrastructure — the same vocabulary the
	// topology uses, so a candidate can be highlighted on the map without
	// translation.
	Kind        string `json:"kind"`
	Service     string `json:"service,omitempty"`
	Environment string `json:"environment,omitempty"`

	// Score is 0..100 and is an evidence score, never a probability. The API
	// carries the word in the field beside it so a renderer cannot invent a
	// percent sign.
	Score      float64 `json:"score"`
	ScoreLabel string  `json:"score_label"`

	Terms    []ScoreTerm `json:"terms"`
	Evidence []Evidence  `json:"evidence"`
	// FirstEventID is the earliest event attributed to this component, which
	// is what makes it a candidate at all.
	FirstEventID string    `json:"first_event_id,omitempty"`
	FirstSeen    time.Time `json:"first_seen,omitempty"`
	// Change is the deploy or config edit nearest this component's first
	// event, when one is close enough to be relevant.
	Change *ChangeEvent `json:"change,omitempty"`
	// Summary is the one-sentence verdict.
	Summary string `json:"summary"`
}

// BlastRadius is everything one incident is touching.
//
// The counts are the point: an operator triages on "eight services" long
// before they read which eight, and a list without a count cannot be triaged
// at all.
type BlastRadius struct {
	Services     []string `json:"services"`
	Endpoints    []string `json:"endpoints"`
	Dependencies []string `json:"dependencies"`

	ServiceCount    int    `json:"service_count"`
	EndpointCount   int    `json:"endpoint_count"`
	TraceCount      uint64 `json:"trace_count"`
	RequestCount    uint64 `json:"request_count"`
	ErrorCount      uint64 `json:"error_count"`
	TimeoutCount    uint64 `json:"timeout_count"`
	AffectedUsers   uint64 `json:"affected_users,omitempty"`
	InfrastructureN int    `json:"infrastructure_count,omitempty"`

	// LatencyImpactNS is how much slower the affected endpoints became, in
	// nanoseconds of p95, summed over the affected services. Nanoseconds like
	// everything else here.
	LatencyImpactNS int64 `json:"latency_impact_ns,omitempty"`
	// Summary is the sentence: "8 services, 34 endpoints, 9,823 errors".
	Summary string `json:"summary"`
}

// SeverityBreakdown is one factor of an incident's computed severity.
type SeverityBreakdown struct {
	Factor string  `json:"factor"`
	Weight float64 `json:"weight"`
	Value  float64 `json:"value"`
	Earned float64 `json:"earned"`
	Why    string  `json:"why,omitempty"`
}

// IncidentSeverity is the computed grade and the arithmetic behind it.
type IncidentSeverity struct {
	Level AnomalySeverity `json:"level"`
	Score float64         `json:"score"`
	// Factors sum to Score. They are served so an operator arguing with a
	// severity can see which factor they disagree with.
	Factors []SeverityBreakdown `json:"factors"`
	Summary string              `json:"summary"`
}

// HealthFactor is one weighted input to a service's health score.
type HealthFactor struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
	// Value is the factor's own 0..1 health, before weighting.
	Value  float64 `json:"value"`
	Earned float64 `json:"earned"`
	Detail string  `json:"detail,omitempty"`
}

// HealthScore is a service's health out of 100, with its breakdown.
type HealthScore struct {
	Service string          `json:"service"`
	Score   float64         `json:"score"`
	Level   AnomalySeverity `json:"level"`
	Factors []HealthFactor  `json:"factors"`
	Summary string          `json:"summary"`
}

// DNAMeasure is one dimension of a service's normal behaviour and where it
// currently sits.
type DNAMeasure struct {
	Name     string  `json:"name"`
	Unit     string  `json:"unit"`
	Baseline float64 `json:"baseline"`
	Current  float64 `json:"current"`
	// LowBand and HighBand are the range considered normal, computed from the
	// reference window's own spread rather than from a fixed percentage: a
	// service whose latency is naturally noisy should not be reported as
	// changed every afternoon.
	LowBand  float64 `json:"low_band"`
	HighBand float64 `json:"high_band"`
	Changed  bool    `json:"changed"`
	// ChangeRatio is current/baseline, reported because it is the number
	// people quote, and zero when the baseline is zero.
	ChangeRatio float64 `json:"change_ratio,omitempty"`
}

// ServiceDNA is a service's baseline profile against its current behaviour.
type ServiceDNA struct {
	Service     string       `json:"service"`
	Environment string       `json:"environment,omitempty"`
	Reference   TimeRange    `json:"reference_range"`
	Current     TimeRange    `json:"current_range"`
	Measures    []DNAMeasure `json:"measures"`
	// Changed is true when any measure left its band. It is computed here so
	// the console's headline and the API's answer cannot disagree.
	Changed bool   `json:"changed"`
	Summary string `json:"summary"`
}

// Prediction is a linear trend extrapolated to a ceiling.
//
// It is a least-squares fit and nothing more. There is no model, nothing is
// trained, and the fit quality is served so a prediction from a straight line
// through noise can be recognised as one.
type Prediction struct {
	Subject string  `json:"subject"`
	Service string  `json:"service,omitempty"`
	Metric  string  `json:"metric"`
	Current float64 `json:"current"`
	Ceiling float64 `json:"ceiling"`
	// SlopePerSecond is the fitted rate of change in the metric's own unit.
	SlopePerSecond float64 `json:"slope_per_second"`
	// RSquared is the fit quality, 0..1. Below the engine's floor no
	// prediction is emitted at all.
	RSquared float64 `json:"r_squared"`
	// SecondsToCeiling and ReachesAt are absent when the trend does not reach
	// the ceiling.
	SecondsToCeiling float64         `json:"seconds_to_ceiling,omitempty"`
	ReachesAt        *time.Time      `json:"reaches_at,omitempty"`
	Severity         AnomalySeverity `json:"severity"`
	Summary          string          `json:"summary"`
}

// ImpactNode is one service a simulated failure would reach.
type ImpactNode struct {
	Service string `json:"service"`
	// Hops is 1 for a direct caller of the failed component.
	Hops      int      `json:"hops"`
	Endpoints []string `json:"endpoints,omitempty"`
	// CallsPerSec is what the edge into this node was carrying, which is how
	// "directly affected" is ranked against "also affected".
	CallsPerSec float64 `json:"calls_per_sec,omitempty"`
}

// Simulation is the answer to "what if this fails".
//
// Dry run only: nothing is killed, nothing is throttled, and the traversal is
// over the topology that telemetry observed.
type Simulation struct {
	Target string `json:"target"`
	// Mode is the scenario name — fail, slow, drop_traffic. Only the graph
	// consequences differ; none of them touches a real service.
	Mode string `json:"mode"`
	// DryRun is always true in this build. It is a field rather than an
	// assumption so that a future adapter cannot be added without a caller
	// noticing the flag flip.
	DryRun bool `json:"dry_run"`

	DirectlyAffected   []ImpactNode    `json:"directly_affected"`
	IndirectlyAffected []ImpactNode    `json:"indirectly_affected"`
	AffectedEndpoints  int             `json:"affected_endpoints"`
	Risk               AnomalySeverity `json:"risk"`
	Summary            string          `json:"summary"`
	// Notes explain a thin answer, exactly as RCA's do: an unknown service, a
	// window with no traffic.
	Notes []string `json:"notes,omitempty"`
}

// Explanation is the deterministic answer to "why is this red".
type Explanation struct {
	Subject string `json:"subject"`
	// Reasons are the ordered sentences, each with its numbers in it.
	Reasons []string `json:"reasons"`
	// Candidate is the leading root-cause candidate when there is one.
	Candidate *RootCauseCandidate `json:"candidate,omitempty"`
	Evidence  []Evidence          `json:"evidence,omitempty"`
	Summary   string              `json:"summary"`
}

// SimilarIncident is a past incident that looks like this one, and the
// features that made it look that way.
type SimilarIncident struct {
	IncidentID int64  `json:"incident_id"`
	Title      string `json:"title"`
	// Similarity is 0..100 over a hand-written feature vector. There is no
	// embedding and no learned distance: the features are listed in Matched so
	// a reader can see exactly what "93" was counting.
	Similarity float64    `json:"similarity"`
	Matched    []string   `json:"matched_features"`
	RootCause  string     `json:"root_cause,omitempty"`
	Resolution string     `json:"resolution,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}
