package investigate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

type fakeLock struct {
	held     bool
	released bool
	err      error
}

func (l *fakeLock) Acquire(context.Context) (bool, error) { return l.held, l.err }
func (l *fakeLock) Release(context.Context) error         { l.released = true; return nil }

func openIncident(id int64) incident.Incident {
	return incident.Incident{
		ID: id, Title: "payment latency", Status: incident.StatusOpen,
		Severity: incident.SeverityCritical, Service: "payment", Environment: "production",
		StartedAt: origin,
	}
}

func newWorker(t *testing.T, store *fakeInvestigationStore, incidents *fakeIncidents, opts ...func(*WorkerOptions)) *Worker {
	t.Helper()
	options := WorkerOptions{
		Engine:    newEngine(t, cascadeStore()),
		Store:     store,
		Incidents: incidents,
		Now:       func() time.Time { return origin.Add(10 * time.Minute) },
	}
	for _, apply := range opts {
		apply(&options)
	}
	worker, err := NewWorker(options)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return worker
}

func TestNewWorkerRequiresItsParts(t *testing.T) {
	if _, err := NewWorker(WorkerOptions{}); err == nil {
		t.Fatal("a worker with no engine was accepted")
	}
}

func TestWorkerTickInvestigatesOpenIncidents(t *testing.T) {
	store := newFakeInvestigationStore()
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1), openIncident(2)}}

	worker := newWorker(t, store, incidents)
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 2 {
		t.Fatalf("%d investigations saved, want one per open incident", len(store.saved))
	}
	if len(store.links[0]) == 0 {
		t.Fatal("an investigation was saved with no links, so no cross-incident question can find it")
	}
}

// An instance with fifty open incidents must not recompute all fifty every
// minute.
func TestWorkerSkipsFreshInvestigations(t *testing.T) {
	store := newFakeInvestigationStore()
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1)}}
	worker := newWorker(t, store, incidents)

	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("%d investigations for one incident inside the stale window", len(store.saved))
	}
}

func TestWorkerRecomputesOnceStale(t *testing.T) {
	store := newFakeInvestigationStore()
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1)}}

	now := origin.Add(10 * time.Minute)
	worker := newWorker(t, store, incidents, func(o *WorkerOptions) {
		o.Stale = time.Minute
		o.Now = func() time.Time { return now }
	})

	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	now = now.Add(5 * time.Minute)
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 2 {
		t.Fatalf("%d investigations, want a recompute once the first went stale", len(store.saved))
	}
}

// One incident that cannot be investigated must not stop the others: a partial
// answer during an outage beats no answer.
func TestWorkerContinuesPastAFailure(t *testing.T) {
	store := newFakeInvestigationStore()
	store.saveErr = errUnavailable
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1), openIncident(2)}}

	worker := newWorker(t, store, incidents)
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick returned an error for a per-incident failure: %v", err)
	}
}

func TestWorkerRespectsTheLock(t *testing.T) {
	store := newFakeInvestigationStore()
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1)}}
	lock := &fakeLock{held: false}

	worker := newWorker(t, store, incidents, func(o *WorkerOptions) { o.Lock = lock })
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 0 {
		t.Fatal("a replica that does not hold the lock computed anyway")
	}
	if worker.Held() {
		t.Fatal("the worker reports holding a lock it did not take")
	}

	lock.held = true
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 1 || !worker.Held() {
		t.Fatal("the replica holding the lock did not compute")
	}
}

// A full queue drops the request and says so, rather than growing without
// limit while something is wedged.
func TestWorkerRequestQueueIsBounded(t *testing.T) {
	worker := newWorker(t, newFakeInvestigationStore(), &fakeIncidents{}, func(o *WorkerOptions) {
		o.QueueSize = 2
	})
	if !worker.Request(1) || !worker.Request(2) {
		t.Fatal("the queue refused work it had room for")
	}
	if worker.Request(3) {
		t.Fatal("a full queue accepted more work")
	}
}

