package deploywatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

var now = time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)

type fakeLog struct {
	pending []model.ChangeEvent
	readErr error
	saved   []model.DeployVerdict
	from    time.Time
	to      time.Time
}

func (f *fakeLog) PendingDeploys(_ context.Context, from, to time.Time, limit int) ([]model.ChangeEvent, error) {
	f.from, f.to = from, to
	if f.readErr != nil {
		return nil, f.readErr
	}
	if len(f.pending) > limit {
		return f.pending[:limit], nil
	}
	return f.pending, nil
}

func (f *fakeLog) SaveDeployVerdict(_ context.Context, v model.DeployVerdict) error {
	f.saved = append(f.saved, v)
	return nil
}

// fakeReleases answers by-version reads with versioned and by-time reads with
// split, and remembers what it was asked.
type fakeReleases struct {
	versioned []model.Release
	split     []model.Release
	asked     []model.ReleaseFilter
	err       error
}

func (f *fakeReleases) Releases(_ context.Context, filter model.ReleaseFilter) ([]model.Release, error) {
	f.asked = append(f.asked, filter)
	if f.err != nil {
		return nil, f.err
	}
	if filter.SplitAt.IsZero() {
		return f.versioned, nil
	}
	return f.split, nil
}

type fakeDispatch struct{ sent []notify.Message }

func (f *fakeDispatch) Dispatch(_ context.Context, _ []notify.Channel, m notify.Message, _, _ string) error {
	f.sent = append(f.sent, m)
	return nil
}

type fakeChannels struct{}

func (fakeChannels) Channels(context.Context) ([]notify.Channel, error) {
	return []notify.Channel{{Name: "ops", Enabled: true}, {Name: "other", Enabled: true}}, nil
}

func op(name string, calls, errs uint64, p95 time.Duration) model.ReleaseOperation {
	return model.ReleaseOperation{Name: name, RED: model.RED{
		Calls: calls, Errors: errs, ErrorRate: model.ErrorRatio(errs, calls),
		Latency: model.Quantiles{P95: uint64(p95)},
	}}
}

func healthy(version string) model.Release {
	return model.Release{Version: version, Operations: []model.ReleaseOperation{op("POST /pay", 1000, 1, 200*time.Millisecond)}}
}

func broken(version string) model.Release {
	return model.Release{Version: version, Operations: []model.ReleaseOperation{op("POST /pay", 1000, 80, 900*time.Millisecond)}}
}

func newWatcher(log *fakeLog, releases *fakeReleases, dispatch *fakeDispatch) *Watcher {
	return New(Options{
		Changes: log, Releases: releases, Channels: fakeChannels{}, Dispatch: dispatch,
		ChannelNames: []string{"OPS"}, Now: func() time.Time { return now },
		ConsoleURL: func(context.Context) string { return "https://apm.example" },
	})
}

func TestWatcherJudgesByVersionAndTellsTheChannels(t *testing.T) {
	deploy := model.ChangeEvent{ID: 9, Kind: model.ChangeDeploy, Service: "checkout", Environment: "production",
		Version: "v2", PreviousVersion: "v1", OccurredAt: now.Add(-20 * time.Minute)}
	log := &fakeLog{pending: []model.ChangeEvent{deploy}}
	releases := &fakeReleases{versioned: []model.Release{broken("v2"), healthy("v1")}}
	dispatch := &fakeDispatch{}

	newWatcher(log, releases, dispatch).Tick(context.Background())

	// Judged only once the settle time has passed, and not for ever after.
	if !log.to.Equal(now.Add(-DefaultDelay)) || !log.from.Equal(now.Add(-DefaultHorizon)) {
		t.Fatalf("asked for deploys in [%s, %s)", log.from, log.to)
	}
	if len(log.saved) != 1 {
		t.Fatalf("saved %d verdicts, want 1", len(log.saved))
	}
	v := log.saved[0]
	if v.Verdict != model.ReleaseRegressed || v.Method != model.DeployByVersion || v.Base != "v1" || v.Target != "v2" || v.ChangeID != 9 {
		t.Fatalf("verdict = %+v", v)
	}
	if got := releases.asked[0]; got.Service != "checkout" || got.Environment != "production" ||
		!got.Range.From.Equal(deploy.OccurredAt.Add(-time.Hour)) || !got.Range.To.Equal(deploy.OccurredAt.Add(DefaultDelay)) {
		t.Fatalf("release read = %+v", got)
	}

	if len(dispatch.sent) != 1 {
		t.Fatalf("sent %d messages, want 1 for a regression", len(dispatch.sent))
	}
	m := dispatch.sent[0]
	if m.Title != "⚠️ checkout: worse after version v2" || !strings.Contains(m.Body, "POST /pay") ||
		!strings.Contains(m.URL, "https://apm.example") || m.Severity != "warning" {
		t.Fatalf("message = %+v", m)
	}
}

