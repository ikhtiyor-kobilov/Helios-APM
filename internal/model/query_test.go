package model_test

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestTimeRangePrevious(t *testing.T) {
	from := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	r := model.TimeRange{From: from, To: from.Add(time.Hour)}

	prev := r.Previous()
	if !prev.To.Equal(r.From) {
		t.Errorf("prev.To = %s, want it to meet the window at %s", prev.To, r.From)
	}
	if prev.Duration() != r.Duration() {
		t.Errorf("prev is %s wide, want %s: a comparison against a window of another width is not a comparison", prev.Duration(), r.Duration())
	}

	// An empty window has no before.
	empty := model.TimeRange{From: from, To: from}
	if got := empty.Previous(); got.Duration() != 0 {
		t.Errorf("the window before an empty one is %s wide", got.Duration())
	}
}
