package api

import (
	"context"
	"net/http"
	"time"

	"github.com/helios-io/helios/internal/intelligence/leak"
	"github.com/helios-io/helios/internal/model"
)

// heapReader is what a store offers when it can read heap floors. Optional,
// like databaseNamer: a store without it answers the memory route with no
// instances rather than an error, and the console shows nothing to judge.
type heapReader interface {
	HeapFloors(ctx context.Context, f model.HeapFilter) ([]model.HeapSeries, error)
}

// heapBuckets is how many floors the window is cut into: enough for a line to
// have a shape, few enough that each bucket spans several collections.
const heapBuckets = 40

// memoryVerdict is one process's heap floors and what they say.
type memoryVerdict struct {
	model.HeapSeries
	Verdict           leak.Verdict `json:"verdict"`
	SlopeBytesPerHour float64      `json:"slope_bytes_per_hour"`
	Growth            float64      `json:"growth"`
	Fit               float64      `json:"fit"`
	ExhaustedAt       *time.Time   `json:"exhausted_at,omitempty"`
}

// handleServiceMemory judges whether each of a service's processes is
// leaking: its heap's floor — the lowest it gets between collections — fitted
// with a line across the window.
//
// The verdict is computed here rather than stored: it is a pure function of
// the floors, and a window the reader widens is a different question with a
// different answer.
func (s *Server) handleServiceMemory(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	step := trendStep(window.Duration(), heapBuckets)
	out := []memoryVerdict{}
	if reader, ok := s.store.(heapReader); ok {
		series, err := reader.HeapFloors(r.Context(), model.HeapFilter{
			Range: window, Service: name, Environment: q.Get("env"), Step: step,
		})
		if err != nil {
			return err
		}
		for _, one := range series {
			out = append(out, judge(one))
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":        window,
		"service":      name,
		"step_seconds": int(step.Seconds()),
		"instances":    out,
	})
	return nil
}

func judge(series model.HeapSeries) memoryVerdict {
	points := make([]leak.Point, len(series.Floors))
	for i, floor := range series.Floors {
		points[i] = leak.Point{At: floor.Timestamp, Floor: floor.Bytes}
	}
	result := leak.Analyze(points, series.LimitBytes)
	v := memoryVerdict{
		HeapSeries:        series,
		Verdict:           result.Verdict,
		SlopeBytesPerHour: result.SlopePerHour,
		Growth:            result.Growth,
		Fit:               result.Fit,
	}
	if !result.ExhaustedAt.IsZero() {
		at := result.ExhaustedAt
		v.ExhaustedAt = &at
	}
	return v
}
