package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

/*
 * The live stream is tested over a real connection: the framing, the flushing
 * and the client's own reconnection contract are the parts that break, and a
 * recorder exercises none of them.
 */

// liveStore is a store a test can change while the stream is reading it.
type liveStore struct {
	*fakeStore
	mu       sync.Mutex
	services []model.ServiceSummary
}

func (l *liveStore) Services(context.Context, model.ServiceFilter) ([]model.ServiceSummary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]model.ServiceSummary(nil), l.services...), nil
}

func (l *liveStore) set(services ...model.ServiceSummary) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.services = services
}

type liveChangeLog struct {
	mu      sync.Mutex
	changes []model.ChangeEvent
}

func (l *liveChangeLog) Changes(context.Context, model.ChangeFilter) ([]model.ChangeEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]model.ChangeEvent(nil), l.changes...), nil
}

func (l *liveChangeLog) Insert(_ context.Context, e model.ChangeEvent) (model.ChangeEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e.ID = int64(len(l.changes) + 1)
	l.changes = append(l.changes, e)
	return e, nil
}

func (l *liveChangeLog) add(events ...model.ChangeEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.changes = append(l.changes, events...)
}

// frame is one server-sent event.
type frame struct {
	name string
	id   string
	data string
}

// readFrames parses the event stream until the connection ends.
func readFrames(body io.Reader, out chan<- frame) {
	defer close(out)
	scanner := bufio.NewScanner(body)

	var current frame
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if current.name != "" {
				out <- current
			}
			current = frame{}
		case strings.HasPrefix(line, "event: "):
			current.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "id: "):
			current.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			current.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

// await waits for the next frame with the given name.
func await(t *testing.T, frames <-chan frame, name string) frame {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatalf("the stream closed before a %q frame arrived", name)
			}
			if f.name == name {
				return f
			}
		case <-deadline:
			t.Fatalf("no %q frame within five seconds", name)
		}
	}
}

func startStream(t *testing.T, store api.Store, changes api.ChangeLog, header http.Header) <-chan frame {
	t.Helper()

	srv, err := api.NewServer(api.Options{
		Store:          store,
		Changes:        changes,
		Logger:         slog.New(slog.DiscardHandler),
		Version:        "test",
		StreamInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	httpSrv := httptest.NewServer(srv)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		httpSrv.Close()
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, httpSrv.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	for key, values := range header {
		req.Header[key] = values
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", got)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("X-Accel-Buffering = %q; a buffering proxy would batch the stream", got)
	}

	frames := make(chan frame, 32)
	go readFrames(resp.Body, frames)
	return frames
}

func service(name string, calls uint64) model.ServiceSummary {
	return model.ServiceSummary{
		Name: name,
		RED:  model.NewRED(calls, 0, model.Quantiles{P99: 1}, time.Minute),
	}
}

func TestStream_OpensWithWhatTheClientNeedsToRenderNow(t *testing.T) {
	store := &liveStore{fakeStore: &fakeStore{}, services: []model.ServiceSummary{service("checkout", 100)}}
	frames := startStream(t, store, &liveChangeLog{}, nil)

	hello := await(t, frames, "hello")
	if !strings.Contains(hello.data, `"version":"test"`) {
		t.Errorf("hello = %s", hello.data)
	}

	// The first rollup arrives at once. A client that had to wait a full
	// interval would render an empty page until the first tick.
	first := await(t, frames, "services")
	if !strings.Contains(first.data, `"checkout"`) {
		t.Errorf("services = %s", first.data)
	}
}

func TestStream_SendsARollupOnlyWhenItChanged(t *testing.T) {
	// A console on a wall display would otherwise receive an identical payload
	// every ten seconds, and a reader could not tell live from frozen.
	store := &liveStore{fakeStore: &fakeStore{}, services: []model.ServiceSummary{service("checkout", 100)}}
	frames := startStream(t, store, nil, nil)

	await(t, frames, "services")

	select {
	case f := <-frames:
		if f.name == "services" {
			t.Fatalf("an unchanged rollup was sent again: %s", f.data)
		}
	case <-time.After(150 * time.Millisecond):
		// Several intervals passed with nothing repeated, which is the point.
	}

	store.set(service("checkout", 200))
	next := await(t, frames, "services")
	if !strings.Contains(next.data, `"calls":200`) {
		t.Errorf("the changed rollup was not sent: %s", next.data)
	}
}

func TestStream_DeliversADeployAsItLands(t *testing.T) {
	store := &liveStore{fakeStore: &fakeStore{}, services: []model.ServiceSummary{service("checkout", 100)}}
	log := &liveChangeLog{}
	frames := startStream(t, store, log, nil)

	await(t, frames, "services")

	log.add(model.ChangeEvent{
		ID: 7, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.1",
		OccurredAt: time.Now().UTC(),
	})

	delivered := await(t, frames, "changes")
	if !strings.Contains(delivered.data, "v2.4.1") {
		t.Errorf("changes = %s", delivered.data)
	}
	// The id is what a browser sends back as Last-Event-ID on reconnect.
	if delivered.id != "7" {
		t.Errorf("id = %q, want the highest change id", delivered.id)
	}

	var payload struct {
		Changes []model.ChangeEvent `json:"changes"`
	}
	if err := json.Unmarshal([]byte(delivered.data), &payload); err != nil {
		t.Fatalf("decode changes: %v", err)
	}
	if len(payload.Changes) != 1 || payload.Changes[0].ID != 7 {
		t.Fatalf("changes = %+v", payload.Changes)
	}

	// The same change is not delivered twice.
	select {
	case f := <-frames:
		if f.name == "changes" {
			t.Errorf("a change was delivered twice: %s", f.data)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func TestStream_HonoursLastEventID(t *testing.T) {
	// A browser reconnects with the last id it saw. Without honouring it, every
	// dropped connection would replay an hour of deploys as though they had
	// just happened.
	store := &liveStore{fakeStore: &fakeStore{}, services: []model.ServiceSummary{service("checkout", 100)}}
	log := &liveChangeLog{}
	log.add(
		model.ChangeEvent{ID: 5, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.0", OccurredAt: time.Now().UTC()},
		model.ChangeEvent{ID: 9, Kind: model.ChangeDeploy, Service: "payment", Version: "v2.4.1", OccurredAt: time.Now().UTC()},
	)

	frames := startStream(t, store, log, http.Header{"Last-Event-Id": []string{"5"}})

	delivered := await(t, frames, "changes")
	if strings.Contains(delivered.data, "v2.4.0") {
		t.Errorf("a change the client already had was replayed: %s", delivered.data)
	}
	if !strings.Contains(delivered.data, "v2.4.1") {
		t.Errorf("the newer change was not delivered: %s", delivered.data)
	}
}

func TestStream_WithoutAChangeLogStillStreamsTheRollup(t *testing.T) {
	store := &liveStore{fakeStore: &fakeStore{}, services: []model.ServiceSummary{service("checkout", 100)}}
	frames := startStream(t, store, nil, nil)

	hello := await(t, frames, "hello")
	if !strings.Contains(hello.data, `"changes":false`) {
		t.Errorf("hello = %s; a client should know the change channel is absent", hello.data)
	}
	await(t, frames, "services")
}
