package model

import "time"

// ProfileSample is one stack of one profile, as stored.
//
// A profile arrives as a tree of samples; it is flattened into one row per
// (sample, sample type) before it reaches storage. Storing the tree would be
// smaller and would make every question that spans two profiles — merge two
// instances, compare two windows, sum a service — application code instead of
// a GROUP BY.
type ProfileSample struct {
	Timestamp time.Time

	ServiceName    string
	ServiceVersion string
	DeploymentEnv  string

	// ProfileType is what was collected: "cpu", "heap", "goroutine",
	// "allocs", "block", "mutex". It is the caller's word, not something read
	// out of the payload, because pprof does not carry it reliably and the
	// endpoint is what knows why the file was sent.
	ProfileType string
	// SampleType and SampleUnit are pprof's own: one profile carries several
	// ("alloc_objects"/"count" and "alloc_space"/"bytes" in the same heap
	// file), and mixing them in one sum is meaningless.
	SampleType string
	SampleUnit string

	// Stack is root first, leaf last.
	Stack  []string
	Value  int64
	Labels map[string]string
}

// ProfileFilter selects the rows a flamegraph is built from.
type ProfileFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	ProfileType string
	// SampleType picks one of the profile's measurements. Empty means the
	// first one the data has, which is what a console opening a service for
	// the first time can ask for without knowing anything about it.
	SampleType string
	// Limit caps the distinct stacks returned, ranked by value. The tail of a
	// profile is thousands of stacks worth a fraction of a percent each, and
	// sending them costs more than they explain.
	Limit int

	AllowedServices []string
}

// FlameRow is one distinct stack and what it accounts for.
type FlameRow struct {
	Stack []string `json:"stack"`
	Value int64    `json:"value"`
}

// Flamegraph is the response the console draws.
type Flamegraph struct {
	Service     string `json:"service"`
	ProfileType string `json:"profile_type"`
	SampleType  string `json:"sample_type"`
	Unit        string `json:"unit"`
	// Total is the sum over every matching row, including stacks cut by the
	// limit: a percentage against a truncated total would quietly inflate
	// every frame in the picture.
	Total     int64      `json:"total"`
	Shown     int64      `json:"shown"`
	Truncated bool       `json:"truncated"`
	Rows      []FlameRow `json:"rows"`
}

// ProfileTypeSummary is one (service, profile type, sample type) the instance
// has actually received, so the console never offers a picker entry that would
// return nothing.
type ProfileTypeSummary struct {
	Service     string    `json:"service"`
	Environment string    `json:"environment"`
	ProfileType string    `json:"profile_type"`
	SampleType  string    `json:"sample_type"`
	Unit        string    `json:"unit"`
	Samples     uint64    `json:"samples"`
	LastSeen    time.Time `json:"last_seen"`
}
