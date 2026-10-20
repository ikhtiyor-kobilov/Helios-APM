package investigate

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

// The background worker.
//
// It copies alerting.Runner exactly, and that is deliberate rather than lazy:
// the operational shape is already understood here — one goroutine inside
// `helios serve`, a PostgreSQL advisory lock so only one replica computes, a
// tick, and a bounded queue for the work somebody asked for by hand. A second
// pattern for the same problem would be a second thing to reason about at 3am.
//
// Nothing heavy ever runs on a request thread. `POST /investigate` enqueues
// and returns what is currently stored; the console follows the existing SSE
// stream for the update.

// Store persists investigations.
type Store interface {
	SaveInvestigation(ctx context.Context, inv Investigation, links []Link) (Investigation, error)
	LatestInvestigation(ctx context.Context, incidentID int64) (Investigation, error)
}

// Incidents is the list of what to investigate.
type Incidents interface {
	Incidents(ctx context.Context, f incident.Filter) ([]incident.Incident, error)
	Incident(ctx context.Context, id int64) (incident.Incident, error)
}

// Lock is the guarantee that exactly one process computes. It is the same
// interface alerting.Runner uses and is satisfied by the same advisory lock.
type Lock interface {
	Acquire(ctx context.Context) (bool, error)
	Release(ctx context.Context) error
}

// WorkerOptions configures the loop.
type WorkerOptions struct {
	Engine    *Engine
	Store     Store
	Incidents Incidents
	Lock      Lock
	Logger    *slog.Logger
	// Observe, when set, is told how each tick went: when it started,
	// whether this process held the lock, and its error. It is how the
	// system health page knows a loop has stopped succeeding.
	Observe func(started time.Time, held bool, err error)

	// Interval is how often open incidents are re-investigated. A minute: an
	// incident's blast radius changes while it is happening, and a page that
	// shows a five-minute-old radius is a page that gets argued with.
	Interval time.Duration
	// Window is how much history each investigation reads around the
	// incident's start.
	Window time.Duration
	// Stale is how old a stored investigation may be before the tick redoes
	// it. It exists so an instance with fifty open incidents does not
	// recompute all fifty every minute.
	Stale time.Duration
	// QueueSize bounds the on-demand queue. A full queue drops the request and
	// says so, rather than growing without limit while something is wedged.
	QueueSize int
	Now       func() time.Time
}

const (
	defaultInterval  = time.Minute
	defaultStale     = 5 * time.Minute
	defaultQueueSize = 64
	// maxOpenIncidents bounds one tick. An instance with two hundred open
	// incidents has a bigger problem than a stale investigation.
	maxOpenIncidents = 50
	// maxInvestigationsPerTick is how many of those one tick recomputes.
	// Incidents opened together go stale together, and fifty investigations
	// in one tick was a burst of a few hundred ClickHouse reads every
	// Stale; the rest follow on the next ticks, a minute apart.
	maxInvestigationsPerTick = 10
	// maxStale is the longest an open incident's investigation may wait.
	maxStale = 6 * time.Hour
)

// Worker recomputes investigations in the background.
type Worker struct {
	opts   WorkerOptions
	logger *slog.Logger
	now    func() time.Time

	queue chan int64
	// held records whether this process currently owns the lock, so a status
	// endpoint can say why nothing is being computed here.
	mu   sync.RWMutex
	held bool
}

func NewWorker(opts WorkerOptions) (*Worker, error) {
	if opts.Engine == nil {
		return nil, errors.New("investigate: a Worker requires an Engine")
	}
	if opts.Store == nil {
		return nil, errors.New("investigate: a Worker requires a Store")
	}
	if opts.Incidents == nil {
		return nil, errors.New("investigate: a Worker requires an incident source")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Interval <= 0 {
		opts.Interval = defaultInterval
	}
	if opts.Window <= 0 {
		opts.Window = defaultWindow
	}
	if opts.Stale <= 0 {
		opts.Stale = defaultStale
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = defaultQueueSize
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Worker{
		opts:   opts,
		logger: opts.Logger,
		now:    func() time.Time { return opts.Now().UTC() },
		queue:  make(chan int64, opts.QueueSize),
	}, nil
}

// Run ticks until the context ends.
func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.opts.Interval)
	defer ticker.Stop()
	defer w.release(context.WithoutCancel(ctx))

	for {
		select {
		case <-ctx.Done():
			return
		case id := <-w.queue:
			// On-demand work is done whether or not this process holds the
			// lock: somebody pressed a button on this replica and is waiting
			// for the answer on it.
			if err := w.investigateID(ctx, id, SourceManual); err != nil {
				w.logger.Warn("investigate: on-demand investigation failed", "incident", id, "error", err)
			}
		case <-ticker.C:
			started := time.Now()
			err := w.Tick(ctx)
			if err != nil {
				w.logger.Warn("investigate: tick failed", "error", err)
			}
			if w.opts.Observe != nil {
				w.opts.Observe(started, w.Held(), err)
			}
		}
	}
}