func TestWatcherSplitsByTimeWhenTheServiceSendsNoVersion(t *testing.T) {
	deploy := model.ChangeEvent{ID: 4, Kind: model.ChangeDeploy, Service: "cart", Version: "v2", OccurredAt: now.Add(-30 * time.Minute)}
	log := &fakeLog{pending: []model.ChangeEvent{deploy}}
	releases := &fakeReleases{
		versioned: []model.Release{{Version: ""}},
		split:     []model.Release{healthy(model.DeployAfter), healthy(model.DeployBefore)},
	}
	dispatch := &fakeDispatch{}

	newWatcher(log, releases, dispatch).Tick(context.Background())

	if len(releases.asked) != 2 || !releases.asked[1].SplitAt.Equal(deploy.OccurredAt) {
		t.Fatalf("reads = %+v, want a by-time read split at the deploy", releases.asked)
	}
	split := releases.asked[1].Range
	if !split.From.Equal(deploy.OccurredAt.Add(-DefaultBefore)) || !split.To.Equal(deploy.OccurredAt.Add(DefaultDelay)) {
		t.Fatalf("by-time range = %+v", split)
	}
	v := log.saved[0]
	if v.Method != model.DeployByTime || v.Verdict != model.ReleaseUnchanged || v.Base != model.DeployBefore {
		t.Fatalf("verdict = %+v", v)
	}
	if len(dispatch.sent) != 0 {
		t.Fatal("an unchanged deploy was announced: only a regression is worth a phone buzzing")
	}
}

func TestWatcherKeepsADeployPendingWhenTheReadFails(t *testing.T) {
	// A ClickHouse hiccup must not be written down as "insufficient" for ever;
	// the next tick tries again, until the horizon gives up on it.
	log := &fakeLog{pending: []model.ChangeEvent{{ID: 1, Kind: model.ChangeDeploy, Service: "x", OccurredAt: now.Add(-20 * time.Minute)}}}
	newWatcher(log, &fakeReleases{err: errors.New("busy")}, &fakeDispatch{}).Tick(context.Background())
	if len(log.saved) != 0 {
		t.Fatalf("saved %+v after a failed read", log.saved)
	}
}

func TestWatcherWithoutChannelsStillJudges(t *testing.T) {
	log := &fakeLog{pending: []model.ChangeEvent{{ID: 2, Kind: model.ChangeDeploy, Service: "x", Version: "v2",
		OccurredAt: now.Add(-20 * time.Minute)}}}
	w := New(Options{Changes: log, Releases: &fakeReleases{versioned: []model.Release{broken("v2"), healthy("v1")}},
		Now: func() time.Time { return now }})
	w.Tick(context.Background())
	if len(log.saved) != 1 || log.saved[0].Verdict != model.ReleaseRegressed {
		t.Fatalf("saved = %+v", log.saved)
	}
}

// A tick that cannot read what is pending is a failed tick, which is what
// the system health page counts; a deploy that cannot be judged is not.
func TestWatcherTickFailsOnlyWhenThePendingReadDoes(t *testing.T) {
	log := &fakeLog{readErr: errors.New("postgres: connection refused")}
	if err := newWatcher(log, &fakeReleases{}, &fakeDispatch{}).Tick(context.Background()); err == nil {
		t.Fatal("a failed read of pending deploys must fail the tick")
	}
	if err := newWatcher(&fakeLog{}, &fakeReleases{}, &fakeDispatch{}).Tick(context.Background()); err != nil {
		t.Fatalf("nothing pending is a successful tick, got %v", err)
	}
}
