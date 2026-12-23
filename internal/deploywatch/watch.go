// Package deploywatch judges every deploy a fixed time after it happens.
//
// The releases page answers "did the deploy make it worse" for whoever opens
// it, and the deploy that needed the question is the one nobody opened it
// for. The watcher asks it for them: once the new build has served long
// enough to be measured, it compares the build with the one it replaced (or,
// for a service that sends no version, the half hour before with the minutes
// after), keeps the verdict beside the change event, and tells the deploy
// channels when the answer is a regression.
package deploywatch

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/notify"
)

const (
	// DefaultDelay is how long a build serves before it is judged. Long
	// enough for a rolling update to finish and for p95 to mean something on
	// a quiet service; short enough that the person who shipped it is still
	// at the keyboard.
	DefaultDelay = 15 * time.Minute
	// DefaultBefore is the by-time comparison's baseline: the half hour
	// before the deploy, close enough to share its traffic's shape.
	DefaultBefore = 30 * time.Minute
	// DefaultHorizon is how long a deploy stays pending. Past it the minutes
	// after the deploy are no longer "just after", and a verdict drawn now
	// would be about whatever happened since.
	DefaultHorizon = 6 * time.Hour
	// versionLookback is how far before the deploy the old build is looked
	// for: an hour of it is plenty to compare against.
	versionLookback = time.Hour
	// batch bounds one tick. A backlog after an outage is worked through over
	// a few minutes rather than in one burst of ClickHouse reads — the lesson
	// of the investigation worker.
	batch = 10
)

// ChangeLog is where pending deploys come from and verdicts go.
type ChangeLog interface {
	PendingDeploys(ctx context.Context, from, to time.Time, limit int) ([]model.ChangeEvent, error)
	SaveDeployVerdict(ctx context.Context, v model.DeployVerdict) error
}

// Releases reads a service's builds, or its two sides of an instant.
type Releases interface {
	Releases(ctx context.Context, f model.ReleaseFilter) ([]model.Release, error)
}

// Channels finds where a regression is announced.
type Channels interface {
	Channels(ctx context.Context) ([]notify.Channel, error)
}

// Dispatch delivers a message.
type Dispatch interface {
	Dispatch(ctx context.Context, channels []notify.Channel, message notify.Message, notification, groupKey string) error
}

