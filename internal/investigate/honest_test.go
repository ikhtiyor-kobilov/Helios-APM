package investigate

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// fix.md 7: a service started ten minutes into the window was not down for the
// twenty before it existed.
func TestAnsweredShareCountsFromFirstTraffic(t *testing.T) {
	start := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	window := model.TimeRange{From: start, To: start.Add(30 * time.Minute)}

	series := model.REDSeries{}
	for minute := 13; minute < 30; minute++ {
		series.Points = append(series.Points, model.REDPoint{
			Timestamp: start.Add(time.Duration(minute) * time.Minute),
			RED:       model.RED{Calls: 10},
		})
	}
	if got := answeredShare(series, window); got != 1 {
		t.Errorf("answeredShare = %v for a service that answered every minute since it started", got)
	}

	// A gap after it started is what the measure exists for.
	series.Points = append(series.Points[:5:5], series.Points[12:]...)
	if got := answeredShare(series, window); got >= 1 {
		t.Errorf("answeredShare = %v for a service that went silent", got)
	}

	if got := answeredShare(model.REDSeries{}, window); got != 0 {
		t.Errorf("answeredShare = %v with no traffic at all", got)
	}
}
