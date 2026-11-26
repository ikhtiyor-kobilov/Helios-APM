// Package profiles turns a pprof file into helios.profiles rows.
//
// Profiles come in as pprof, not OTLP: OTLP profiles are still a development
// signal, and every runtime that profiles (Go's net/http/pprof, py-spy,
// async-profiler, pprof-rs, Pyroscope's exporters) can write pprof today.
package profiles

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/pprof/profile"

	"github.com/helios-io/helios/internal/model"
)

// Types are the profile types the endpoint takes. The caller names it: pprof
// records what was measured, not why it was collected.
var Types = []string{"cpu", "heap", "allocs", "goroutine", "block", "mutex", "wall"}

// Meta is what the request says about the profile.
type Meta struct {
	Service     string
	Environment string
	Version     string
	Type        string
}

// Validate says what is wrong with meta, if anything.
func (m Meta) Validate() error {
	if strings.TrimSpace(m.Service) == "" {
		return errors.New("service is required")
	}
	if !slices.Contains(Types, m.Type) {
		return fmt.Errorf("type %q is not one of %s", m.Type, strings.Join(Types, ", "))
	}
	return nil
}

// Parse reads one pprof file, compressed or not, into one row per sample and
// sample type. A zero value is dropped: it adds nothing to any sum. The time
// is the profile's own, or now when it has none.
func Parse(body []byte, meta Meta, now time.Time) ([]model.ProfileSample, error) {
	if err := meta.Validate(); err != nil {
		return nil, err
	}
	p, err := profile.ParseData(body)
	if err != nil {
		return nil, fmt.Errorf("not a pprof profile: %w", err)
	}
	at := now.UTC()
	if p.TimeNanos > 0 {
		at = time.Unix(0, p.TimeNanos).UTC()
	}

	var rows []model.ProfileSample
	for _, s := range p.Sample {
		stack := Stack(s)
		labels := sampleLabels(s)
		for i, st := range p.SampleType {
			if i >= len(s.Value) || s.Value[i] == 0 {
				continue
			}
			rows = append(rows, model.ProfileSample{
				Timestamp: at, Service: meta.Service, Version: meta.Version, Environment: meta.Environment,
				ProfileType: meta.Type, SampleType: st.Type, SampleUnit: st.Unit,
				Stack: stack, Value: s.Value[i], Labels: labels,
			})
		}
	}
	return rows, nil
}

// Stack is a sample's frames root first. pprof lists locations leaf first, and
// a location's lines innermost first: an inlined call is its own frame.
func Stack(s *profile.Sample) []string {
	var leafFirst []string
	for _, loc := range s.Location {
		if len(loc.Line) == 0 {
			leafFirst = append(leafFirst, fmt.Sprintf("0x%x", loc.Address))
			continue
		}
		for _, line := range loc.Line {
			leafFirst = append(leafFirst, Frame(line))
		}
	}
	slices.Reverse(leafFirst)
	return leafFirst
}

// Frame is a line's function and, when known, its file and line.
func Frame(line profile.Line) string {
	name := "?"
	file := ""
	if line.Function != nil {
		if line.Function.Name != "" {
			name = line.Function.Name
		}
		file = line.Function.Filename
	}
	if file == "" {
		return name
	}
	if line.Line > 0 {
		return name + "\t" + file + ":" + strconv.FormatInt(line.Line, 10)
	}
	return name + "\t" + file
}

func sampleLabels(s *profile.Sample) map[string]string {
	if len(s.Label) == 0 && len(s.NumLabel) == 0 {
		return nil
	}
	out := make(map[string]string, len(s.Label)+len(s.NumLabel))
	for k, v := range s.Label {
		out[k] = strings.Join(v, ",")
	}
	for k, v := range s.NumLabel {
		parts := make([]string, len(v))
		for i, n := range v {
			parts[i] = strconv.FormatInt(n, 10)
		}
		out[k] = strings.Join(parts, ",")
	}
	return out
}
