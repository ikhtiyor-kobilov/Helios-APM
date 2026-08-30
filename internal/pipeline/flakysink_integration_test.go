//go:build integration

package pipeline_test

import (
	"context"
	"errors"
	"sync"

	"github.com/helios-io/helios/internal/model"
)

// flakySink wraps a real sink with a switch that makes it fail on demand.
type flakySink struct {
	mu      sync.Mutex
	failing bool
	real    interface {
		WriteSpans(context.Context, []model.Span) error
	}
}

func (s *flakySink) fail(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = on
}

func (s *flakySink) WriteSpans(ctx context.Context, spans []model.Span) error {
	s.mu.Lock()
	failing := s.failing
	s.mu.Unlock()

	if failing {
		return errors.New("simulated clickhouse outage")
	}
	return s.real.WriteSpans(ctx, spans)
}
