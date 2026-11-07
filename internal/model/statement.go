package model

import "time"

// StatementFilter selects the database statements an investigation compares.
//
// Range is the incident; Baseline is the stretch before it that says what the
// same statement normally costs. They are two ranges rather than one and a
// multiple because the engine already decides how much history a detector
// gets, and the statements are judged against the same history.
type StatementFilter struct {
	Range       TimeRange
	Baseline    TimeRange
	Environment string
	Services    []string
	// SlowFactor is how many times its baseline p95 a call has to take to
	// count as the first slow one. The store needs it to find that call; the
	// verdict itself is made in causal.
	SlowFactor float64
	Limit      int

	AllowedServices []string
}

// StatementShift is one statement, from one service to one database, in the
// window and in the baseline before it.
//
// The statement is its shape — literals collapsed — so a thousand lookups by
// a thousand ids are one row. Every figure is raw: the judgement of whether it
// moved is made over these values in causal, where it can be tested without a
// database.
type StatementShift struct {
	Service    string `json:"service"`
	Dependency string `json:"dependency"`
	DBSystem   string `json:"db_system,omitempty"`
	Statement  string `json:"statement"`

	Calls  uint64 `json:"calls"`
	Errors uint64 `json:"errors"`
	// Traces is how many distinct traces made the call, which is what turns a
	// call count into calls per request.
	Traces uint64 `json:"traces"`
	P95NS  uint64 `json:"p95_ns"`

	BaselineCalls  uint64 `json:"baseline_calls"`
	BaselineErrors uint64 `json:"baseline_errors"`
	BaselineTraces uint64 `json:"baseline_traces"`
	BaselineP95NS  uint64 `json:"baseline_p95_ns"`

	// FirstAt is the first call in the window; FirstSlowAt the first one that
	// took SlowFactor times the baseline p95, zero when none did or there was
	// no baseline to compare against.
	FirstAt     time.Time `json:"first_at"`
	FirstSlowAt time.Time `json:"first_slow_at,omitempty"`
	SampleTrace string    `json:"sample_trace,omitempty"`

	// Slow, VerySlow and Stalled count the window's calls by the transaction
	// grades — 3×, 5× and 10× the statement's own baseline median — failures
	// excluded. All zero when there was no baseline to grade against.
	Slow     uint64 `json:"slow"`
	VerySlow uint64 `json:"very_slow"`
	Stalled  uint64 `json:"stalled"`
}

// StatementVerdict is what changed about a statement, when anything did.
type StatementVerdict string

const (
	// StatementSlower: its p95 rose several times over its own baseline.
	StatementSlower StatementVerdict = "slower"
	// StatementAmplified: it is made many more times per request than before,
	// which is how an N+1 arrives — each call as fast as ever, and far too
	// many of them.
	StatementAmplified StatementVerdict = "amplified"
	// StatementRepeated: it is made so many times per request that the count is
	// the cost, whether or not it always was. Against a baseline an N+1 that was
	// always there has not changed, and without one nothing can be said to have
	// changed, so a rule that only reads the change never sees either.
	StatementRepeated StatementVerdict = "repeated"
	// StatementFailing: its error rate rose.
	StatementFailing StatementVerdict = "failing"
	// StatementNew: it was not made at all in the baseline.
	StatementNew StatementVerdict = "new"
)

// StatementFinding is a statement that moved, and by how much.
type StatementFinding struct {
	StatementShift
	Verdicts []StatementVerdict `json:"verdicts"`
	// LatencyRatio is p95 over baseline p95; CallsRatio is calls per trace
	// over the baseline's. Zero where there was no baseline to divide by.
	LatencyRatio  float64 `json:"latency_ratio,omitempty"`
	CallsRatio    float64 `json:"calls_ratio,omitempty"`
	ErrorRate     float64 `json:"error_rate"`
	Summary       string  `json:"summary"`
	SummaryPhrase *Phrase `json:"summary_phrase,omitempty"`
}

// Has reports whether v is among the finding's verdicts.
func (f StatementFinding) Has(v StatementVerdict) bool {
	for _, got := range f.Verdicts {
		if got == v {
			return true
		}
	}
	return false
}
