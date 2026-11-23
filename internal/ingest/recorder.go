package ingest

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/otlp"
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
	sink        Sink
	registry    ServiceRegistry
	provisioner Provisioner
	logger      *slog.Logger
	now         func() time.Time
	maxKeys     int
	interval    time.Duration

	mu      sync.Mutex
	pending map[aggKey]*Event
	// seen is the discovery half: which services sent something, and when they
	// were last heard from. It rides this buffer rather than opening a second
	// one because it is the same fact the counters already carry — telemetry
	// arrived under this name — and the ingest path should pay for it once.
	seen map[otlp.ServiceRef]sighting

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

// ServiceRegistry is the control plane's record of which services exist.
//
// The registry pairs what telemetry discovered with what a person later fills
// in — display name, tier, owning team — so the discovery half has to be
// written by whatever sees the telemetry first, which is the collector.
type ServiceRegistry interface {
	// ObserveService records the sighting and reports whether this service is
	// still waiting for its default protection. The flag rides the write that
	// was happening anyway: asking separately would be a second query per
	// service per flush, for an answer that is false for every service but the
	// newest one.
	ObserveService(ctx context.Context, service, environment, namespace string, at time.Time) (needsDefaults bool, err error)
}

// Provisioner gives a newly discovered service the objective and rules a
// careful operator would have written. See internal/provision.
type Provisioner interface {
	ProvisionDefaults(ctx context.Context, service, environment string, at time.Time) error
}

// RecorderOptions configures a Recorder.
type RecorderOptions struct {
	Sink Sink
	// Registry is optional: a collector running without a control plane has
	// nowhere to record a sighting, and still counts outcomes in memory.
	Registry ServiceRegistry
	// Provisioner is optional in the same way, and off entirely when the
	// operator has said they want no automatic rules.
	Provisioner Provisioner
	Logger      *slog.Logger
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
	// flushTimeoutFactor bounds one timed flush at this many intervals. Past
	// that the next flush is already late, and its sightings are newer.
	flushTimeoutFactor = 3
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
		sink:        opts.Sink,
		registry:    opts.Registry,
		provisioner: opts.Provisioner,
		logger:      opts.Logger,
		now:         func() time.Time { return opts.Now().UTC() },
		maxKeys:     opts.MaxKeys,
		interval:    opts.FlushInterval,
		pending:     make(map[aggKey]*Event, opts.MaxKeys),
		seen:        make(map[otlp.ServiceRef]sighting, opts.MaxKeys),
		stop:        make(chan struct{}),
	}
	if r.sink != nil || r.registry != nil {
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
			// Bounded: a store whose connection went quiet would otherwise hold
			// this loop forever, and every later sighting with it.
			ctx, cancel := context.WithTimeout(context.Background(), flushTimeoutFactor*r.interval)
			r.flush(ctx)
			cancel()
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
func (r *Recorder) IngestAccepted(keyPrefix string, signal otlp.Signal, services []otlp.ServiceRef, records int) {
	if len(services) == 0 {
		r.Record(Event{KeyPrefix: keyPrefix, Outcome: OutcomeAccepted, Count: int64(records)})
		return
	}
	for _, service := range services {
		// The counters are keyed by name alone: what onboarding asks is
		// whether anything arrived under this name, and a key that sends from
		// two environments is still one key sending.
		r.Record(Event{KeyPrefix: keyPrefix, Service: service.Name, Outcome: OutcomeAccepted, Count: 1})
		r.observe(service, signal == otlp.SignalTraces)
	}
}

// sighting is what one flush learned about one service.
type sighting struct {
	at time.Time
	// spans is whether any of it was traces. A service is protected by
	// request objectives only once it has sent a request; metrics and logs
	// alone come from hosts, databases and sidecars as often as from services.
	spans bool
	// namespace is the service.namespace any of it carried. Kept beside the
	// sighting rather than in its key: a service whose traces say "shop" and
	// whose host metrics say nothing is one service in one application.
	namespace string
}

// observe notes a sighting for the registry, at the grain the registry is
// keyed at: one row per service per environment.
func (r *Recorder) observe(service otlp.ServiceRef, spans bool) {
	if r.registry == nil || service.Name == "" {
		return
	}
	at := r.now()
	namespace := service.Namespace
	service.Namespace = ""

	r.mu.Lock()
	defer r.mu.Unlock()
	was, ok := r.seen[service]
	if !ok && len(r.seen) >= r.maxKeys {
		r.logger.Warn("service sightings are full; one was not recorded",
			"service", service.Name, "environment", service.Environment, "services", len(r.seen))
		return
	}
	if namespace == "" {
		namespace = was.namespace
	}
	r.seen[service] = sighting{at: at, spans: was.spans || spans, namespace: namespace}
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
	if len(r.pending) == 0 && len(r.seen) == 0 {
		r.mu.Unlock()
		return nil
	}
	events := make([]Event, 0, len(r.pending))
	for _, ev := range r.pending {
		events = append(events, *ev)
	}
	seen := r.seen
	// Cleared before the write: a store that is down must not make the buffer
	// grow without bound, and these are counters, not evidence.
	r.pending = make(map[aggKey]*Event, r.maxKeys)
	r.seen = make(map[otlp.ServiceRef]sighting, r.maxKeys)
	r.mu.Unlock()

	err := r.flushSightings(ctx, seen)
	if r.sink == nil || len(events) == 0 {
		return err
	}
	if sinkErr := r.sink.RecordIngest(ctx, events); sinkErr != nil {
		r.logger.Warn("ingest counters could not be stored", "events", len(events), "error", sinkErr)
		return sinkErr
	}
	return err
}

// flushSightings writes the discovery half. A failure is logged and returned
// but does not hold back the counters: the two halves answer different
// questions, and a registry that is down should not also hide why spans are
// being refused.
func (r *Recorder) flushSightings(ctx context.Context, seen map[otlp.ServiceRef]sighting) error {
	if r.registry == nil || len(seen) == 0 {
		return nil
	}
	var err error
	for service, sight := range seen {
		at := sight.at
		needsDefaults, observeErr := r.registry.ObserveService(ctx, service.Name, service.Environment, sight.namespace, at)
		if observeErr != nil {
			r.logger.Warn("a service sighting could not be stored",
				"service", service.Name, "environment", service.Environment, "error", observeErr)
			err = observeErr
			continue
		}
		// Seen but not yet sent a span: the registry still answers
		// needsDefaults on the flush that carries its first one.
		if !needsDefaults || !sight.spans || r.provisioner == nil {
			continue
		}
		// Not returned as the flush's error. Provisioning is the least
		// important thing happening here, it is retried on the next sighting
		// ten seconds later, and a control plane that refuses this write must
		// not also cost the instance its ingest counters.
		if provisionErr := r.provisioner.ProvisionDefaults(ctx, service.Name, service.Environment, at); provisionErr != nil {
			r.logger.Warn("a newly discovered service could not be given its default protection",
				"service", service.Name, "environment", service.Environment, "error", provisionErr)
		}
	}
	return err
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
