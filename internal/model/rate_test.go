package model_test

import (
	"math"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestErrorRatio(t *testing.T) {
	tests := []struct {
		name          string
		errors, calls uint64
		want          float64
	}{
		{"half", 1, 2, 0.5},
		{"none", 0, 100, 0},
		{"all", 7, 7, 1},
		// A service with no traffic has no error rate. Reporting 100% would
		// light up every idle service on the map.
		{"no traffic", 0, 0, 0},
		{"more errors than calls is clamped", 5, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.ErrorRatio(tt.errors, tt.calls); got != tt.want {
				t.Errorf("ErrorRatio(%d, %d) = %v, want %v", tt.errors, tt.calls, got, tt.want)
			}
		})
	}
}

func TestPerSecond(t *testing.T) {
	if got := model.PerSecond(120, time.Minute); got != 2 {
		t.Errorf("PerSecond(120, 1m) = %v, want 2", got)
	}
	// A zero-width window would divide by zero; the answer is not +Inf.
	if got := model.PerSecond(120, 0); got != 0 || math.IsInf(got, 0) {
		t.Errorf("PerSecond(120, 0) = %v, want 0", got)
	}
}

func TestNewRED_DerivesRatesFromCounts(t *testing.T) {
	red := model.NewRED(300, 30, model.Quantiles{P99: 5}, time.Minute)

	if red.Calls != 300 || red.Errors != 30 {
		t.Errorf("counts = %d/%d", red.Calls, red.Errors)
	}
	if red.ErrorRate != 0.1 {
		t.Errorf("ErrorRate = %v, want 0.1", red.ErrorRate)
	}
	if red.CallsPerSec != 5 {
		t.Errorf("CallsPerSec = %v, want 5", red.CallsPerSec)
	}
	if red.Latency.P99 != 5 {
		t.Errorf("Latency.P99 = %d, want 5", red.Latency.P99)
	}
}

func TestTimeRange_DurationIsNeverNegative(t *testing.T) {
	now := time.Now()
	backwards := model.TimeRange{From: now, To: now.Add(-time.Hour)}
	if got := backwards.Duration(); got != 0 {
		t.Errorf("Duration = %v, want 0", got)
	}
}

// An edge's health is a number an operator reads at a glance on the map, and
// every input to it is measured. The spec asks for one per edge alongside the
// counts; what it must never be is a score with a hidden constant in it.
func TestEdgeHealth(t *testing.T) {
	clean := model.TopologyEdge{RED: model.RED{Calls: 1000, ErrorRate: 0}}
	if got := clean.Health(); got != 1 {
		t.Errorf("a clean edge scores %v, want 1", got)
	}

	// Errors and timeouts both count, and a timeout counts for more: a caller
	// that gave up held a connection for its whole budget first.
	failing := model.TopologyEdge{RED: model.RED{Calls: 1000, Errors: 100, ErrorRate: 0.1}, TimeoutRate: 0.1}
	if got := failing.Health(); got >= clean.Health() {
		t.Errorf("a failing edge scores %v, at or above a clean one", got)
	}
	errorsOnly := model.TopologyEdge{RED: model.RED{Calls: 1000, Errors: 100, ErrorRate: 0.1}}
	if failing.Health() >= errorsOnly.Health() {
		t.Errorf("timeouts did not cost anything: %v vs %v", failing.Health(), errorsOnly.Health())
	}

	// An edge nothing called is not unhealthy; it is unmeasured.
	if got := (model.TopologyEdge{}).Health(); got != 1 {
		t.Errorf("an unused edge scores %v, want 1", got)
	}

	// And the score is bounded, so a broken rollup cannot produce a negative.
	broken := model.TopologyEdge{RED: model.RED{Calls: 10, ErrorRate: 1}, TimeoutRate: 1}
	if got := broken.Health(); got < 0 || got > 1 {
		t.Errorf("health = %v, want it inside 0..1", got)
	}
}
