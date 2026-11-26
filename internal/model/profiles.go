package model

import "time"

// ProfileSample is one row of helios.profiles: one pprof sample's value for
// one of its sample types, with the whole stack, root first.
//
// A frame is the function and, when the profile knows it, its place:
// "pkg.(*T).Method\tserver.go:42". The tab keeps the two apart for a function
// name that has spaces in it (C++).
type ProfileSample struct {
	Timestamp   time.Time
	Service     string
	Version     string
	Environment string
	ProfileType string
	SampleType  string
	SampleUnit  string
	Stack       []string
	Value       int64
	Labels      map[string]string
}

// ProfileFilter picks one service's profiles of one kind in a window. An empty
// ProfileType or SampleType is the most collected one.
type ProfileFilter struct {
	Range       TimeRange
	Service     string
	Environment string
	ProfileType string
	SampleType  string
	Limit       int
}

// ProfileKind is one profile and sample type a service sent in the window.
type ProfileKind struct {
	ProfileType string `json:"profile_type"`
	SampleType  string `json:"sample_type"`
	Unit        string `json:"unit"`
	Samples     uint64 `json:"samples"`
	Profiles    uint64 `json:"profiles"`
}

// ProfileFunction is a function's share of the profile: Self where it was the
// leaf (the code that ran), Total where it was anywhere on the stack.
type ProfileFunction struct {
	Function string `json:"function"`
	Self     int64  `json:"self"`
	Total    int64  `json:"total"`
}

// ProfileLine is one source line's own value: the leaf frames grouped by
// function and place, so a hot function says which of its lines is hot.
type ProfileLine struct {
	Function string `json:"function"`
	Location string `json:"location"`
	Self     int64  `json:"self"`
}

// ProfileTop is what one service's profiles of one kind add up to.
type ProfileTop struct {
	Range       TimeRange         `json:"range"`
	Kinds       []ProfileKind     `json:"kinds"`
	ProfileType string            `json:"profile_type,omitempty"`
	SampleType  string            `json:"sample_type,omitempty"`
	Unit        string            `json:"unit,omitempty"`
	Total       int64             `json:"total"`
	Functions   []ProfileFunction `json:"functions"`
	Lines       []ProfileLine     `json:"lines"`
}
