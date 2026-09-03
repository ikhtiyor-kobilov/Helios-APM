package api_test

import (
	"context"
	"sync"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// The in-memory halves of an SLO: the promises, and the counts that judge them.
// They are separate fakes because the real ones are separate stores — the
// definition is control-plane data and the counts are telemetry.

type memorySLOs struct {
	mu         sync.Mutex
	next       int64
	objectives map[int64]slo.Objective
}

func newMemorySLOs() *memorySLOs {
	return &memorySLOs{objectives: map[int64]slo.Objective{}}
}

func (m *memorySLOs) SLOs(context.Context) ([]slo.Objective, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]slo.Objective, 0, len(m.objectives))
	for _, objective := range m.objectives {
		out = append(out, objective)
	}
	return out, nil
}

func (m *memorySLOs) SLO(_ context.Context, id int64) (slo.Objective, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	objective, ok := m.objectives[id]
	if !ok {
		return slo.Objective{}, model.ErrNotFound
	}
	return objective, nil
}

func (m *memorySLOs) SaveSLO(_ context.Context, objective slo.Objective) (slo.Objective, error) {
	if err := objective.Validate(); err != nil {
		return slo.Objective{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if objective.ID == 0 {
		m.next++
		objective.ID = m.next
	}
	m.objectives[objective.ID] = objective
	return objective, nil
}

func (m *memorySLOs) DeleteSLO(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objectives[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.objectives, id)
	return nil
}

func (m *memorySLOs) seed(objective slo.Objective) slo.Objective {
	saved, _ := m.SaveSLO(context.Background(), objective)
	return saved
}

type memorySLI struct {
	// counts is what any window answers with, so a test states the SLI once.
	counts slo.Counts
	// recent overrides the last hour, which is the window a projection uses.
	recent  *slo.Counts
	buckets []slo.Bucket
	windows []time.Duration
}

func newMemorySLI() *memorySLI {
	return &memorySLI{counts: slo.Counts{Total: 100_000, Good: 100_000}}
}

func (m *memorySLI) SLIWindow(_ context.Context, _ slo.Objective, from, to time.Time) (slo.Counts, error) {
	width := to.Sub(from)
	m.windows = append(m.windows, width)
	if m.recent != nil && width <= time.Hour {
		return *m.recent, nil
	}
	return m.counts, nil
}

func (m *memorySLI) SLIBuckets(context.Context, slo.Objective, time.Time, time.Time, time.Duration) ([]slo.Bucket, error) {
	return m.buckets, nil
}
