package ingest_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/otlp"
)

type fakeSink struct {
	mu     sync.Mutex
	events []ingest.Event
	err    error
}

func (f *fakeSink) RecordIngest(_ context.Context, events []ingest.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, events...)
	return nil
}

func (f *fakeSink) all() []ingest.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ingest.Event(nil), f.events...)
}

func newRecorder(t *testing.T, sink ingest.Sink) *ingest.Recorder {
	t.Helper()
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour, // the tests flush explicitly
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })
	return r
}

func TestRecorderAggregatesByKeyServiceAndOutcome(t *testing.T) {
	sink := &fakeSink{}
	r := newRecorder(t, sink)

	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout"}, {Name: "cart"}}, 2)
	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout"}}, 1)
	r.IngestRejected("abcd1234", "malformed OTLP payload")

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	events := sink.all()
	if len(events) != 3 {
		t.Fatalf("got %d rows, want 3: checkout, cart, the rejection, and nothing else", len(events))
	}
	counts := map[string]int64{}
	for _, ev := range events {
		counts[string(ev.Outcome)+"/"+ev.Service] += ev.Count
	}
	if counts["accepted/checkout"] != 2 {
		t.Errorf("checkout accepted = %d, want the two requests folded into one row", counts["accepted/checkout"])
	}
	if counts["accepted/cart"] != 1 {
		t.Errorf("cart accepted = %d, want 1", counts["accepted/cart"])
	}
	if counts["payload_rejected/"] != 1 {
		t.Errorf("payload rejections = %d, want 1", counts["payload_rejected/"])
	}
}

func TestRecorderClearsAfterFlush(t *testing.T) {
	sink := &fakeSink{}
	r := newRecorder(t, sink)

	r.Record(ingest.Event{KeyPrefix: "k", Service: "s", Outcome: ingest.OutcomeAccepted, Count: 3})
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("second Flush: %v", err)
	}

	if got := len(sink.all()); got != 1 {
		t.Fatalf("wrote %d rows, want 1: a second flush must not re-send counters", got)
	}
}

func TestRecorderDropsPastItsKeyLimitRatherThanGrowing(t *testing.T) {
	sink := &fakeSink{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
		MaxKeys:       2,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	for _, service := range []string{"a", "b", "c", "d"} {
		r.Record(ingest.Event{KeyPrefix: "k", Service: service, Outcome: ingest.OutcomeAccepted})
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := len(sink.all()); got != 2 {
		t.Errorf("wrote %d rows, want the 2 the limit allows", got)
	}
}

func TestRecorderWithoutASinkIsUsable(t *testing.T) {
	r := newRecorder(t, nil)
	r.IngestAccepted("k", otlp.SignalTraces, []otlp.ServiceRef{{Name: "s"}}, 1)
	if err := r.Flush(context.Background()); err != nil {
		t.Errorf("Flush with no sink = %v, want nil: a collector without a control plane still runs", err)
	}
}

func TestRecorderFlushesOnClose(t *testing.T) {
	sink := &fakeSink{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	r.IngestRejected("k", "boom")
	if err := r.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := len(sink.all()); got != 1 {
		t.Errorf("wrote %d rows on close, want 1", got)
	}
	if err := r.Close(context.Background()); err != nil {
		t.Errorf("second Close = %v, want nil: shutdown paths run twice", err)
	}
}

// fakeRegistry stands in for the control plane's service registry.
type fakeRegistry struct {
	mu   sync.Mutex
	seen []string
	// namespaces is what each service was observed under.
	namespaces map[string]string
	// needs names the services the registry reports as not yet provisioned.
	needs map[string]bool
}

func (f *fakeRegistry) ObserveService(_ context.Context, service, environment, namespace string, at time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at.IsZero() {
		return false, errors.New("observed a service with no timestamp")
	}
	key := service + "/" + environment
	f.seen = append(f.seen, key)
	if f.namespaces == nil {
		f.namespaces = map[string]string{}
	}
	f.namespaces[key] = namespace
	return f.needs[key], nil
}

// fakeProvisioner stands in for the default protection a new service gets.
type fakeProvisioner struct {
	mu   sync.Mutex
	done []string
	err  error
}

func (f *fakeProvisioner) ProvisionDefaults(_ context.Context, service, environment string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.done = append(f.done, service+"/"+environment)
	return nil
}

func (f *fakeProvisioner) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.done...)
}

// Only a service the registry reports as unprovisioned is given defaults. A
// steady sender is seen every flush, and provisioning it every ten seconds
// would write a rule somebody deleted straight back.
func TestRecorderProvisionsOnlyTheServicesThatNeedIt(t *testing.T) {
	registry := &fakeRegistry{needs: map[string]bool{"checkout/staging": true}}
	provisioner := &fakeProvisioner{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          &fakeSink{},
		Registry:      registry,
		Provisioner:   provisioner,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{
		{Name: "checkout", Environment: "staging"},
		{Name: "cart", Environment: "production"},
	}, 2)

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	got := provisioner.all()
	if len(got) != 1 || got[0] != "checkout/staging" {
		t.Errorf("provisioned %v, want [checkout/staging]", got)
	}
}

// Provisioning is the least important thing this flush does. A control plane
// that refuses the write must not also cost the instance its ingest counters.
func TestRecorderKeepsItsCountersWhenProvisioningFails(t *testing.T) {
	registry := &fakeRegistry{needs: map[string]bool{"checkout/staging": true}}
	sink := &fakeSink{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          sink,
		Registry:      registry,
		Provisioner:   &fakeProvisioner{err: errors.New("postgres is down")},
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout", Environment: "staging"}}, 2)

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush = %v, want nil: a failed provision is not a failed flush", err)
	}
	if got := len(sink.all()); got != 1 {
		t.Errorf("wrote %d counter rows, want 1", got)
	}
}

func (f *fakeRegistry) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func TestRecorderTellsTheRegistryWhichServicesWereSeen(t *testing.T) {
	registry := &fakeRegistry{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          &fakeSink{},
		Registry:      registry,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{
		{Name: "checkout", Environment: "staging"},
		{Name: "cart", Environment: "production"},
	}, 2)
	// The same service again: a steady sender must not cost a write per batch.
	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout", Environment: "staging"}}, 1)
	// The same name in another environment is a different service.
	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 1)

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	got := registry.all()
	want := map[string]bool{"checkout/staging": true, "cart/production": true, "checkout/production": true}
	if len(got) != len(want) {
		t.Fatalf("registry was told %v, want one observation per service and environment: %v", got, want)
	}
	for _, observed := range got {
		if !want[observed] {
			t.Errorf("registry was told about %q, which nothing sent", observed)
		}
	}
}

