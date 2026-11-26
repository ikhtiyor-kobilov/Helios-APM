package versionwatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

type fakeTelemetry struct {
	builds []model.VersionAppearance
	window model.TimeRange
	err    error
}

func (f *fakeTelemetry) VersionAppearances(_ context.Context, window model.TimeRange) ([]model.VersionAppearance, error) {
	f.window = window
	return f.builds, f.err
}

type fakeLog struct {
	stored []model.ChangeEvent
}

func (f *fakeLog) HasDeploy(_ context.Context, service, env, version string, from, to time.Time) (bool, error) {
	for _, c := range f.stored {
		if c.Kind == model.ChangeDeploy && c.Service == service && c.Environment == env && c.Version == version &&
			!c.OccurredAt.Before(from) && c.OccurredAt.Before(to) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeLog) Insert(_ context.Context, e model.ChangeEvent) (model.ChangeEvent, error) {
	e.ID = int64(len(f.stored) + 1)
	f.stored = append(f.stored, e)
	return e, nil
}

var now = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func build(version string, at time.Time) model.VersionAppearance {
	return model.VersionAppearance{
		Service: "edgeproof-api", Environment: "production", Version: version, PreviousVersion: "17b8df8c",
		FirstSeen: at, FirstTraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
	}
}

func watcher(t *fakeTelemetry, log *fakeLog) *Watcher {
	return New(Options{Telemetry: t, Changes: log, Now: func() time.Time { return now }})
}

func TestANewBuildIsRecordedAsADeployAtItsFirstSpan(t *testing.T) {
	first := now.Add(-20 * time.Minute)
	telemetry := &fakeTelemetry{builds: []model.VersionAppearance{build("9c41e0aa", first)}}
	log := &fakeLog{}

	if err := watcher(telemetry, log).Tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	if telemetry.window.From != now.Add(-Lookback) || telemetry.window.To != now {
		t.Errorf("window = %+v, want the last %s", telemetry.window, Lookback)
	}
	if len(log.stored) != 1 {
		t.Fatalf("stored %d changes, want 1", len(log.stored))
	}
	c := log.stored[0]
	if c.Kind != model.ChangeDeploy || c.Source != model.ChangeSourceTelemetry || !c.OccurredAt.Equal(first) ||
		c.Version != "9c41e0aa" || c.PreviousVersion != "17b8df8c" || c.Environment != "production" {
		t.Errorf("change = %+v", c)
	}
	if c.Metadata["first_trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" || c.Metadata["detected_from"] != "service.version" {
		t.Errorf("evidence = %v, want the first trace and where it was read", c.Metadata)
	}
}

// Every tick reads the last two hours, so the same build comes back for two
// hours; and a pipeline may have posted it already, a few minutes off.
func TestABuildAlreadyInTheLogIsNotWrittenAgain(t *testing.T) {
	first := now.Add(-20 * time.Minute)
	telemetry := &fakeTelemetry{builds: []model.VersionAppearance{build("9c41e0aa", first)}}
	log := &fakeLog{stored: []model.ChangeEvent{{
		Kind: model.ChangeDeploy, Service: "edgeproof-api", Environment: "production", Version: "9c41e0aa",
		Source: "api", OccurredAt: first.Add(-4 * time.Minute),
	}}}
	w := watcher(telemetry, log)

	for range 3 {
		if err := w.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(log.stored) != 1 {
		t.Fatalf("stored %d changes, want only the pipeline's", len(log.stored))
	}

	// The same build shipping again a day later is a deploy of its own.
	telemetry.builds = []model.VersionAppearance{build("9c41e0aa", first.Add(24*time.Hour))}
	if err := w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(log.stored) != 2 {
		t.Fatalf("stored %d changes, want the redeploy too", len(log.stored))
	}
}

func TestABuildWithNoEnvironmentIsNotFiledUnderProduction(t *testing.T) {
	b := build("9c41e0aa", now.Add(-time.Minute))
	b.Environment = ""
	log := &fakeLog{}
	if err := watcher(&fakeTelemetry{builds: []model.VersionAppearance{b}}, log).Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(log.stored) != 0 {
		t.Fatalf("stored %+v, want nothing: the change log would call it production", log.stored)
	}
}

func TestAFailedReadIsTheTicksError(t *testing.T) {
	boom := errors.New("clickhouse down")
	if err := watcher(&fakeTelemetry{err: boom}, &fakeLog{}).Tick(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestAChangeWithoutATraceSaysWhereItWasReadOnly(t *testing.T) {
	b := build("9c41e0aa", now)
	b.FirstTraceID = ""
	c := Change(b)
	if _, ok := c.Metadata["first_trace_id"]; ok || c.Metadata["detected_from"] != "service.version" {
		t.Fatalf("metadata = %v", c.Metadata)
	}
}
