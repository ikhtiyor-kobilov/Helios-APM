package report

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/i18n"
	"github.com/helios-io/helios/internal/notify"
)

// Schedule is when the report goes out: a weekday and a time of day in a zone.
type Schedule struct {
	Weekday  time.Weekday
	Hour     int
	Minute   int
	Location *time.Location
}

// ParseSchedule reads "mon 09:00" in the given zone.
func ParseSchedule(spec string, loc *time.Location) (Schedule, error) {
	if loc == nil {
		loc = time.UTC
	}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(spec)))
	if len(fields) != 2 {
		return Schedule{}, fmt.Errorf("schedule %q: want a weekday and a time, like \"mon 09:00\"", spec)
	}
	days := map[string]time.Weekday{
		"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
		"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	}
	day, ok := days[fields[0]]
	if !ok && len(fields[0]) >= 3 {
		day, ok = days[fields[0][:3]]
	}
	if !ok {
		return Schedule{}, fmt.Errorf("schedule %q: %q is not a weekday", spec, fields[0])
	}
	at, err := time.Parse("15:04", fields[1])
	if err != nil {
		return Schedule{}, fmt.Errorf("schedule %q: %q is not a time like 09:00", spec, fields[1])
	}
	return Schedule{Weekday: day, Hour: at.Hour(), Minute: at.Minute(), Location: loc}, nil
}

// Last is the most recent scheduled moment at or before now.
func (s Schedule) Last(now time.Time) time.Time {
	local := now.In(s.Location)
	slot := time.Date(local.Year(), local.Month(), local.Day(), s.Hour, s.Minute, 0, 0, s.Location)
	back := (int(local.Weekday()) - int(s.Weekday) + 7) % 7
	slot = slot.AddDate(0, 0, -back)
	if slot.After(local) {
		slot = slot.AddDate(0, 0, -7)
	}
	return slot
}

// Lock is the leader election every background loop here uses.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// Channels finds where the report goes.
type Channels interface {
	Channels(ctx context.Context) ([]notify.Channel, error)
}

// Dispatch delivers a message.
type Dispatch interface {
	Dispatch(ctx context.Context, channels []notify.Channel, message notify.Message, notification, groupKey string) error
}

// RunnerOptions configures the weekly sender.
type RunnerOptions struct {
	Sources  Sources
	Schedule Schedule
	// ChannelNames are the notification channels the report goes to. Empty
	// means the report is only read in the console.
	ChannelNames []string
	Channels     Channels
	Dispatch     Dispatch
	Lock         Lock
	ConsoleURL   func(ctx context.Context) string
	// Language is what the report is written in; empty is English.
	Language func(ctx context.Context) string
	Logger   *slog.Logger
	// Observe, when set, is told how each tick went: when it started,
	// whether this process held the lock, and its error. It is how the
	// system health page knows a loop has stopped succeeding.
	Observe func(started time.Time, held bool, err error)
	Now     func() time.Time
	Tick    time.Duration
}

// Runner sends the report once per scheduled slot.
type Runner struct {
	opts     RunnerOptions
	lastSent time.Time
}

func NewRunner(opts RunnerOptions) *Runner {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tick <= 0 {
		opts.Tick = time.Minute
	}
	r := &Runner{opts: opts}
	// A process that starts after this week's slot has passed does not send
	// it late: an 11pm restart that mails the Monday report is noise.
	r.lastSent = opts.Schedule.Last(opts.Now())
	return r
}

// Run loops until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	if len(r.opts.ChannelNames) == 0 {
		return
	}
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	defer func() {
		if r.opts.Lock != nil {
			_ = r.opts.Lock.Release(context.Background())
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.tick(ctx)
		}
	}
}

func (r *Runner) tick(ctx context.Context) {
	slot := r.opts.Schedule.Last(r.opts.Now())
	if !slot.After(r.lastSent) {
		return
	}
	if r.opts.Lock != nil {
		held, err := r.opts.Lock.Acquire(ctx)
		if err != nil || !held {
			// Another replica sends it. Remember the slot so this one does
			// not send it the moment it becomes the leader later in the week.
			r.lastSent = slot
			return
		}
	}
	r.lastSent = slot
	started := time.Now()
	err := r.Send(ctx)
	if err != nil {
		r.opts.Logger.Warn("the weekly report was not sent", "error", err)
	}
	if r.opts.Observe != nil {
		r.opts.Observe(started, true, err)
	}
}

// Send builds this week's report and delivers it to the configured channels.
func (r *Runner) Send(ctx context.Context) error {
	channels, err := r.channels(ctx)
	if err != nil {
		return err
	}
	if len(channels) == 0 {
		return fmt.Errorf("none of the report channels %v exists and is enabled", r.opts.ChannelNames)
	}
	rep, err := Build(ctx, r.opts.Sources, r.opts.Now())
	if err != nil {
		return err
	}
	consoleURL := ""
	if r.opts.ConsoleURL != nil {
		consoleURL = r.opts.ConsoleURL(ctx)
	}
	key := "weekly-report-" + rep.To.Format("2006-01-02")
	return r.opts.Dispatch.Dispatch(ctx, channels, rep.Message(consoleURL, r.language(ctx)), "report", key)
}

func (r *Runner) language(ctx context.Context) i18n.Locale {
	if r.opts.Language != nil {
		if lang, ok := i18n.Parse(r.opts.Language(ctx)); ok {
			return lang
		}
	}
	return i18n.EN
}

func (r *Runner) channels(ctx context.Context) ([]notify.Channel, error) {
	if r.opts.Channels == nil || r.opts.Dispatch == nil {
		return nil, fmt.Errorf("no notification channels are available")
	}
	all, err := r.opts.Channels.Channels(ctx)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, n := range r.opts.ChannelNames {
		want[strings.ToLower(strings.TrimSpace(n))] = true
	}
	var out []notify.Channel
	for _, c := range all {
		if c.Enabled && want[strings.ToLower(c.Name)] {
			out = append(out, c)
		}
	}
	return out, nil
}

// Enabled reports whether the runner has anywhere to send.
func (r *Runner) Enabled() bool { return r != nil && len(r.opts.ChannelNames) > 0 }
