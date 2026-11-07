package clickhouse

import (
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestDistinctSeriesKeepsTheNewestOfWhatLooksTheSame(t *testing.T) {
	newer := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	older := newer.Add(-time.Hour)
	series := func(service string, at time.Time, attrs map[string]string) model.MetricSeriesInfo {
		return model.MetricSeriesInfo{Name: "http.client.duration", Service: service, Environment: "practice", Attributes: attrs, LastSeen: at}
	}
	got := distinctSeries([]model.MetricSeriesInfo{
		series("orders", newer, map[string]string{"code": "200", "host": "a"}),
		series("orders", older, map[string]string{"host": "a", "code": "200"}),
		series("orders", older, map[string]string{"code": "500", "host": "a"}),
		series("gateway", older, map[string]string{"code": "200", "host": "a"}),
	})
	if len(got) != 3 {
		t.Fatalf("kept %d rows: %+v", len(got), got)
	}
	if !got[0].LastSeen.Equal(newer) {
		t.Errorf("kept the older of the two: %+v", got[0])
	}
}
