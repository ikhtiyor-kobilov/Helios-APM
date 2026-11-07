package api

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

/*
 * The live channel.
 *
 * Server-sent events rather than WebSockets: everything here flows one way,
 * from the store to the browser, and SSE reconnects on its own, survives a
 * proxy, and can be read with curl during an incident. A socket would buy
 * bidirectional traffic nobody needs and a reconnection loop to maintain.
 *
 * The stream polls the store on an interval and sends only what changed. A
 * console left open on a wall display would otherwise receive the same rollup
 * every ten seconds forever, and a reader would have no way to tell a live
 * system from a frozen one.
 */

const (
	// defaultStreamInterval is how often the store is polled for a change.
	defaultStreamInterval = 10 * time.Second
	// streamHeartbeat keeps proxies and load balancers from closing an idle
	// connection. It is a comment, so a client parses nothing.
	streamHeartbeat = 20 * time.Second
	// streamWindow is the trailing window the live rollup covers. Five minutes
	// is long enough to be stable and short enough to react.
	streamWindow = 5 * time.Minute
	// changeWindow is how far back the stream looks for changes it has not
	// sent yet, so a reconnect after a short outage still catches a deploy.
	changeWindow = time.Hour
)

// handleStream sends the live rollup and the change log over SSE.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) error {
	// Checked before a byte is written, so a writer that cannot stream still
	// gets a JSON error rather than a half-open connection. The access log
	// wraps the writer, which is why that wrapper forwards Flush.
	flusher, ok := w.(http.Flusher)
	if !ok {
		return fmt.Errorf("api: the stream needs a response writer that can flush")
	}
	control := http.NewResponseController(w)

	env := r.URL.Query().Get("env")

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// nginx buffers a response by default, which would turn a live stream into
	// one batch delivered at disconnect.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// The API's write timeout applies to every other response and would cut
	// this one off mid-incident. A stream is exactly the request that is
	// supposed to stay open, so its deadline is cleared here rather than the
	// timeout being weakened for every endpoint.
	if err := control.SetWriteDeadline(time.Time{}); err != nil {
		s.logger.Debug("stream: write deadline could not be cleared", "error", err)
	}

	out := &sse{w: w, flusher: flusher}
	state := &streamState{lastChangeID: lastEventID(r), noChanges: !principal(r).CanSeeSection(auth.SectionChanges)}
	// Resolved once: the stream outlives many ticks, and re-reading the scope
	// on each of them would put a control-plane query on a timer.
	allowed := principal(r).AllowedServices()

	out.event("hello", "", map[string]any{
		"version":          s.version,
		"now":              s.now(),
		"interval_seconds": int(s.streamInterval().Seconds()),
		"changes":          s.changes != nil,
	})

	// Send the current state at once: a client that had to wait a full
	// interval for its first frame would render an empty page for ten seconds.
	s.publish(r.Context(), out, state, env, allowed)

	ticker := time.NewTicker(s.streamInterval())
	defer ticker.Stop()
	beat := time.NewTicker(streamHeartbeat)
	defer beat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-ticker.C:
			s.publish(r.Context(), out, state, env, allowed)
		case <-beat.C:
			out.comment("heartbeat")
		}
	}
}

// streamState is what this connection has already been told, so the next tick
// can send only the difference.
type streamState struct {
	// noChanges is an account not shown the changes section.
	noChanges      bool
	servicesDigest uint64
	lastChangeID   int64
}

func (s *Server) streamInterval() time.Duration {
	if s.streamEvery > 0 {
		return s.streamEvery
	}
	return defaultStreamInterval
}

// publish sends whatever has changed since the last tick.
//
// A store failure is logged and reported to the client as a warning rather
// than ending the stream: ClickHouse being briefly unavailable should not
// disconnect every console in the building, and a silent stream would look
// alive while going stale.
func (s *Server) publish(ctx context.Context, out *sse, state *streamState, env string, allowed []string) {
	now := s.now()
	window := model.TimeRange{From: now.Add(-streamWindow), To: now}

	services, err := s.store.Services(ctx, model.ServiceFilter{
		Range: window, Environment: env, AllowedServices: allowed,
	})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.logger.Warn("stream: services unavailable", "error", err)
		out.event("warning", "", map[string]string{"message": "the rollup could not be read"})
	} else {
		if services == nil {
			services = []model.ServiceSummary{}
		}
		// The digest covers the rollup and not the window: the window moves on
		// every tick by definition, and hashing it would make every payload
		// look new and defeat the whole point of sending only differences.
		if digest, changed := digestOf(services, state.servicesDigest); changed {
			state.servicesDigest = digest
			out.event("services", "", struct {
				Range    model.TimeRange        `json:"range"`
				Services []model.ServiceSummary `json:"services"`
			}{window, services})
		}
	}

	if s.changes == nil || state.noChanges {
		return
	}

	changes, err := s.changes.Changes(ctx, model.ChangeFilter{
		Range:       model.TimeRange{From: now.Add(-changeWindow), To: now.Add(time.Minute)},
		Environment: env,
	})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.logger.Warn("stream: change log unavailable", "error", err)
		return
	}

	fresh := make([]model.ChangeEvent, 0, len(changes))
	highest := state.lastChangeID
	for _, change := range changes {
		if change.ID > state.lastChangeID {
			fresh = append(fresh, change)
		}
		if change.ID > highest {
			highest = change.ID
		}
	}
	if len(fresh) == 0 {
		return
	}
	state.lastChangeID = highest

	// The id is the highest change sent. A browser returns it as
	// Last-Event-ID when it reconnects, so a deploy that landed during a
	// dropped connection is delivered once rather than twice or never.
	out.event("changes", strconv.FormatInt(highest, 10), struct {
		Changes []model.ChangeEvent `json:"changes"`
	}{fresh})
}

// lastEventID reads what the client says it already has.
func lastEventID(r *http.Request) int64 {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("last_event_id")
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}

// digestOf reports whether a payload differs from what was last sent.
func digestOf(payload any, previous uint64) (uint64, bool) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		// An unencodable payload will fail in the writer too; treat it as
		// changed and let that path report it.
		return previous, true
	}
	h := fnv.New64a()
	_, _ = h.Write(encoded)
	digest := h.Sum64()
	return digest, digest != previous
}

// sse writes the event-stream framing.
type sse struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func (s *sse) event(name, id string, payload any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if id != "" {
		fmt.Fprintf(s.w, "id: %s\n", id)
	}
	// The payload is JSON on one line, so no data continuation is needed.
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, encoded)
	s.flusher.Flush()
}

func (s *sse) comment(text string) {
	fmt.Fprintf(s.w, ": %s\n\n", text)
	s.flusher.Flush()
}
