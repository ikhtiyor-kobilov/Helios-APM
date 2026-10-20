package telemetry

import (
	"errors"
	"testing"
	"time"
)

func TestWorkers_RecordsRunsFailuresAndStandby(t *testing.T) {
	clock := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	w := NewWorkers()
	w.now = func() time.Time { return clock }

	evaluator := w.Observer("alert-evaluator")
	w.Observer("deploy-watcher") // registered, never run

	evaluator(clock.Add(-250*time.Millisecond), true, nil)
	clock = clock.Add(30 * time.Second)
	evaluator(clock.Add(-time.Second), true, errors.New("clickhouse: timeout"))

	got := w.Snapshot()
	if len(got) != 2 || got[0].Name != "alert-evaluator" || got[1].Name != "deploy-watcher" {
		t.Fatalf("snapshot = %+v, want both loops in registration order", got)
	}
	e := got[0]
	if e.Runs != 2 || e.Failures != 1 || e.LastError != "clickhouse: timeout" || !e.Leader {
		t.Fatalf("evaluator = %+v", e)
	}
	if !e.LastSuccess.Equal(clock.Add(-30*time.Second)) || !e.LastRun.Equal(clock) || e.LastDurationMS != 1000 {
		t.Fatalf("evaluator times = %+v", e)
	}
	if got[1].Runs != 0 || !got[1].LastRun.IsZero() {
		t.Fatalf("an unrun loop must read as never run: %+v", got[1])
	}

	// A standby tick changes nothing but the leader flag.
	evaluator(clock, false, nil)
	if s := w.Snapshot()[0]; s.Leader || s.Runs != 2 {
		t.Fatalf("after standby tick = %+v", s)
	}

	// A success clears the last error.
	evaluator(clock, true, nil)
	if s := w.Snapshot()[0]; s.LastError != "" || s.Runs != 3 {
		t.Fatalf("after recovery = %+v", s)
	}
}

func TestWorkers_NilSnapshotIsEmpty(t *testing.T) {
	var w *Workers
	if w.Snapshot() != nil {
		t.Fatal("a nil registry has nothing to report")
	}
}
