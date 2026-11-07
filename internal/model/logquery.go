package model

import "time"

// LogFilter selects log lines.
//
// Every field narrows; an empty one is "any". The zero filter over a range is
// therefore "everything in this window", which is what the stream view opens
// with and what the volume histogram is drawn from.
type LogFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	// MinSeverity keeps records at this OTLP number or above. Zero is any,
	// which is why SeverityUnspecified being zero matters: "no filter" and
	// "only unspecified" would otherwise be the same request.
	MinSeverity Severity
	// Search is matched as a case-insensitive substring of the body. The
	// token bloom filter on body prunes granules first, so this is a scan of
	// what survives rather than of the window.
	Search string
	// TraceID limits the stream to one trace. This is the correlation the log
	// pillar exists for: from a slow span to what the process said inside it.
	TraceID TraceID
	// SpanID narrows further, to the lines emitted inside one span.
	SpanID SpanID
	// PatternHash limits the stream to one pattern, which is how the pattern
	// list drills into its own rows.
	PatternHash uint64
	// Attributes are exact matches on log attributes.
	Attributes map[string]string
	// ExcludeAttributes drops lines carrying any of these values.
	ExcludeAttributes map[string]string
	// Terms must all be in the body and Excludes none of it, case-insensitive:
	// the words and phrases of a typed search (LogSearch).
	Terms    []string
	Excludes []string

	Limit int
	// Before pages backwards through the stream: only lines strictly older
	// than this. A timestamp cursor rather than an offset, because an offset
	// over a table that is still being written to skips or repeats lines.
	Before time.Time
	// Since pages forward, which is what live tail does between polls.
	Since time.Time

	// AllowedServices restricts the result. Nil is unrestricted; see
	// ServiceFilter for why empty is not.
	AllowedServices []string
}

// LogLine is one row of the stream view.
type LogLine struct {
	Timestamp time.Time `json:"timestamp"`
	// Observed is only rendered when it disagrees with Timestamp, which is the
	// signal that an emitter's clock is wrong.
	Observed time.Time `json:"observed"`

	TraceID string `json:"trace_id"`
	SpanID  string `json:"span_id"`

	Severity     uint8  `json:"severity"`
	Level        string `json:"level"`
	SeverityText string `json:"severity_text"`

	Service     string `json:"service"`
	Environment string `json:"environment"`
	Scope       string `json:"scope"`

	Body string `json:"body"`
	// PatternHash is a string in JSON: it is a 64-bit value, and JavaScript
	// numbers lose the low bits above 2^53, which would make two patterns look
	// like one in the console.
	PatternHash string            `json:"pattern_hash"`
	Attributes  map[string]string `json:"attributes"`
}

// LogPattern is one shape a million lines collapse into.
type LogPattern struct {
	Hash     string `json:"hash"`
	Template string `json:"template"`
	// Sample is one real line of this shape, so the list can show the template
	// filled in without a second query.
	Sample      string    `json:"sample"`
	Service     string    `json:"service"`
	Environment string    `json:"environment"`
	Count       uint64    `json:"count"`
	Errors      uint64    `json:"errors"`
	Level       string    `json:"level"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
}

// LogPatternFilter selects rows of the pattern rollup.
type LogPatternFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	Limit       int
	// MinSeverity keeps patterns whose worst line is at this level or above.
	MinSeverity Severity
	// Lookback, when set, keeps only patterns that are new: seen in the range
	// and not once in this long before it. A line that has never been written
	// before is the strongest sign in a log that something changed.
	Lookback time.Duration

	AllowedServices []string
}

// LogPatternSpikeFilter selects known lines written far more often than usual.
type LogPatternSpikeFilter struct {
	Range       TimeRange
	Environment string
	MinSeverity Severity
	// Lookback is how far before the range the usual rate is read from.
	Lookback time.Duration
	// MinRatio is how many times the usual per-minute rate counts as a spike.
	MinRatio float64
	// MinLines keeps a line written a handful of times out of it.
	MinLines int
	Limit    int

	AllowedServices []string
}

// LogPatternSpike is a known line and how far above its usual rate it is.
type LogPatternSpike struct {
	LogPattern
	// Before is how many times it was written in the lookback.
	Before uint64 `json:"before"`
	// Ratio is its rate in the range over its rate in the lookback.
	Ratio float64 `json:"ratio"`
}

// LogVolumePoint is one bucket of the histogram over the stream.
//
// Counts are split by band rather than totalled: the shape of an error spike
// against a flat info line is the whole reason the histogram is above the
// stream, and a single series would hide it.
type LogVolumePoint struct {
	Timestamp time.Time `json:"timestamp"`
	Total     uint64    `json:"total"`
	Errors    uint64    `json:"errors"`
	Warnings  uint64    `json:"warnings"`
}

// LogVolume is the histogram plus the step it was bucketed at.
type LogVolume struct {
	Range       TimeRange        `json:"range"`
	StepSeconds int              `json:"step_seconds"`
	Points      []LogVolumePoint `json:"points"`
}
