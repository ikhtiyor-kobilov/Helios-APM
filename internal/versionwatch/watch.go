// Package versionwatch records the deploys nobody reported.
//
// The change log is filled by pipelines posting to /ingest/changes, and a
// pipeline that does not post leaves "What changed", the deploy verdict and
// the RCA's deploy factor empty. The telemetry still knows: a new build's
// spans carry a service.version the service never sent before. The watcher
// reads those from the rollups and writes each one as a deploy, at its first
// span, with the build it replaced and the trace that proves it. The deploy
// watcher then judges it like any other.
package versionwatch

import (
	"context"
	"log/slog"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	// Lookback is the window read each tick. Long enough that a watcher
	// that was down for an hour still finds the builds that shipped then.
	Lookback = 2 * time.Hour
	// dedupe is how close to a build's first span a deploy of the same build
	// already in the log counts as this one: a pipeline that posts its change
	// a few minutes before the pods start serving, or after.
	dedupe = time.Hour
)

// Telemetry finds the builds first seen in a window.
type Telemetry interface {
	VersionAppearances(ctx context.Context, window model.TimeRange) ([]model.VersionAppearance, error)
}

// ChangeLog is where the deploys are written.
type ChangeLog interface {
	HasDeploy(ctx context.Context, service, env, version string, from, to time.Time) (bool, error)
	Insert(ctx context.Context, e model.ChangeEvent) (model.ChangeEvent, error)
}

// Lock is the leader election every background loop here uses.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// Options configures a Watcher. Telemetry and Changes are required.
type Options struct {
	Telemetry Telemetry
	Changes   ChangeLog
	Lock      Lock
	Logger    *slog.Logger
	// Observe is told how each tick went, for the system health page.
	Observe func(started time.Time, held bool, err error)
	Now     func() time.Time
	Tick    time.Duration
}

// Watcher is the loop.
type Watcher struct{ opts Options }

func New(opts Options) *Watcher {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tick <= 0 {
		opts.Tick = 2 * time.Minute
	}
	return &Watcher{opts: opts}
}

// Run loops until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	ticker := time.NewTicker(w.opts.Tick)
	defer ticker.Stop()
	defer func() {
		if w.opts.Lock != nil {
			_ = w.opts.Lock.Release(context.Background())
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			started := time.Now()
			if w.opts.Lock != nil {
				if held, err := w.opts.Lock.Acquire(ctx); err != nil || !held {
					w.observe(started, false, nil)
					continue
				}
			}
			w.observe(started, true, w.Tick(ctx))
		}
	}
}

func (w *Watcher) observe(started time.Time, held bool, err error) {
	if w.opts.Observe != nil {
		w.opts.Observe(started, held, err)
	}
}

// Tick writes the builds first seen in the last Lookback that the log does
// not have yet. Its error is the read; a build that cannot be written is
// logged and found again on the next tick.
func (w *Watcher) Tick(ctx context.Context) error {
	now := w.opts.Now().UTC()
	found, err := w.opts.Telemetry.VersionAppearances(ctx, model.TimeRange{From: now.Add(-Lookback), To: now})
	if err != nil {
		w.opts.Logger.Warn("version watcher could not read new builds", "error", err)
		return err
	}
	for _, build := range found {
		// The change log files a change without an environment under
		// production, and the verdict would then read production's spans for
		// a service that sent none there. Its environment is not guessed.
		if build.Environment == "" {
			continue
		}
		known, err := w.opts.Changes.HasDeploy(ctx, build.Service, build.Environment, build.Version,
			build.FirstSeen.Add(-dedupe), build.FirstSeen.Add(dedupe))
		if err != nil {
			w.opts.Logger.Warn("version watcher could not read the change log", "service", build.Service, "error", err)
			continue
		}
		if known {
			continue
		}
		change, err := w.opts.Changes.Insert(ctx, Change(build))
		if err != nil {
			w.opts.Logger.Warn("build was not recorded", "service", build.Service, "version", build.Version, "error", err)
			continue
		}
		w.opts.Logger.Info("recorded a deploy from telemetry", "change", change.ID, "service", build.Service,
			"version", build.Version, "previous", build.PreviousVersion, "at", build.FirstSeen)
	}
	return nil
}

// Change is the deploy a build's first appearance is recorded as. Its
// evidence is in the metadata: what it was read from and the first trace.
func Change(build model.VersionAppearance) model.ChangeEvent {
	metadata := map[string]string{"detected_from": "service.version"}
	if build.FirstTraceID != "" {
		metadata["first_trace_id"] = build.FirstTraceID
	}
	return model.ChangeEvent{
		Kind:            model.ChangeDeploy,
		Service:         build.Service,
		Environment:     build.Environment,
		Version:         build.Version,
		PreviousVersion: build.PreviousVersion,
		Source:          model.ChangeSourceTelemetry,
		Metadata:        metadata,
		OccurredAt:      build.FirstSeen,
	}
}
