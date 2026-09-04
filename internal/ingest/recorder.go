package ingest

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Recorder aggregates ingest outcomes in memory and flushes them on a timer.
//
// The audit log's buffer falls back to a synchronous write when it is full,
// because losing evidence of an administrative action is not acceptable. This
// buffer does the opposite: when it is full it drops, and says so in the log.
// The difference is what the data is for — these are counters that tell a
// newcomer why their spans are not arriving, and blocking the ingest path to
// record one would trade the telemetry itself for the explanation of its
// absence.
type Recorder struct {
	sink     Sink
	logger   *slog.Logger
	now      func() time.Time
	maxKeys  int
	interval time.Duration

	mu      sync.Mutex
	pending map[aggKey]*Event

	stop     chan struct{}
	wg       sync.WaitGroup
	closeOne sync.Once
}

// aggKey is the grain the counters are kept at: one row per key, service and
// outcome. Time is not part of it — last_at carries that — so a service
// sending steadily costs one row, not one per flush.
type aggKey struct {
	keyPrefix string
	service   string
	outcome   Outcome
}

// RecorderOptions configures a Recorder.
type RecorderOptions struct {
	Sink   Sink
	Logger *slog.Logger
	// FlushInterval is how long an event may sit in memory. Ten seconds is
	// short enough that the quick setup panel feels live and long enough that
	// a busy collector writes a handful of rows a minute.
	FlushInterval time.Duration
	// MaxKeys bounds the aggregation map. A malformed agent sending a new
	// service name per request would otherwise turn a counter into a leak.
	MaxKeys int
	Now     func() time.Time
}

const (
	defaultFlushInterval = 10 * time.Second
	defaultMaxKeys       = 512
)

// NewRecorder starts the flush loop. Close stops it and writes what is left.
func NewRecorder(opts RecorderOptions) *Recorder {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = defaultFlushInterval
	}
	if opts.MaxKeys <= 0 {
		opts.MaxKeys = defaultMaxKeys
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	r := &Recorder{
		sink:     opts.Sink,
		logger:   opts.Logger,
		now:      func() time.Time { return opts.Now().UTC() },
		maxKeys:  opts.MaxKeys,
		interval: opts.FlushInterval,
		pending:  make(map[aggKey]*Event, opts.MaxKeys),
		stop:     make(chan struct{}),
	}
	if r.sink != nil {
		r.wg.Add(1)
		go r.loop()
	}
	return r
}

func (r *Recorder) loop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			r.flush(context.Background())
		case <-r.stop:
			return
		}
	}
}

// Record adds one observation. It never blocks on the store.
func (r *Recorder) Record(ev Event) {
	if r == nil || ev.Outcome == "" {
		return
	}
	if ev.Count <= 0 {
		ev.Count = 1
	}
	if ev.At.IsZero() {
		ev.At = r.now()
	}

	key := aggKey{keyPrefix: ev.KeyPrefix, service: ev.Service, outcome: ev.Outcome}

	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.pending[key]; ok {
		existing.Count += ev.Count
		if ev.At.After(existing.At) {
			existing.At = ev.At
		}
		if ev.Detail != "" {
			existing.Detail = ev.Detail
		}
		return
	}
	if len(r.pending) >= r.maxKeys {
		// Dropped rather than flushed inline: a flush holds this lock, and the
		// caller is on the ingest path.
		r.logger.Warn("ingest counters are full; an outcome was not recorded",
			"outcome", ev.Outcome, "service", ev.Service, "keys", len(r.pending))
		return
	}
	copied := ev
	r.pending[key] = &copied
}

// IngestAccepted is the otlp receiver's callback for a request that decoded.
//
// One event per service named in the payload: a single OTLP request may carry
// resource spans from several services, and attributing them all to the first
// one would make the wizard's "arrived under a different name" answer wrong.
func (r *Recorder) IngestAccepted(keyPrefix string, services []string, records int) {
	if len(services) == 0 {
		r.Record(Event{KeyPrefix: keyPrefix, Outcome: OutcomeAccepted, Count: int64(records)})
		return
	}
	for _, service := range services {
		r.Record(Event{KeyPrefix: keyPrefix, Service: service, Outcome: OutcomeAccepted, Count: 1})
	}
}

// IngestRejected is the receiver's callback for a payload it could not use.
func (r *Recorder) IngestRejected(keyPrefix, detail string) {
	r.Record(Event{KeyPrefix: keyPrefix, Outcome: OutcomePayloadRejected, Count: 1, Detail: detail})
}

// Flush writes what is buffered. It is exported so a test does not have to
// wait for a tick, and so shutdown can drain deterministically.
func (r *Recorder) Flush(ctx context.Context) error { return r.flush(ctx) }

func (r *Recorder) flush(ctx context.Context) error {
	r.mu.Lock()
	if len(r.pending) == 0 {
		r.mu.Unlock()
		return nil
	}
	events := make([]Event, 0, len(r.pending))
	for _, ev := range r.pending {
		events = append(events, *ev)
	}
	// Cleared before the write: a store that is down must not make the buffer
	// grow without bound, and these are counters, not evidence.
	r.pending = make(map[aggKey]*Event, r.maxKeys)
	r.mu.Unlock()

	if r.sink == nil {
		return nil
	}
	if err := r.sink.RecordIngest(ctx, events); err != nil {
		r.logger.Warn("ingest counters could not be stored", "events", len(events), "error", err)
		return err
	}
	return nil
}

// Close stops the loop and flushes the remainder.
func (r *Recorder) Close(ctx context.Context) error {
	var err error
	r.closeOne.Do(func() {
		close(r.stop)
		r.wg.Wait()
		err = r.flush(ctx)
	})
	return err
}
