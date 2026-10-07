package profile

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"runtime/pprof"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Writer is where the self-profiler puts its samples: the same writer the
// ingest endpoint uses, so the API's own profiles are read back exactly like
// anybody else's.
type Writer interface {
	WriteProfiles(ctx context.Context, samples []model.ProfileSample) error
}

// SelfProfiler profiles the process it runs in, continuously.
//
// Every Interval it takes a CPU profile of Duration and then a heap and a
// goroutine snapshot. That is the same rhythm a continuous profiler agent
// keeps, at a cost of one 100 Hz sampler running a sixth of the time.
type SelfProfiler struct {
	Writer   Writer
	Service  string
	Version  string
	Env      string
	Interval time.Duration
	Duration time.Duration
	Logger   *slog.Logger
}

// Run profiles until the context ends.
func (p *SelfProfiler) Run(ctx context.Context) {
	if p.Writer == nil || p.Interval <= 0 {
		return
	}
	duration := p.Duration
	if duration <= 0 || duration >= p.Interval {
		duration = p.Interval / 2
	}
	instance, _ := os.Hostname()

	ticker := time.NewTicker(p.Interval)
	defer ticker.Stop()
	for {
		p.once(ctx, duration, instance)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *SelfProfiler) once(ctx context.Context, duration time.Duration, instance string) {
	var samples []model.ProfileSample

	var cpu bytes.Buffer
	// StartCPUProfile refuses when somebody is already running one — an
	// operator on the pprof listener, say. Theirs wins; this one skips a turn.
	if err := pprof.StartCPUProfile(&cpu); err == nil {
		select {
		case <-ctx.Done():
			pprof.StopCPUProfile()
			return
		case <-time.After(duration):
		}
		pprof.StopCPUProfile()
		samples = append(samples, p.decode(cpu.Bytes(), "cpu", instance)...)
	}

	for _, name := range []string{"heap", "goroutine"} {
		lookup := pprof.Lookup(name)
		if lookup == nil {
			continue
		}
		var buf bytes.Buffer
		if err := lookup.WriteTo(&buf, 0); err != nil {
			continue
		}
		samples = append(samples, p.decode(buf.Bytes(), name, instance)...)
	}

	if len(samples) == 0 {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := p.Writer.WriteProfiles(writeCtx, samples); err != nil && p.Logger != nil && ctx.Err() == nil {
		p.Logger.Warn("self-profile write failed", "error", err)
	}
}

func (p *SelfProfiler) decode(data []byte, kind, instance string) []model.ProfileSample {
	if len(data) == 0 {
		return nil
	}
	decoded, err := Decode(data)
	if err != nil {
		if p.Logger != nil {
			p.Logger.Debug("self-profile decode failed", "type", kind, "error", err)
		}
		return nil
	}
	samples := Flatten(decoded, Meta{
		Service: p.Service, Version: p.Version, Environment: p.Env, Type: kind, Received: time.Now(),
	})
	if instance != "" {
		for i := range samples {
			if samples[i].Labels == nil {
				samples[i].Labels = map[string]string{}
			}
			samples[i].Labels["instance"] = instance
		}
	}
	return samples
}
