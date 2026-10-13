package clickhouse

import (
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The two overview rollups are kept twice: by the minute (service_ops_1m,
// service_edges_1m) and by the hour (the _1h tables, migration 015). A short
// window reads minutes; a long one reads whole hours from the hour tier and
// only its ragged ends from the minute tier, so a seven-day service list
// merges a sixtieth of the states it used to and the answer does not change —
// a t-digest merged by the hour and then across hours is the same digest.

const (
	// tierMinWindow is where the hour tier starts paying. Below it a window
	// holds at most a handful of whole hours and the union costs more than it
	// saves.
	tierMinWindow = 6 * time.Hour
	tierGrain     = time.Hour
)

// tierClock is the planner's "now", a variable so tests can pin the current
// hour.
var tierClock = time.Now

// tieredSource returns what a rollup query should read FROM for a window, and
// the arguments its placeholders bind. base is the table name without its
// grain suffix ("service_ops", "service_edges").
//
// step is the chart bucket the caller will group by, or 0 for a single total.
// A bucket finer than an hour, or one that is not a whole number of hours,
// cannot be filled from hour rows, so such a series stays on the minute tier.
//
// The current hour is never read from the hour tier: it is still filling, and
// the hour the tier was created in was only partly backfilled.
func tieredSource(db, base string, r model.TimeRange, step time.Duration) (string, []any) {
	return tieredSourceFrom(db, base, r, step, time.Time{})
}

// tieredSourceFrom is tieredSource with the minutes from minuteFrom onwards
// always read by the minute. A query that classifies rows by a boundary
// inside the window — the burn windows' bands, which end at now-5m, now-1h,
// now-6h — needs every row near a boundary to be a minute row, since an
// hour row cannot be split between two bands.
func tieredSourceFrom(db, base string, r model.TimeRange, step time.Duration, minuteFrom time.Time) (string, []any) {
	minute := fmt.Sprintf("%s.%s_1m", db, base)
	if r.Duration() < tierMinWindow || (step != 0 && (step < tierGrain || step%tierGrain != 0)) {
		return minute, nil
	}

	hourFrom := r.From.Truncate(tierGrain)
	if hourFrom.Before(r.From) {
		hourFrom = hourFrom.Add(tierGrain)
	}
	hourTo := r.To.Truncate(tierGrain)
	if current := tierClock().Truncate(tierGrain); hourTo.After(current) {
		hourTo = current
	}
	if !minuteFrom.IsZero() {
		if edge := minuteFrom.Truncate(tierGrain); hourTo.After(edge) {
			hourTo = edge
		}
	}
	if !hourTo.After(hourFrom) {
		return minute, nil
	}

	hour := fmt.Sprintf("%s.%s_1h", db, base)
	sql := fmt.Sprintf("SELECT * FROM %s WHERE ts >= ? AND ts < ?", hour)
	args := []any{hourFrom, hourTo}

	// The ragged ends. Either may be empty; a window on hour boundaries reads
	// no minutes at all.
	var ends []string
	if r.From.Before(hourFrom) {
		ends = append(ends, "(ts >= ? AND ts < ?)")
		args = append(args, r.From, hourFrom)
	}
	if hourTo.Before(r.To) {
		ends = append(ends, "(ts >= ? AND ts < ?)")
		args = append(args, hourTo, r.To)
	}
	if len(ends) > 0 {
		where := ends[0]
		if len(ends) == 2 {
			where += " OR " + ends[1]
		}
		sql += fmt.Sprintf("\n  UNION ALL\n  SELECT * FROM %s WHERE %s", minute, where)
	}
	return "(" + sql + ")", args
}
