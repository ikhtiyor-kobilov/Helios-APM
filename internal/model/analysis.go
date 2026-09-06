package model

import "time"

// HeatmapFilter selects the spans a latency distribution is drawn from.
type HeatmapFilter struct {
	Range       TimeRange
	Service     string
	Operation   string
	Environment string
	// OnlyErrors narrows to failed spans, which turns the heatmap into "where
	// do the failures sit in the distribution" — usually either very fast
	// (rejected at the door) or at the timeout.
	OnlyErrors bool
	// Step is the width of a time column. Zero picks one from the range so a
	// heatmap always has a workable number of columns.
	Step time.Duration
	// Exemplars is how many trace IDs each cell carries.
	Exemplars int

	AllowedServices []string
}

// Exemplar is one trace behind a cell.
type Exemplar struct {
	TraceID    string `json:"trace_id"`
	DurationNS int64  `json:"duration_ns"`
	Error      bool   `json:"error"`
}

// HeatmapCell is one (time column, duration band) and what fell into it.
type HeatmapCell struct {
	TS time.Time `json:"ts"`
	// Bucket is the logarithmic band index; LowNS and HighNS are its edges,
	// resolved server-side so the console never has to know the bucket
	// formula.
	Bucket int   `json:"bucket"`
	LowNS  int64 `json:"low_ns"`
	HighNS int64 `json:"high_ns"`

	Count     uint64     `json:"count"`
	Errors    uint64     `json:"errors"`
	Exemplars []Exemplar `json:"exemplars"`
}

// Heatmap is the distribution over time.
type Heatmap struct {
	StepSeconds int           `json:"step_seconds"`
	Cells       []HeatmapCell `json:"cells"`
	// MaxCount is the busiest cell. The colour scale is built from it, and
	// computing it here means the console cannot disagree with the legend.
	MaxCount uint64 `json:"max_count"`
	Total    uint64 `json:"total"`
}

// SpanPopulation describes one side of an attribute diff: a set of spans
// picked by the usual narrowing plus a duration band.
type SpanPopulation struct {
	Range       TimeRange
	Service     string
	Operation   string
	Environment string
	// MinDurationNS and MaxDurationNS are the band. Zero means unbounded on
	// that side, which is how "everything slower than 2s" and "everything
	// faster than 200ms" are both expressed.
	MinDurationNS int64
	MaxDurationNS int64
	OnlyErrors    bool
}

// AttributeDiffFilter compares two populations.
type AttributeDiffFilter struct {
	Selection SpanPopulation
	Baseline  SpanPopulation
	// TopValues caps how many values of one key are considered, so a URL with
	// a million distinct values cannot crowd out every other key.
	TopValues int
	// Limit caps the returned rows.
	Limit int

	AllowedServices []string
}

// AttributeDiff is one attribute value and how much more common it is in the
// selection than in the baseline.
type AttributeDiff struct {
	Key   string `json:"key"`
	Value string `json:"value"`

	SelectionCount uint64  `json:"selection_count"`
	SelectionShare float64 `json:"selection_share"`
	BaselineCount  uint64  `json:"baseline_count"`
	BaselineShare  float64 `json:"baseline_share"`

	// Lift is the ratio of the two shares. It is reported because it is what
	// people expect to see, and ranked on only through Score, which discounts
	// the rare values whose lift is enormous and meaningless.
	Lift  float64 `json:"lift"`
	Score float64 `json:"score"`
	// Summary is the row as a sentence, so it can be pasted into an incident
	// timeline without the reader having to interpret four numbers.
	Summary string `json:"summary"`
}

// AttributeDiffResult is the ranked comparison.
type AttributeDiffResult struct {
	SelectionTotal uint64          `json:"selection_total"`
	BaselineTotal  uint64          `json:"baseline_total"`
	Attributes     []AttributeDiff `json:"attributes"`
}