// Lock is the leader election every background loop here uses.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// Options configures a Watcher. Changes and Releases are required; without
// ChannelNames verdicts are only kept, never sent.
type Options struct {
	Changes      ChangeLog
	Releases     Releases
	Channels     Channels
	Dispatch     Dispatch
	ChannelNames []string
	Lock         Lock
	ConsoleURL   func(ctx context.Context) string
	// Language is what a message is written in; empty is English.
	Language func(ctx context.Context) string
	Logger   *slog.Logger
	// Observe, when set, is told how each tick went: when it started,
	// whether this process held the lock, and its error. It is how the
	// system health page knows a loop has stopped succeeding.
	Observe func(started time.Time, held bool, err error)
	Now     func() time.Time
	Tick    time.Duration
	Delay   time.Duration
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
		opts.Tick = time.Minute
	}
	if opts.Delay <= 0 {
		opts.Delay = DefaultDelay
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

// Tick judges the deploys that have served long enough. Its error is the
// read of what is pending; a deploy that cannot be judged is left for the
// next tick and logged, not a failed tick.
func (w *Watcher) Tick(ctx context.Context) error {
	now := w.opts.Now()
	pending, err := w.opts.Changes.PendingDeploys(ctx, now.Add(-DefaultHorizon), now.Add(-w.opts.Delay), batch)
	if err != nil {
		w.opts.Logger.Warn("deploy watcher could not read pending deploys", "error", err)
		return err
	}
	for _, change := range pending {
		verdict, err := w.judge(ctx, change, now)
		if err != nil {
			// Left pending: the next tick tries again until the horizon.
			w.opts.Logger.Warn("deploy could not be judged", "change", change.ID, "service", change.Service, "error", err)
			continue
		}
		if err := w.opts.Changes.SaveDeployVerdict(ctx, verdict); err != nil {
			w.opts.Logger.Warn("deploy verdict was not saved", "change", change.ID, "error", err)
			continue
		}
		if verdict.Verdict == model.ReleaseRegressed {
			w.announce(ctx, change, verdict)
		}
	}
	return nil
}

func (w *Watcher) judge(ctx context.Context, change model.ChangeEvent, now time.Time) (model.DeployVerdict, error) {
	after := change.OccurredAt.Add(w.opts.Delay)
	// A pipeline that posts its change from a laptop clock a few minutes fast
	// would otherwise be judged on minutes that have not happened yet.
	if after.After(now) {
		after = now
	}

	if change.Version != "" {
		releases, err := w.opts.Releases.Releases(ctx, model.ReleaseFilter{
			Service: change.Service, Environment: change.Environment,
			Range: model.TimeRange{From: change.OccurredAt.Add(-versionLookback), To: after},
		})
		if err != nil {
			return model.DeployVerdict{}, err
		}
		if base, target, ok := model.DeployPair(change, releases); ok {
			return model.NewDeployVerdict(change, model.DeployByVersion, model.CompareReleases(base, target), now), nil
		}
	}

	sides, err := w.opts.Releases.Releases(ctx, model.ReleaseFilter{
		Service: change.Service, Environment: change.Environment,
		Range:   model.TimeRange{From: change.OccurredAt.Add(-DefaultBefore), To: after},
		SplitAt: change.OccurredAt,
	})
	if err != nil {
		return model.DeployVerdict{}, err
	}
	before := model.Release{Version: model.DeployBefore}
	afterSide := model.Release{Version: model.DeployAfter}
	for _, r := range sides {
		switch r.Version {
		case model.DeployBefore:
			before = r
		case model.DeployAfter:
			afterSide = r
		}
	}
	// A side with no traffic compares as insufficient, which is the truth: a
	// service nobody called after its deploy has not been shown to be fine.
	return model.NewDeployVerdict(change, model.DeployByTime, model.CompareReleases(before, afterSide), now), nil
}

func (w *Watcher) announce(ctx context.Context, change model.ChangeEvent, v model.DeployVerdict) {
	if len(w.opts.ChannelNames) == 0 || w.opts.Channels == nil || w.opts.Dispatch == nil {
		return
	}
	all, err := w.opts.Channels.Channels(ctx)
	if err != nil {
		w.opts.Logger.Warn("deploy channels could not be read", "error", err)
		return
	}
	want := map[string]bool{}
	for _, name := range w.opts.ChannelNames {
		want[strings.ToLower(strings.TrimSpace(name))] = true
	}
	var channels []notify.Channel
	for _, c := range all {
		if c.Enabled && want[strings.ToLower(c.Name)] {
			channels = append(channels, c)
		}
	}
	if len(channels) == 0 {
		w.opts.Logger.Warn("none of the deploy channels exists and is enabled", "channels", w.opts.ChannelNames)
		return
	}
	consoleURL := ""
	if w.opts.ConsoleURL != nil {
		consoleURL = w.opts.ConsoleURL(ctx)
	}
	lang := i18n.EN
	if w.opts.Language != nil {
		if parsed, ok := i18n.Parse(w.opts.Language(ctx)); ok {
			lang = parsed
		}
	}
	message := Message(change, v, consoleURL, w.opts.Delay, lang)
	if err := w.opts.Dispatch.Dispatch(ctx, channels, message, "deploy", fmt.Sprintf("deploy-%d", change.ID)); err != nil {
		w.opts.Logger.Warn("deploy regression was not announced", "change", change.ID, "error", err)
	}
}

// Message is the regression as a notification. Warning, not critical: the
// alert rules page when users are hurt; this says which deploy to look at
// first, and it would be wrong to wake someone for a p95 that rose 30%.
func Message(change model.ChangeEvent, v model.DeployVerdict, consoleURL string, delay time.Duration, lang i18n.Locale) notify.Message {
	blocks := []string{i18n.Text(lang, "notify.prefix.warning")}
	switch v.Method {
	case model.DeployByVersion:
		blocks = append(blocks, i18n.Text(lang, "say.deploy.byVersion", "target", v.Target, "base", v.Base, "delay", i18n.Span(lang, delay)))
	default:
		blocks = append(blocks, i18n.Text(lang, "say.deploy.byTime"))
	}
	shown := 0
	for _, op := range v.Operations {
		if op.Verdict != model.ReleaseRegressed || shown == 3 {
			continue
		}
		lines := []string{"`" + strings.ReplaceAll(op.Name, "`", "'") + "`"}
		for _, reason := range op.Reasons {
			lines = append(lines, i18n.Reason(lang, reason))
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
		shown++
	}
	blocks = append(blocks, i18n.Text(lang, "notify.step", "text", i18n.Text(lang, "notify.step.change")))
	if change.Environment != "" {
		blocks = append(blocks, i18n.Text(lang, "notify.environment", "name", change.Environment))
	}

	link := ""
	if consoleURL != "" {
		q := url.Values{}
		q.Set("service", change.Service)
		link = strings.TrimRight(consoleURL, "/") + "/changes?" + q.Encode()
	}
	title := "say.deploy.title"
	if change.Version == "" {
		title = "say.deploy.title.unversioned"
	}
	message := notify.Message{
		Title:    "⚠️ " + i18n.Text(lang, title, "service", change.Service, "version", change.Version),
		Body:     strings.Join(blocks, "\n\n"),
		Severity: "warning",
		URL:      link,
	}
	if link != "" {
		// Telegram shows links only as buttons.
		message.Buttons = []notify.Button{{Label: i18n.Text(lang, "notify.button.open"), Action: notify.ActionOpen, Data: link}}
	}
	return message
}
