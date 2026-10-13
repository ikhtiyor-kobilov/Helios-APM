package slo

import (
	"context"
	"time"
)

// WindowReader counts one window for one objective.
type WindowReader interface {
	SLIWindow(ctx context.Context, objective Objective, from, to time.Time) (Counts, error)
}

// MultiWindowReader counts several windows ending at now in one read. The
// span store implements it; a reader that does not is asked window by window.
type MultiWindowReader interface {
	SLIWindows(ctx context.Context, objective Objective, now time.Time, windows []time.Duration) (map[time.Duration]Counts, error)
}

// ReadWindows counts every window ending at now, in one read where the
// reader can and one per window where it cannot. The burn evaluator and the
// SLO list both need several windows of every objective, and at an estate's
// scale the difference is thousands of queries a minute.
func ReadWindows(ctx context.Context, r WindowReader, objective Objective, now time.Time, windows []time.Duration) (map[time.Duration]Counts, error) {
	if multi, ok := r.(MultiWindowReader); ok {
		return multi.SLIWindows(ctx, objective, now, windows)
	}
	out := make(map[time.Duration]Counts, len(windows))
	for _, window := range windows {
		if _, done := out[window]; done {
			continue
		}
		counts, err := r.SLIWindow(ctx, objective, now.Add(-window), now)
		if err != nil {
			return nil, err
		}
		out[window] = counts
	}
	return out, nil
}

// ManyWindowReader counts several windows ending at now for many objectives
// in as few reads as the store can manage — one per kind of subject.
type ManyWindowReader interface {
	SLIWindowsMany(ctx context.Context, objectives []Objective, now time.Time, windows []time.Duration) (map[int64]map[time.Duration]Counts, error)
}

// ReadWindowsMany counts, for every objective, each of windows and its own
// window, ending at now. With a ManyWindowReader that is one read for the
// lot; otherwise one ReadWindows per objective. An objective whose read
// failed is absent from the result rather than failing the others.
func ReadWindowsMany(ctx context.Context, r WindowReader, objectives []Objective, now time.Time, windows []time.Duration) map[int64]map[time.Duration]Counts {
	if many, ok := r.(ManyWindowReader); ok {
		if got, err := many.SLIWindowsMany(ctx, objectives, now, windows); err == nil {
			return got
		}
	}
	out := make(map[int64]map[time.Duration]Counts, len(objectives))
	for _, objective := range objectives {
		got, err := ReadWindows(ctx, r, objective, now, append(append([]time.Duration{}, windows...), objective.Window()))
		if err == nil {
			out[objective.ID] = got
		}
	}
	return out
}
