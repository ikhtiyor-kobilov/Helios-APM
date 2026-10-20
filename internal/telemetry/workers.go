package telemetry

import (
	"sync"
	"time"
)

// Workers is what the API process knows about its own background loops: the
// alert evaluator, the investigation worker, the deploy watcher, the weekly
// report.
//
// Each loop already logs its failures, but a log line says that something
// failed once; it does not say that the evaluator has not succeeded for
// forty minutes, which is the question a monitoring system has to be able
// to answer about itself. The numbers are this process's: with two replicas,
// one holds each lock and the other reports itself on standby, which is the
// truth about that replica rather than a gap.
type Workers struct {
	mu     sync.Mutex
	order  []string
	byName map[string]*WorkerStatus
	now    func() time.Time
}

// WorkerStatus is one loop's record in this process.
type WorkerStatus struct {
	Name string `json:"name"`
	// Leader is whether this process held the loop's lock on its last tick.
	// A standby replica's loop ticks but does no work.
	Leader         bool      `json:"leader"`
	Runs           uint64    `json:"runs"`
	Failures       uint64    `json:"failures"`
	LastRun        time.Time `json:"last_run,omitzero"`
	LastSuccess    time.Time `json:"last_success,omitzero"`
	LastDurationMS float64   `json:"last_duration_ms"`
	LastError      string    `json:"last_error,omitempty"`
}

func NewWorkers() *Workers {
	return &Workers{byName: map[string]*WorkerStatus{}, now: time.Now}
}

// Observer registers a loop and returns what it calls after each tick:
// when the tick started, whether this process held the loop's lock, and
// the tick's error. Registered up front so a loop that never ran is listed
// as never having run, rather than missing.
func (w *Workers) Observer(name string) func(started time.Time, held bool, err error) {
	w.mu.Lock()
	if _, ok := w.byName[name]; !ok {
		w.byName[name] = &WorkerStatus{Name: name}
		w.order = append(w.order, name)
	}
	w.mu.Unlock()

	return func(started time.Time, held bool, err error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		status := w.byName[name]
		status.Leader = held
		if !held {
			return
		}
		finished := w.now()
		status.Runs++
		status.LastRun = finished
		status.LastDurationMS = float64(finished.Sub(started).Microseconds()) / 1000
		if err != nil {
			status.Failures++
			status.LastError = err.Error()
			return
		}
		status.LastSuccess = finished
		status.LastError = ""
	}
}

// Snapshot is every registered loop, in registration order.
func (w *Workers) Snapshot() []WorkerStatus {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]WorkerStatus, 0, len(w.order))
	for _, name := range w.order {
		out = append(out, *w.byName[name])
	}
	return out
}
