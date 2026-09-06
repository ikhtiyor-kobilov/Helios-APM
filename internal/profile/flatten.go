package profile

import (
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Meta is what the payload cannot say about itself. pprof records what was
// measured, never who measured it: the service, the environment and the
// profiler's intent come from the endpoint the file was posted to.
type Meta struct {
	Service     string
	Version     string
	Environment string
	Type        string
	// Received is the fallback timestamp for a snapshot profile — heap and
	// goroutine files carry no time of their own.
	Received time.Time
}

// Flatten turns a decoded profile into storable rows: one per (sample, sample
// type) that actually carries weight.
//
// Zeros are dropped. A heap profile emits four measurements for every sample
// and most samples are non-zero in one of them, so writing the zeros would
// multiply the table for rows that change no sum and no picture.
func Flatten(p *Profile, meta Meta) []model.ProfileSample {
	if p == nil || len(p.SampleTypes) == 0 {
		return nil
	}

	ts := p.Time
	if ts.IsZero() {
		ts = meta.Received
	}
	ts = ts.UTC()

	out := make([]model.ProfileSample, 0, len(p.Samples))
	for _, s := range p.Samples {
		// A stack-less sample has nothing to attribute; a short one would
		// attribute the wrong measurement to whichever type came first.
		if len(s.Stack) == 0 || len(s.Values) != len(p.SampleTypes) {
			continue
		}

		for i, vt := range p.SampleTypes {
			if s.Values[i] == 0 {
				continue
			}
			out = append(out, model.ProfileSample{
				Timestamp:      ts,
				ServiceName:    meta.Service,
				ServiceVersion: meta.Version,
				DeploymentEnv:  meta.Environment,
				ProfileType:    meta.Type,
				SampleType:     vt.Type,
				SampleUnit:     vt.Unit,
				Stack:          s.Stack,
				Value:          s.Values[i],
				Labels:         s.Labels,
			})
		}
	}
	return out
}
