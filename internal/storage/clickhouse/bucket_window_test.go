package clickhouse

import (
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

func TestBucketWindow_EndsOfTheWindowAreNotWholeBuckets(t *testing.T) {
	at := func(clock string) time.Time {
		parsed, err := time.Parse(time.TimeOnly, clock)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	live := model.TimeRange{From: at("10:02:10"), To: at("10:17:10")}
	cases := []struct {
		name   string
		bucket string
		step   time.Duration
		now    string
		want   time.Duration
	}{
		{"a bucket inside the window", "10:05:00", time.Minute, "10:17:10", time.Minute},
		{"the first bucket starts at its first whole minute", "10:00:00", 5 * time.Minute, "10:17:10", 2 * time.Minute},
		{"the last bucket runs until now", "10:15:00", 5 * time.Minute, "10:17:10", 130 * time.Second},
		{"the last minute is read whole once it is over", "10:15:00", 5 * time.Minute, "11:00:00", 3 * time.Minute},
		{"a few seconds are not a rate", "10:17:00", time.Minute, "10:17:10", minRateWindow},
		{"a clock behind the data", "10:17:00", time.Minute, "10:16:00", minRateWindow},
	}
	for _, c := range cases {
		if got := bucketWindow(at(c.bucket), c.step, live, at(c.now)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