// Tick recomputes the investigations that have gone stale.
func (w *Worker) Tick(ctx context.Context) error {
	if !w.claim(ctx) {
		return nil
	}

	incidents, err := w.opts.Incidents.Incidents(ctx, incident.Filter{
		Statuses: incident.UnresolvedStatuses(),
		Limit:    maxOpenIncidents,
	})
	if err != nil {
		return err
	}

	done := 0
	for _, one := range incidents {
		if done == maxInvestigationsPerTick {
			break
		}
		if !w.stale(ctx, one) {
			continue
		}
		done++
		if _, err := w.Investigate(ctx, one, SourceWorker); err != nil {
			// One incident that cannot be investigated must not stop the
			// others: a partial answer during an outage beats no answer.
			w.logger.Warn("investigate: incident skipped", "incident", one.ID, "error", err)
		}
	}
	return nil
}

// Request asks for an incident to be investigated now.
//
// It returns false when the queue is full, which the API reports rather than
// blocking: a caller waiting on a wedged worker is a request thread doing
// exactly what this package exists to prevent.
func (w *Worker) Request(incidentID int64) bool {
	select {
	case w.queue <- incidentID:
		return true
	default:
		return false
	}
}

func (w *Worker) investigateID(ctx context.Context, id int64, source string) error {
	one, err := w.opts.Incidents.Incident(ctx, id)
	if err != nil {
		return err
	}
	_, err = w.Investigate(ctx, one, source)
	return err
}

// Investigate computes and stores one incident's investigation.
//
// The window is centred on the incident rather than on now: an incident
// declared an hour ago is investigated over the hour it happened in, not over
// the quiet hour since.
func (w *Worker) Investigate(ctx context.Context, one incident.Incident, source string) (Investigation, error) {
	window := w.windowFor(one)

	result, err := w.opts.Engine.Investigate(ctx, Request{
		IncidentID:  one.ID,
		Range:       window,
		Environment: one.Environment,
		Service:     one.Service,
		Source:      source,
		StartedAt:   one.StartedAt,
		ResolvedAt:  one.ResolvedAt,
	})
	if err != nil {
		return Investigation{}, err
	}
	return w.opts.Store.SaveInvestigation(ctx, result, result.Links())
}

// windowFor is the stretch to analyse: a lead-in before the incident started,
// so the baselines have something to compare against and the first bad event
// is inside the window rather than just before it, and everything since.
func (w *Worker) windowFor(one incident.Incident) model.TimeRange {
	// A quarter of the window as lead-in. The first bad event is routinely
	// minutes before the alert that opened the incident, and a window starting
	// at the alert would put the cause outside it.
	lead := w.opts.Window / 4
	from := one.StartedAt.Add(-lead).UTC()

	to := w.now()
	if one.ResolvedAt != nil {
		to = one.ResolvedAt.UTC()
	}
	// Never into the future: a window that ends after now reads empty buckets
	// and reports a service as having gone silent.
	if now := w.now(); to.After(now) {
		to = now
	}
	// An incident opened two minutes ago would otherwise be investigated over
	// two minutes, which is not enough for the detectors or the counts. The
	// deficit is taken from before it started rather than from after now.
	if to.Sub(from) < w.opts.Window {
		from = to.Add(-w.opts.Window)
	}
	if !to.After(from) {
		// A resolved-before-it-started row, or a clock that moved. The window
		// still has to be valid or every query below it fails.
		to = from.Add(w.opts.Window)
	}
	return model.TimeRange{From: from, To: to}
}

// stale reports whether an incident's stored investigation is old enough to
// redo.
func (w *Worker) stale(ctx context.Context, one incident.Incident) bool {
	stored, err := w.opts.Store.LatestInvestigation(ctx, one.ID)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return true
	case err != nil:
		w.logger.Warn("investigate: stored investigation unreadable", "incident", one.ID, "error", err)
		return true
	}
	return w.now().Sub(stored.ComputedAt) >= w.staleAfter(one)
}

// staleAfter is how long an incident's investigation stays current: Stale for
// a new one, and a twelfth of its age for an old one, up to maxStale. An
// incident opened ten minutes ago is changing by the minute; one open for a
// day is not, and its window — from its start until now — is a day of
// telemetry, which re-reading every five minutes is what kept ClickHouse busy
// on an instance nobody was looking at.
func (w *Worker) staleAfter(one incident.Incident) time.Duration {
	limit := max(w.opts.Stale, maxStale)
	return min(max(w.opts.Stale, w.now().Sub(one.StartedAt)/12), limit)
}

// claim takes the lock, or reports that another replica holds it.
func (w *Worker) claim(ctx context.Context) bool {
	if w.opts.Lock == nil {
		// Single-process deployments are the common case and do not need a
		// lock; the tests run here too.
		w.setHeld(true)
		return true
	}
	held, err := w.opts.Lock.Acquire(ctx)
	if err != nil {
		w.logger.Warn("investigate: lock unavailable", "error", err)
		w.setHeld(false)
		return false
	}
	w.setHeld(held)
	return held
}

func (w *Worker) release(ctx context.Context) {
	if w.opts.Lock == nil || !w.Held() {
		return
	}
	if err := w.opts.Lock.Release(ctx); err != nil {
		w.logger.Warn("investigate: lock release failed", "error", err)
	}
	w.setHeld(false)
}

// Held reports whether this process is the one computing.
func (w *Worker) Held() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.held
}

func (w *Worker) setHeld(held bool) {
	w.mu.Lock()
	w.held = held
	w.mu.Unlock()
}
