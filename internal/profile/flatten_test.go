package profile

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestFlattenExpandsOneRowPerSampleType(t *testing.T) {
	p := &Profile{
		SampleTypes: []ValueType{{Type: "alloc_objects", Unit: "count"}, {Type: "alloc_space", Unit: "bytes"}},
		Time:        time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC),
		Samples: []Sample{
			{Stack: []string{"main.run", "main.parse"}, Values: []int64{3, 4096}, Labels: map[string]string{"tenant": "acme"}},
		},
	}

	got := Flatten(p, Meta{Service: "checkout", Version: "1.4.0", Environment: "prod", Type: "heap"})
	if len(got) != 2 {
		t.Fatalf("rows = %d, want one per sample type", len(got))
	}

	want := model.ProfileSample{
		Timestamp:      p.Time,
		ServiceName:    "checkout",
		ServiceVersion: "1.4.0",
		DeploymentEnv:  "prod",
		ProfileType:    "heap",
		SampleType:     "alloc_objects",
		SampleUnit:     "count",
		Stack:          []string{"main.run", "main.parse"},
		Value:          3,
		Labels:         map[string]string{"tenant": "acme"},
	}
	if got[0].SampleType != want.SampleType || got[0].SampleUnit != want.SampleUnit || got[0].Value != want.Value {
		t.Errorf("first row = %+v, want %+v", got[0], want)
	}
	if got[1].SampleType != "alloc_space" || got[1].Value != 4096 {
		t.Errorf("second row = %+v", got[1])
	}
	if !got[0].Timestamp.Equal(p.Time) {
		t.Errorf("timestamp = %s, want the profile's own %s", got[0].Timestamp, p.Time)
	}
	if got[0].Labels["tenant"] != "acme" {
		t.Errorf("labels lost: %v", got[0].Labels)
	}
}

// A heap profile carries a zero for most (sample, type) pairs; writing them
// would multiply the table for rows that change no sum.
func TestFlattenDropsZeroValuesAndEmptyStacks(t *testing.T) {
	p := &Profile{
		SampleTypes: []ValueType{{Type: "inuse_objects", Unit: "count"}},
		Samples: []Sample{
			{Stack: []string{"main.run"}, Values: []int64{0}},
			{Stack: nil, Values: []int64{5}},
			{Stack: []string{"main.run"}, Values: []int64{9}},
		},
	}

	got := Flatten(p, Meta{Service: "checkout", Type: "heap"})
	if len(got) != 1 || got[0].Value != 9 {
		t.Fatalf("rows = %+v, want only the one that carries weight", got)
	}
}

// A snapshot profile — heap, goroutine — has no time of its own, and a row
// with a zero timestamp lands in ClickHouse's epoch partition where nothing
// will ever query it.
func TestFlattenFallsBackToTheReceiveTime(t *testing.T) {
	received := time.Date(2026, 9, 6, 11, 30, 0, 0, time.UTC)
	p := &Profile{
		SampleTypes: []ValueType{{Type: "goroutine", Unit: "count"}},
		Samples:     []Sample{{Stack: []string{"main.run"}, Values: []int64{1}}},
	}

	got := Flatten(p, Meta{Service: "checkout", Type: "goroutine", Received: received})
	if !got[0].Timestamp.Equal(received) {
		t.Fatalf("timestamp = %s, want the receive time %s", got[0].Timestamp, received)
	}
}

// A sample carrying fewer values than the profile declares types is skipped
// rather than mis-attributed to whichever type came first.
func TestFlattenSkipsShortSamples(t *testing.T) {
	p := &Profile{
		SampleTypes: []ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		Samples:     []Sample{{Stack: []string{"main.run"}, Values: []int64{4}}},
	}
	if got := Flatten(p, Meta{Service: "checkout", Type: "cpu"}); len(got) != 0 {
		t.Fatalf("rows = %+v, want none", got)
	}
}