// hangingRegistry answers only when its caller gives up: a control plane whose
// connection went quiet rather than refusing.
type hangingRegistry struct {
	mu    sync.Mutex
	calls int
}

func (h *hangingRegistry) ObserveService(ctx context.Context, _, _, _ string, _ time.Time) (bool, error) {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	<-ctx.Done()
	return false, ctx.Err()
}

func (h *hangingRegistry) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

// One write that never returns must not stop every later flush: the registry
// is what a heartbeat rule reads, so a stuck flush becomes a false "no
// telemetry" alert for every service a few minutes later.
func TestRecorderKeepsFlushingPastAWriteThatHangs(t *testing.T) {
	registry := &hangingRegistry{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Registry:      registry,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: 20 * time.Millisecond,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = r.Close(ctx)
	})

	deadline := time.Now().Add(5 * time.Second)
	for registry.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("registry was asked %d times in 5s: the first hung write stopped the flush loop", registry.count())
		}
		r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout"}}, 1)
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRecorderWithoutARegistryStillCounts(t *testing.T) {
	sink := &fakeSink{}
	r := newRecorder(t, sink)

	r.IngestAccepted("abcd1234", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout"}}, 1)

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(sink.all()) != 1 {
		t.Errorf("got %d rows, want the accepted counter: a collector with no control plane still counts", len(sink.all()))
	}
}

// A host, a database container or a sidecar reporting only metrics or logs is
// still seen — its heartbeat reads the sighting — but it has no requests, so an
// availability objective and an error-rate rule for it would watch a series
// that never arrives. Only spans make a service worth that protection.
func TestRecorderProvisionsOnlyWhatSentSpans(t *testing.T) {
	registry := &fakeRegistry{needs: map[string]bool{"postgres/production": true, "checkout/production": true}}
	provisioner := &fakeProvisioner{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          &fakeSink{},
		Registry:      registry,
		Provisioner:   provisioner,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	r.IngestAccepted("k", otlp.SignalMetrics, []otlp.ServiceRef{{Name: "postgres", Environment: "production"}}, 10)
	r.IngestAccepted("k", otlp.SignalLogs, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 3)
	r.IngestAccepted("k", otlp.SignalMetrics, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 3)
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := registry.all(); len(got) != 2 {
		t.Errorf("registry was told %v, want both sightings: silence is watched for every signal", got)
	}
	if got := provisioner.all(); len(got) != 0 {
		t.Fatalf("provisioned %v from metrics and logs alone", got)
	}

	// The first span, in a later batch, is what earns it.
	r.IngestAccepted("k", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 1)
	r.IngestAccepted("k", otlp.SignalMetrics, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 1)
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := provisioner.all(); len(got) != 1 || got[0] != "checkout/production" {
		t.Errorf("provisioned %v, want [checkout/production] once it sent a span", got)
	}
}

// A service's traces carry service.namespace and its host metrics usually do
// not. Both are one sighting of one service, filed under the namespace the
// traces gave, whichever arrived first.
func TestRecorderKeepsTheNamespaceOneSignalCarried(t *testing.T) {
	registry := &fakeRegistry{}
	r := ingest.NewRecorder(ingest.RecorderOptions{
		Sink:          &fakeSink{},
		Registry:      registry,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		FlushInterval: time.Hour,
	})
	t.Cleanup(func() { _ = r.Close(context.Background()) })

	r.IngestAccepted("k", otlp.SignalTraces, []otlp.ServiceRef{{Name: "checkout", Environment: "production", Namespace: "shop"}}, 1)
	r.IngestAccepted("k", otlp.SignalMetrics, []otlp.ServiceRef{{Name: "checkout", Environment: "production"}}, 1)

	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(registry.seen) != 1 {
		t.Fatalf("seen = %v, want one sighting", registry.seen)
	}
	if got := registry.namespaces["checkout/production"]; got != "shop" {
		t.Errorf("namespace = %q, want shop", got)
	}
}