// The window is centred on the incident, not on now: an incident an hour old
// is investigated over the hour it happened in.
func TestWorkerWindowLeadsTheIncident(t *testing.T) {
	worker := newWorker(t, newFakeInvestigationStore(), &fakeIncidents{})
	one := openIncident(1)

	got := worker.windowFor(one)
	if !got.From.Before(one.StartedAt) {
		t.Fatalf("window starts at %s, at or after the incident's own start: the first bad event is usually before it", got.From)
	}
	if got.Duration() < defaultWindow {
		t.Fatalf("window is %s, want at least %s", got.Duration(), defaultWindow)
	}

	// A resolved incident's window ends when it ended.
	resolved := origin.Add(20 * time.Minute)
	one.ResolvedAt = &resolved
	if got := worker.windowFor(one); got.To.After(worker.now()) {
		t.Fatalf("window ends at %s, in the future", got.To)
	}
}

func TestWorkerRunStops(t *testing.T) {
	store := newFakeInvestigationStore()
	incidents := &fakeIncidents{incidents: []incident.Incident{openIncident(1)}}
	lock := &fakeLock{held: true}
	worker := newWorker(t, store, incidents, func(o *WorkerOptions) {
		o.Interval = time.Millisecond
		o.Lock = lock
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { worker.Run(ctx); close(done) }()

	// Give it a tick or two, then stop.
	deadline := time.After(2 * time.Second)
	for store.savedCount() == 0 {
		select {
		case <-deadline:
			cancel()
			t.Fatal("the worker never computed anything")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return when its context ended")
	}
	if !lock.released {
		t.Fatal("the lock was not released on shutdown")
	}
}

func TestWorkerInvestigateStoresTheHeadline(t *testing.T) {
	store := newFakeInvestigationStore()
	worker := newWorker(t, store, &fakeIncidents{})

	saved, err := worker.Investigate(context.Background(), openIncident(9), SourceManual)
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if saved.IncidentID != 9 || saved.Source != SourceManual {
		t.Fatalf("%#v", saved)
	}
	if saved.RootComponent() == "" {
		t.Fatal("no root component was stored, so a list of incidents cannot show one")
	}
	if saved.FirstBadAt() == nil {
		t.Fatal("no first bad moment was stored")
	}
}

func TestLatestInvestigationIsNotFoundBeforeOneExists(t *testing.T) {
	store := newFakeInvestigationStore()
	if _, err := store.LatestInvestigation(context.Background(), 1); err == nil {
		t.Fatal("a missing investigation was reported as present")
	} else if !strings.Contains(err.Error(), model.ErrNotFound.Error()) {
		t.Fatalf("error = %v, want a not-found", err)
	}
}

// An incident that has been open for a day changes slowly, and re-reading a
// day of telemetry for it every five minutes was what kept ClickHouse busy
// on an instance nobody was looking at. Its investigation goes stale in
// proportion to its age.
func TestWorkerRevisitsAnOldIncidentLessOften(t *testing.T) {
	now := origin.Add(24 * time.Hour)
	old := openIncident(1) // started at origin: a day ago
	store := newFakeInvestigationStore()
	store.latest[1] = Investigation{IncidentID: 1, ComputedAt: now.Add(-30 * time.Minute)}
	incidents := &fakeIncidents{incidents: []incident.Incident{old}}
	worker := newWorker(t, store, incidents, func(o *WorkerOptions) { o.Now = func() time.Time { return now } })

	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 0 {
		t.Fatalf("a day-old incident investigated half an hour ago was redone")
	}

	store.latest[1] = Investigation{IncidentID: 1, ComputedAt: now.Add(-3 * time.Hour)}
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("a day-old incident last investigated three hours ago was not redone")
	}
}

// Fifty incidents going stale together were fifty investigations in one
// tick — a burst every five minutes. A tick does a bounded share, and the
// rest follow on the next ones.
func TestWorkerBoundsTheWorkOfOneTick(t *testing.T) {
	store := newFakeInvestigationStore()
	var open []incident.Incident
	for id := int64(1); id <= 25; id++ {
		open = append(open, openIncident(id))
	}
	worker := newWorker(t, store, &fakeIncidents{incidents: open})

	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != maxInvestigationsPerTick {
		t.Fatalf("one tick investigated %d incidents, want %d", len(store.saved), maxInvestigationsPerTick)
	}
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(store.saved) != 2*maxInvestigationsPerTick {
		t.Fatalf("the second tick did not pick up where the first stopped: %d", len(store.saved))
	}
}
